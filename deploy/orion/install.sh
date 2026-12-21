#!/usr/bin/env bash
# Installs the hotline platform on a shared Docker host (the demo server)
# next to whatever else runs there, without touching it:
#
#   - k3d cluster "hotline" in Docker, capped at 8 GiB memory and 4 CPUs
#   - Kubernetes API and ingress bound to 127.0.0.1 only; the host's existing
#     reverse proxy is the only public entry
#   - Argo CD inside the cluster pulls this repository; GitHub never gets
#     access to the server
#
# Idempotent: run it again to converge. uninstall.sh removes everything.
#
#   deploy/orion/install.sh
set -euo pipefail

CLUSTER=hotline
K3D_VERSION=v5.9.0
K3D_SHA256=06d8f25bc3a971c4eb29e0ff08429b180402db0f4dec838c9eac427e296800a0
K3S_IMAGE=rancher/k3s:v1.35.5-k3s1
ARGOCD_VERSION=v3.6.7
MEMORY=8g
CPUS=4
INGRESS_PORT=127.0.0.1:8088
BIN="$HOME/.local/bin"
HERE=$(cd "$(dirname "$0")" && pwd)

log() { printf '\n== %s\n' "$*"; }

log "Preflight"
command -v docker >/dev/null || { echo "docker is required"; exit 1; }
if ss -ltn | grep -qE '127.0.0.1:(6445|8088)\s'; then
  docker ps --format '{{.Names}}' | grep -q "^k3d-${CLUSTER}-" || { echo "port 6445 or 8088 is taken by something else"; exit 1; }
fi
free_gib=$(awk '/MemAvailable/ {printf "%d", $2/1024/1024}' /proc/meminfo)
(( free_gib >= 10 )) || { echo "only ${free_gib} GiB available; need 10 to leave headroom"; exit 1; }

log "k3d ${K3D_VERSION}"
mkdir -p "$BIN"
if ! "$BIN/k3d" version 2>/dev/null | grep -q "$K3D_VERSION"; then
  curl -fsSL -o "$BIN/k3d.new" "https://github.com/k3d-io/k3d/releases/download/${K3D_VERSION}/k3d-linux-amd64"
  echo "${K3D_SHA256}  $BIN/k3d.new" | sha256sum -c -
  chmod +x "$BIN/k3d.new" && mv "$BIN/k3d.new" "$BIN/k3d"
fi
export PATH="$BIN:$PATH"

log "Cluster"
if ! k3d cluster list "$CLUSTER" >/dev/null 2>&1; then
  k3d cluster create "$CLUSTER" \
    --image "$K3S_IMAGE" \
    --api-port 127.0.0.1:6445 \
    --port "${INGRESS_PORT}:80@loadbalancer" \
    --servers 1 --agents 0 \
    --servers-memory "$MEMORY" \
    --wait --timeout 300s
fi
docker update --cpus "$CPUS" --restart unless-stopped "k3d-${CLUSTER}-server-0" >/dev/null
docker update --restart unless-stopped "k3d-${CLUSTER}-serverlb" >/dev/null
kubectl() { docker exec -i "k3d-${CLUSTER}-server-0" kubectl "$@"; }
kubectl wait --for=condition=Ready nodes --all --timeout=120s

log "Argo CD ${ARGOCD_VERSION}"
kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
curl -fsSL "https://raw.githubusercontent.com/argoproj/argo-cd/${ARGOCD_VERSION}/manifests/install.yaml" |
  kubectl apply -n argocd --server-side --force-conflicts -f - >/dev/null
kubectl -n argocd rollout status deploy/argocd-repo-server --timeout=300s
kubectl -n argocd rollout status deploy/argocd-server --timeout=300s
kubectl -n argocd rollout status statefulset/argocd-application-controller --timeout=300s

log "Application"
kubectl apply -n argocd -f - < "$HERE/argocd-application.yaml"

log "Done"
echo "Argo CD syncs the platform from GitHub within a few minutes."
echo "Public entry: point the reverse proxy at http://${INGRESS_PORT} (see deploy/orion/README.md)."
