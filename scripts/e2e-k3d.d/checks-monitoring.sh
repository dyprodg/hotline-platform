# shellcheck shell=bash
# Sourced by scripts/e2e-k3d.sh (phase "checks"). The in-cluster Prometheus
# (installed by installed-monitoring.sh) scrapes every service and loads the
# rules; wallboard-api summarises it; nothing else in "hotline" reaches it.
# Every wait ends after at most 120 s.

log "Prometheus scrapes every service and loads the rules"
if ! wait "$MONITORING_PID"; then
  cat "$WORK/monitoring.log"
  echo "monitoring.sh failed"
  exit 1
fi
tail -n 3 "$WORK/monitoring.log"

kubectl -n monitoring port-forward svc/prometheus 19090:9090 >/dev/null 2>&1 &
PROM_PF_PID=$!
prom_api() { curl -fsS --max-time 5 "http://127.0.0.1:19090/api/v1/$1" 2>/dev/null; }
# Every service of the release, each target up; crm-service is on in CI.
want_jobs='["crm-service","event-gateway","kpi-service","simulator","wallboard-api"]'
want_rules=$(grep -c '^      - alert: ' deploy/monitoring/alerts.yaml)
deadline=$((SECONDS + 120))
until prom_api 'targets?state=active' | jq -e --argjson want "$want_jobs" '
    [.data.activeTargets[] | .labels.job] as $jobs
    | ($jobs | unique) == $want and all(.data.activeTargets[]; .health == "up")' >/dev/null; do
  if ((SECONDS > deadline)); then
    prom_api 'targets?state=active' | jq -c '[.data.activeTargets[]? | {job: .labels.job, health, lastError}]' || true
    kubectl -n monitoring get pods -o wide || true
    kubectl -n monitoring logs deploy/prometheus --tail 30 || true
    echo "Prometheus did not report every target up within 120 s"
    exit 1
  fi
  sleep 2
done
prom_api 'targets?state=active' | jq -r '[.data.activeTargets[] | .labels.job] | group_by(.) | map("\(.[0]) \(length)") | join(", ") | "targets up: " + .'
prom_api rules | jq -e --argjson n "$want_rules" '
    ([.data.groups[].name] | sort) == ["hotline-crm", "hotline-platform"]
    and ([.data.groups[].rules[] | select(.type == "alerting")] | length) == $n' >/dev/null ||
  { echo "Prometheus did not load the $want_rules rules of deploy/monitoring/alerts.yaml"; exit 1; }
echo "$want_rules alert rules loaded"
kill "$PROM_PF_PID" 2>/dev/null || true

log "wallboard-api summarises Prometheus at /api/v1/monitoring/status"
# Kept for the rest of the run, so later upgrades do not switch it off again.
chart_args+=(--set monitoring.prometheus.enabled=true)
helm upgrade "${chart_args[@]}" --wait --timeout 3m
kubectl -n "$NS" rollout status "deploy/${RELEASE}-wallboard-api" --timeout=120s
port_forward
deadline=$((SECONDS + 60))
until curl -fsS --max-time 5 http://127.0.0.1:18080/api/v1/monitoring/status 2>/dev/null |
  jq -e '.configured == true and .targets.up >= 5 and .targets.down == 0 and (.alerts | type) == "array"' >/dev/null; do
  if ((SECONDS > deadline)); then
    curl -sS --max-time 5 http://127.0.0.1:18080/api/v1/monitoring/status || true
    echo "wallboard-api did not report the Prometheus targets"
    exit 1
  fi
  sleep 2 # the summary is cached for 10 s
done
curl -fsS http://127.0.0.1:18080/api/v1/monitoring/status | jq -c .

log "Only wallboard-api reaches Prometheus"
kubectl -n "$NS" run np-prometheus --image="$BUSYBOX" --image-pull-policy=Never --restart=Never \
  --labels="app.kubernetes.io/instance=${RELEASE}" \
  --overrides='{"spec":{"securityContext":{"runAsNonRoot":true,"runAsUser":65532}}}' \
  --command -- wget -q -T 3 -O /dev/null http://prometheus.monitoring.svc.cluster.local:9090/-/ready >/dev/null
# wget fails after its 3 s timeout when the policy drops the connection.
if ! kubectl -n "$NS" wait --for=jsonpath='{.status.phase}'=Failed pod/np-prometheus --timeout=60s >/dev/null 2>&1; then
  kubectl -n "$NS" get pod np-prometheus -o jsonpath='{.status.phase}{"\n"}' || true
  kubectl -n "$NS" delete pod np-prometheus --wait=false >/dev/null || true
  echo "a pod without the wallboard-api label reached Prometheus"
  exit 1
fi
# Failed for the right reason: the name resolved, the connection did not.
np_log=$(kubectl -n "$NS" logs np-prometheus 2>&1 || true)
kubectl -n "$NS" delete pod np-prometheus --wait=false >/dev/null
if grep -qi 'bad address' <<<"$np_log"; then
  echo "the probe could not resolve the Prometheus service: $np_log"
  exit 1
fi
echo "Prometheus from a pod that is not wallboard-api: closed, as expected (${np_log:-no output})"
