#!/usr/bin/env bash
# End-to-end test in a throwaway k3d cluster:
#   1. installs the Sealed Secrets controller, generates NATS seeds and seals
#      them for this cluster; nothing secret outlives the run
#   2. installs the Helm chart with the images built by `make images`
#   3. plays the outage scenario and checks every event reaches the public API
#   4. rotates every NATS key while the API is polled: no failed request, the
#      old keys stop working, NATS does not restart
#   5. checks the network policies: only labelled clients reach NATS
#   6. restarts the KPI service and checks it rebuilds the same figures
#   7. upgrades to a broken image and checks Helm rolls back on its own while
#      the API keeps answering
#
# Features add their own steps as hooks, so parallel work never edits this
# file: scripts/e2e-k3d.d/<phase>-<name>.sh is sourced at each phase, in name
# order, with every variable and function of this script in scope.
#   images     before the import into k3d; may append to "images"
#   installed  after the chart is installed and the API is port-forwarded
#   checks     after the core checks, before the rollback test
# A hook that waits must bound itself (for example with timeout 120).
#
#   VERSION=ci scripts/e2e-k3d.sh
#
# Needs docker, k3d, kubectl, helm, go, jq and curl. The cluster is deleted at
# the end unless KEEP_CLUSTER=1.
set -euo pipefail

VERSION="${VERSION:-dev}"
REGISTRY="${REGISTRY:-ghcr.io/dyprodg/hotline-platform}"
CLUSTER="${CLUSTER:-hotline-e2e}"
NS=hotline
RELEASE=hp
CHART=deploy/helm/hotline-platform
SCENARIO=outage
NATS_IMAGE=$(sed -n 's/^  image: \(nats:.*\)$/\1/p' "$CHART/values.yaml")
# Pulled by digest, then tagged locally: an image imported into k3d is found
# by tag, not by its registry digest.
BUSYBOX_DIGEST=busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028
BUSYBOX=hotline-e2e/busybox:pinned
SERVICES=(simulator event-gateway kpi-service wallboard-api crm-service)
WORK=$(mktemp -d)

log() { printf '\n== %s\n' "$*"; }

run_hooks() { # phase
  local hook
  for hook in scripts/e2e-k3d.d/"$1"-*.sh; do
    [[ -f "$hook" ]] || continue
    log "Hook $(basename "$hook")"
    # shellcheck source=/dev/null
    source "$hook"
  done
}

cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    log "Failure: cluster state"
    kubectl -n "$NS" get pods,svc,networkpolicy -o wide || true
    helm -n "$NS" history "$RELEASE" || true
    kubectl -n "$NS" logs -l app.kubernetes.io/instance="$RELEASE" --all-containers --tail 30 --prefix || true
    kubectl -n "$NS" get sealedsecrets || true
    kubectl -n sealed-secrets logs deploy/sealed-secrets-controller --tail 30 || true
  fi
  [[ -n "${PF_PID:-}" ]] && kill "$PF_PID" 2>/dev/null || true
  [[ -n "${POLL_PID:-}" ]] && kill "$POLL_PID" 2>/dev/null || true
  rm -rf "$WORK"
  if [[ "${KEEP_CLUSTER:-0}" != 1 ]]; then
    k3d cluster delete "$CLUSTER" >/dev/null 2>&1 || true
  fi
  exit "$status"
}
trap cleanup EXIT

log "Cluster"
k3d cluster create "$CLUSTER" --wait --timeout 180s \
  --k3s-arg "--disable=traefik@server:0" --no-lb
kubectl wait --for=condition=Ready nodes --all --timeout=120s

log "Images"
images=("$NATS_IMAGE" "$BUSYBOX")
for s in "${SERVICES[@]}"; do images+=("${REGISTRY}/${s}:${VERSION}"); done
docker image inspect "$NATS_IMAGE" >/dev/null 2>&1 || docker pull -q "$NATS_IMAGE"
docker pull -q "$BUSYBOX_DIGEST" && docker tag "$BUSYBOX_DIGEST" "$BUSYBOX"
run_hooks images
k3d image import -c "$CLUSTER" "${images[@]}"

