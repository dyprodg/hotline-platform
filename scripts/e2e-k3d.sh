#!/usr/bin/env bash
# End-to-end test in a throwaway k3d cluster:
#   1. installs the Helm chart with the images built by `make images`
#   2. plays the outage scenario and checks every event reaches the public API
#   3. checks the network policies: only labelled clients reach NATS
#   4. restarts the KPI service and checks it rebuilds the same figures
#   5. upgrades to a broken image and checks Helm rolls back on its own while
#      the API keeps answering
#
#   VERSION=ci scripts/e2e-k3d.sh
#
# Needs docker, k3d, kubectl, helm, jq and curl. The cluster is deleted at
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
SERVICES=(simulator event-gateway kpi-service wallboard-api)

log() { printf '\n== %s\n' "$*"; }

cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    log "Failure: cluster state"
    kubectl -n "$NS" get pods,svc,networkpolicy -o wide || true
    helm -n "$NS" history "$RELEASE" || true
    kubectl -n "$NS" logs -l app.kubernetes.io/instance="$RELEASE" --all-containers --tail 30 --prefix || true
  fi
  [[ -n "${PF_PID:-}" ]] && kill "$PF_PID" 2>/dev/null || true
  [[ -n "${POLL_PID:-}" ]] && kill "$POLL_PID" 2>/dev/null || true
  [[ -n "${POLL_LOG:-}" ]] && rm -f "$POLL_LOG"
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
k3d image import -c "$CLUSTER" "${images[@]}"

log "Expected event count from the CLI"
expected=$(docker run --rm "${REGISTRY}/hotline-sim:${VERSION}" run \
  -scenario "/scenarios/${SCENARIO}.yaml" -out /dev/null -report=false 2>&1 |
  sed -n 's/.* events=\([0-9]*\).*/\1/p' | tail -1)
[[ -n "$expected" ]] || { echo "could not read the event count"; exit 1; }
echo "$expected events"

log "Install chart"
chart_args=("$RELEASE" "$CHART" -n "$NS"
  -f "$CHART/values-ci.yaml" --set image.tag="$VERSION" --set scenario="$SCENARIO")
helm upgrade --install "${chart_args[@]}" --create-namespace --wait --timeout 5m
kubectl -n "$NS" get pods -o wide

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

log "Every event reaches the public API"
port_forward
wait_for_events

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

log "A broken release rolls back on its own"
wallboard_pods() { # name and restarts of every pod that is not being deleted
  kubectl -n "$NS" get pods -l "app.kubernetes.io/name=wallboard-api" -o json |
    jq -c '[.items[] | select(.metadata.deletionTimestamp == null)
      | "\(.metadata.name) \([.status.containerStatuses[]?.restartCount] | add)"] | sort'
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
good_revision=$(helm -n "$NS" history "$RELEASE" -o json | jq '.[-1].revision')
good_manifest=$(helm -n "$NS" get manifest "$RELEASE")
good_pods=$(wallboard_pods)
POLL_LOG=$(mktemp)
poll_api >"$POLL_LOG" &
POLL_PID=$!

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

kill "$POLL_PID" 2>/dev/null || true
POLL_PID=""
answered=$(grep -c '^ok$' "$POLL_LOG" || true)
failed=$(grep -c '^failed$' "$POLL_LOG" || true)
echo "API during the broken release: $answered requests answered, $failed failed"
[[ "$answered" -gt 0 && "$failed" -eq 0 ]]
wait_for_events

log "All end-to-end checks passed"
