#!/usr/bin/env bash
# Installs the lean in-cluster Prometheus (deploy/orion/monitoring/) into an
# existing k3d cluster, next to the platform in the namespace "hotline":
#
#   deploy/orion/monitoring.sh                 install or update, then wait
#   deploy/orion/monitoring.sh --print         print the manifests, change nothing
#   deploy/orion/monitoring.sh --delete        remove it again
#
#   --image REF                use another image (the k3d test imports the
#                              pinned one under a local tag)
#   --scrape-interval DURATION scrape more often than 30s (the k3d test: 5s)
#
# It touches only the namespace "monitoring" and one Role and RoleBinding in
# "hotline". On the demo server it is a server change: the owner decides
# when it runs (docs/monitoring.md). Idempotent. CI runs it in
# scripts/e2e-k3d.sh through scripts/e2e-k3d.d/installed-monitoring.sh.
set -euo pipefail

CLUSTER="${CLUSTER:-hotline}"
HERE=$(cd "$(dirname "$0")" && pwd)
MANIFESTS="$HERE/monitoring"
IMAGE=""
INTERVAL=""
ACTION=apply
usage() { echo "usage: monitoring.sh [--image REF] [--scrape-interval DURATION] [--print | --delete]"; exit 2; }
while [[ $# -gt 0 ]]; do
  case "$1" in
    --image) [[ $# -ge 2 ]] || usage; IMAGE=$2; shift 2 ;;
    --scrape-interval) [[ $# -ge 2 ]] || usage; INTERVAL=$2; shift 2 ;;
    --print) ACTION=print; shift ;;
    --delete) ACTION=delete; shift ;;
    *) usage ;;
  esac
done
[[ -z "$IMAGE" || "$IMAGE" =~ ^[a-z0-9][a-z0-9./_:@-]*$ ]] || { echo "invalid image reference: $IMAGE"; exit 2; }
[[ -z "$INTERVAL" || "$INTERVAL" =~ ^[1-9][0-9]*[sm]$ ]] || { echo "invalid scrape interval: $INTERVAL"; exit 2; }

log() { printf '\n== %s\n' "$*"; }
kubectl() { docker exec -i "k3d-${CLUSTER}-server-0" kubectl "$@"; }

# render prints every manifest, in file order, with the overrides applied.
render() {
  local f first=1
  for f in "$MANIFESTS"/[0-9][0-9]-*.yaml; do
    [[ $first == 1 ]] || echo "---"
    first=0
    case "$(basename "$f")" in
      30-configmap.yaml)
        if [[ -n "$INTERVAL" ]]; then
          grep -q '^      scrape_interval: 30s$' "$f" || { echo "no scrape_interval to override in $f" >&2; exit 1; }
          sed "s/^      scrape_interval: 30s$/      scrape_interval: ${INTERVAL}/" "$f"
        else
          cat "$f"
        fi
        ;;
      40-prometheus.yaml)
        local script=()
        [[ -z "$IMAGE" ]] || script+=(-e "s|^\( *image: \)quay\.io/prometheus/prometheus:.*$|\1${IMAGE}|")
        # A changed config must roll the pod: mark the override in the checksum.
        [[ -z "$INTERVAL" ]] || script+=(-e "s|^\( *hotline/config-sha256: [0-9a-f]*\)$|\1-scrape-${INTERVAL}|")
        if [[ ${#script[@]} -gt 0 ]]; then sed "${script[@]}" "$f"; else cat "$f"; fi
        ;;
      *) cat "$f" ;;
    esac
  done
}

case "$ACTION" in
  print)
    render
    ;;
  delete)
    log "Remove the in-cluster Prometheus"
    kubectl -n hotline delete rolebinding,role -l app.kubernetes.io/part-of=hotline-monitoring --ignore-not-found
    kubectl delete namespace monitoring --ignore-not-found --wait=true
    ;;
  apply)
    kubectl get namespace hotline >/dev/null 2>&1 ||
      { echo "the namespace hotline does not exist: install the platform first"; exit 1; }
    log "Prometheus in the namespace monitoring"
    render | kubectl apply --server-side --field-manager=hotline-monitoring -f -
    kubectl -n monitoring rollout status deploy/prometheus --timeout=120s
    echo "Prometheus is ready: kubectl -n monitoring port-forward svc/prometheus 9090"
    ;;
esac