log "Expected event count from the CLI"
expected=$(docker run --rm "${REGISTRY}/hotline-sim:${VERSION}" run \
  -scenario "/scenarios/${SCENARIO}.yaml" -out /dev/null -report=false 2>&1 |
  sed -n 's/.* events=\([0-9]*\).*/\1/p' | tail -1)
[[ -n "$expected" ]] || { echo "could not read the event count"; exit 1; }
echo "$expected events"

log "Seeds for this run, sealed for this cluster"
CLUSTER="$CLUSTER" deploy/orion/addons.sh --cert-out "$WORK/cert.pem"
go build -o "$WORK/natskey" ./scripts/natskey
# The sealed files belong into the chart; work on a copy of it.
cp -R "$CHART" "$WORK/chart"
CHART="$WORK/chart"
new_seeds() {
  NATS_SEED_SIMULATOR=$("$WORK/natskey" generate)
  NATS_SEED_EVENT_GATEWAY=$("$WORK/natskey" generate)
  NATS_SEED_KPI_SERVICE=$("$WORK/natskey" generate)
  export NATS_SEED_SIMULATOR NATS_SEED_EVENT_GATEWAY NATS_SEED_KPI_SERVICE
}
seal() { scripts/seal-secrets.sh --cert "$WORK/cert.pem" --out "$CHART/sealed/ci" "$@"; }
new_seeds
seal
if grep -rqF -e "$NATS_SEED_SIMULATOR" -e "$NATS_SEED_EVENT_GATEWAY" -e "$NATS_SEED_KPI_SERVICE" "$CHART"; then
  echo "a seed was written to the chart in plain text"
  exit 1
fi

log "Install chart"
chart_args=("$RELEASE" "$CHART" -n "$NS"
  -f "$CHART/values-ci.yaml" --set nats.auth.sealedDir=sealed/ci
  --set image.tag="$VERSION" --set scenario="$SCENARIO")
helm upgrade --install "${chart_args[@]}" --create-namespace --wait --timeout 5m
kubectl -n "$NS" get pods -o wide
[[ "$(kubectl -n "$NS" get secret hotline-nats-simulator -o jsonpath='{.data.seed}' | base64 -d)" == "$NATS_SEED_SIMULATOR" ]] ||
  { echo "the cluster did not decrypt the sealed seed"; exit 1; }
echo "the cluster decrypted the sealed seeds"

api_events() {
  curl -fsS http://127.0.0.1:18080/api/v1/snapshot 2>/dev/null | jq -r '.events // "0"' 2>/dev/null || echo 0
}

wait_for_events() {
  local got=0
  for _ in $(seq 1 120); do
    got=$(api_events)
    if [[ "$got" == "$expected" ]]; then
      echo "$got of $expected events reached the API"
      return 0
    fi
    sleep 1
  done
  echo "only $got of $expected events reached the API"
  return 1
}

port_forward() {
  [[ -n "${PF_PID:-}" ]] && kill "$PF_PID" 2>/dev/null || true
  kubectl -n "$NS" port-forward "svc/${RELEASE}-wallboard-api" 18080:80 >/dev/null 2>&1 &
  PF_PID=$!
  sleep 2
}

poll_api() {
  while true; do
    if curl -fsS --max-time 5 -o /dev/null http://127.0.0.1:18080/api/v1/snapshot 2>/dev/null; then
      echo ok
    else
      echo failed
    fi
    sleep 0.5
  done
}
start_polling() {
  poll_api >"$WORK/poll.log" &
  POLL_PID=$!
}
stop_polling() { # what happened meanwhile; fails if a request failed
  local answered failed
  kill "$POLL_PID" 2>/dev/null || true
  POLL_PID=""
  answered=$(grep -c '^ok$' "$WORK/poll.log" || true)
  failed=$(grep -c '^failed$' "$WORK/poll.log" || true)
  echo "API during $1: $answered requests answered, $failed failed"
  [[ "$answered" -gt 0 && "$failed" -eq 0 ]]
}

