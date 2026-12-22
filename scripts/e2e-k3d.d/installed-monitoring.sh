# shellcheck shell=bash
# Sourced by scripts/e2e-k3d.sh (phase "installed"). Installs the in-cluster
# Prometheus with deploy/orion/monitoring.sh, in the background so it starts
# while the events arrive; checks-monitoring.sh waits for it. monitoring.sh
# bounds itself (rollout status --timeout=120s). A 5 s scrape interval lets
# every target report within seconds.
CLUSTER="$CLUSTER" deploy/orion/monitoring.sh --image "$PROMETHEUS_IMAGE" --scrape-interval 5s \
  >"$WORK/monitoring.log" 2>&1 &
MONITORING_PID=$!
echo "installing Prometheus in the background (pid $MONITORING_PID)"
