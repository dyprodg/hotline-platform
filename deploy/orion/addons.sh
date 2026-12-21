#!/usr/bin/env bash
# Adds the secrets tooling to an existing k3d cluster and writes the public
# sealing certificate:
#
#   deploy/orion/addons.sh --cert-out deploy/orion/sealed-secrets-cert.pem
#
#   --with-reloader   also install Stakater Reloader (optional: the chart rolls
#                     its deployments by itself when a NATS key changes)
#
# Both programs are built from hash-checked Go source (addons/versions.env)
# and imported into the cluster. Run it again after recreating the cluster
# node, because imported images live there. Idempotent; an existing sealing key
# is kept. CI runs this script in scripts/e2e-k3d.sh.
set -euo pipefail

CLUSTER="${CLUSTER:-hotline}"
HERE=$(cd "$(dirname "$0")" && pwd)
export PATH="$HOME/.local/bin:$PATH"
CERT_OUT=""
RELOADER=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --cert-out) [[ $# -ge 2 ]] || { echo "--cert-out needs a file"; exit 2; }; CERT_OUT=$2; shift 2 ;;
    --with-reloader) RELOADER=1; shift ;;
    *) echo "usage: addons.sh [--cert-out FILE] [--with-reloader]"; exit 2 ;;
  esac
done

# shellcheck source=deploy/orion/addons/versions.env
source "$HERE/addons/versions.env"
log() { printf '\n== %s\n' "$*"; }
kubectl() { docker exec -i "k3d-${CLUSTER}-server-0" kubectl "$@"; }

install_addon() { # name, module, version, hash, package, namespace, deployment
  local image="hotline-addons/$1:$3"
  log "$1 $3"
  docker build --quiet --load -t "$image" \
    --build-arg MODULE="$2" --build-arg VERSION="$3" --build-arg SUM="$4" --build-arg PACKAGE="$5" \
    - <"$HERE/addons/Dockerfile"
  k3d image import -c "$CLUSTER" "$image"
  sed "s|__IMAGE__|$image|" "$HERE/addons/$1.yaml" | kubectl apply --server-side -f -
  kubectl -n "$6" rollout status "deploy/$7" --timeout=180s
}

install_addon sealed-secrets "$SEALED_SECRETS_MODULE" "$SEALED_SECRETS_VERSION" "$SEALED_SECRETS_SUM" \
  ./cmd/controller sealed-secrets sealed-secrets-controller
if [[ $RELOADER == 1 ]]; then
  install_addon reloader "$RELOADER_MODULE" "$RELOADER_VERSION" "$RELOADER_SUM" . hotline reloader
fi

log "Public sealing certificate"
# The newest key is the one the controller seals for. tls.crt is public.
cert=$(kubectl -n sealed-secrets get secret -l sealedsecrets.bitnami.com/sealed-secrets-key=active \
  --sort-by=.metadata.creationTimestamp -o 'jsonpath={.items[-1:].data.tls\.crt}' | base64 -d)
[[ "$cert" == "-----BEGIN CERTIFICATE-----"* ]] || { echo "the controller has no certificate"; exit 1; }
if [[ -n "$CERT_OUT" ]]; then
  printf '%s\n' "$cert" >"$CERT_OUT"
  echo "written to $CERT_OUT; commit it, it is public"
else
  printf '%s\n' "$cert"
fi