log "Every event reaches the public API"
port_forward
run_hooks installed
wait_for_events

log "The same service serves the front end"
curl -fsS http://127.0.0.1:18080/report | grep -q '<div id="app">'
curl -fsS -o /dev/null -H 'Accept-Encoding: br' http://127.0.0.1:18080/data/report.parquet
curl -fsS http://127.0.0.1:18080/flow | grep -q '<div id="app">'
echo "pages and sample report served"

log "wallboard-api reaches crm-service; monitoring answers without Prometheus"
curl -fsS http://127.0.0.1:18080/api/v1/crm/customers | jq -e '.items | length > 0' >/dev/null
curl -fsS http://127.0.0.1:18080/api/v1/monitoring/status | jq -e '.configured == false' >/dev/null
echo "CRM proxied through the network policy, monitoring status served"

log "NATS rejects clients without a valid key"
nats_answer() { # seed or nothing -> accepted, rejected or no answer
  local pid answer=""
  kubectl -n "$NS" port-forward "svc/${RELEASE}-nats" 14222:4222 >/dev/null 2>&1 &
  pid=$!
  for _ in $(seq 1 20); do
    answer=$(printf '%s' "$1" | "$WORK/natskey" connect nats://127.0.0.1:14222 2>/dev/null) && break
    answer=""
    sleep 0.5
  done
  kill "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
  echo "${answer:-no answer}"
}
expect_nats() { # who, seed, answer; waits, because a changed ConfigMap takes a while to reach the pod
  local got=""
  for _ in $(seq 1 60); do
    got=$(nats_answer "$2")
    [[ "$got" == "$3" ]] && { echo "$1: $got, as expected"; return 0; }
    sleep 3
  done
  echo "$1: $got, expected $3"
  return 1
}
nats_pod() { # changes if the server restarts
  kubectl -n "$NS" get pod "${RELEASE}-nats-0" -o json |
    jq -c '[.metadata.uid, (.status.containerStatuses[] | select(.name == "nats") | .restartCount)]'
}
expect_nats "no key" "" rejected
expect_nats "a key the server does not know" "$("$WORK/natskey" generate)" rejected
expect_nats "the simulator's key" "$NATS_SEED_SIMULATOR" accepted

# Early in the run on purpose: the simulator resumes by publishing the last
# events again, and the stream drops them as duplicates for ten minutes.
log "Rotate every NATS key under traffic"
old_seeds=("$NATS_SEED_SIMULATOR" "$NATS_SEED_EVENT_GATEWAY" "$NATS_SEED_KPI_SERVICE")
nats_before=$(nats_pod)
start_polling
new_seeds
seal
helm upgrade "${chart_args[@]}" --wait --timeout 5m
for s in simulator event-gateway kpi-service; do
  kubectl -n "$NS" rollout status "deploy/${RELEASE}-${s}" --timeout=300s
done
expect_nats "the new key" "$NATS_SEED_SIMULATOR" accepted
expect_nats "the previous key during the rotation" "${old_seeds[0]}" accepted
seal --drop-previous
helm upgrade "${chart_args[@]}" --wait --timeout 5m
for seed in "${old_seeds[@]}"; do
  expect_nats "a dropped key" "$seed" rejected
done
for seed in "$NATS_SEED_SIMULATOR" "$NATS_SEED_EVENT_GATEWAY" "$NATS_SEED_KPI_SERVICE"; do
  expect_nats "a current key" "$seed" accepted
done
wait_for_events
stop_polling "the rotation"
[[ "$(nats_pod)" == "$nats_before" ]] || { echo "NATS restarted: $nats_before -> $(nats_pod)"; exit 1; }
echo "NATS reloaded its keys without a restart"

log "Network policies"
probe() { # name, labels, expect (open|closed)
  local name=$1 labels=$2 expect=$3 rc=0
  kubectl -n "$NS" run "$name" --image="$BUSYBOX" --image-pull-policy=Never --restart=Never \
    --labels="$labels" --overrides='{"spec":{"securityContext":{"runAsNonRoot":true,"runAsUser":65532}}}' \
    --command -- sh -c "nc -w 3 ${RELEASE}-nats 4222 </dev/null | grep -q INFO" >/dev/null
  # The NATS server greets every client with an INFO line; the probe
  # succeeds only if it reads that greeting.
  kubectl -n "$NS" wait --for=jsonpath='{.status.phase}'=Succeeded "pod/$name" --timeout=60s >/dev/null 2>&1 || rc=1
  kubectl -n "$NS" get pod "$name" -o jsonpath='{.status.phase}{"\n"}' || true
  kubectl -n "$NS" delete pod "$name" --wait=false >/dev/null
  if [[ $expect == open && $rc -ne 0 ]] || [[ $expect == closed && $rc -eq 0 ]]; then
    echo "NATS from a pod labelled '$labels': expected $expect"
    return 1
  fi
  echo "NATS from a pod labelled '$labels': $expect, as expected"
}
probe np-client "app.kubernetes.io/instance=${RELEASE},hotline/nats-client=true" open
probe np-stranger "app.kubernetes.io/instance=${RELEASE}" closed

log "KPI service is stateless: a restart rebuilds the same figures"
kubectl -n "$NS" rollout restart "deploy/${RELEASE}-kpi-service"
kubectl -n "$NS" rollout status "deploy/${RELEASE}-kpi-service" --timeout=180s
port_forward
wait_for_events

run_hooks checks

log "A broken release rolls back on its own"
wallboard_pods() { # name and restarts of every pod that is not being deleted
  kubectl -n "$NS" get pods -l "app.kubernetes.io/name=wallboard-api" -o json |
    jq -c '[.items[] | select(.metadata.deletionTimestamp == null)
      | "\(.metadata.name) \([.status.containerStatuses[]?.restartCount] | add)"] | sort'
}
good_revision=$(helm -n "$NS" history "$RELEASE" -o json | jq '.[-1].revision')
good_manifest=$(helm -n "$NS" get manifest "$RELEASE")
good_pods=$(wallboard_pods)
start_polling

# A digest that does not exist. The simulator is left out: it is recreated
# rather than rolled, and would publish the scenario a second time.
broken=sha256:0000000000000000000000000000000000000000000000000000000000000000
if helm upgrade "${chart_args[@]}" --rollback-on-failure --timeout 60s \
  --set "image.digest.event-gateway=$broken" \
  --set "image.digest.kpi-service=$broken" \
  --set "image.digest.wallboard-api=$broken"; then
  echo "the broken release was accepted"
  exit 1
fi

helm -n "$NS" history "$RELEASE"
helm -n "$NS" history "$RELEASE" -o json | jq -e --argjson good "$good_revision" '
  .[-2].revision == $good + 1 and .[-2].status == "failed" and
  .[-1].revision == $good + 2 and .[-1].status == "deployed"' >/dev/null ||
  { echo "expected a failed revision followed by a deployed rollback"; exit 1; }
helm -n "$NS" get manifest "$RELEASE" --revision "$((good_revision + 1))" | grep "wallboard-api@$broken" ||
  { echo "the failed revision did not contain the broken image"; exit 1; }
[[ "$(helm -n "$NS" get manifest "$RELEASE")" == "$good_manifest" ]] ||
  { echo "the rollback did not restore the previous manifest"; exit 1; }

for s in "${SERVICES[@]}"; do
  kubectl -n "$NS" rollout status "deploy/${RELEASE}-${s}" --timeout=60s
done
for _ in $(seq 1 30); do
  [[ "$(wallboard_pods)" == "$good_pods" ]] && break
  sleep 1
done
[[ "$(wallboard_pods)" == "$good_pods" ]] ||
  { echo "wallboard pods changed: $good_pods -> $(wallboard_pods)"; exit 1; }

stop_polling "the broken release"
wait_for_events

log "All end-to-end checks passed"
