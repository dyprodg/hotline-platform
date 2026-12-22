# shellcheck shell=bash
# Sourced by scripts/e2e-k3d.sh (phase "images"). The pinned Prometheus of
# deploy/orion/monitoring/, pulled by digest and tagged locally like
# busybox: an image imported into k3d is found by tag, not by digest.
PROMETHEUS_PINNED=$(sed -n 's/^ *image: \(quay\.io\/prometheus\/prometheus:[^@]*@sha256:[0-9a-f]\{64\}\)$/\1/p' \
  deploy/orion/monitoring/40-prometheus.yaml)
[[ -n "$PROMETHEUS_PINNED" ]] || { echo "no pinned Prometheus image in deploy/orion/monitoring/40-prometheus.yaml"; exit 1; }
# repository@digest: the tag in the manifest is for readers only.
PROMETHEUS_DIGEST="${PROMETHEUS_PINNED%%:*}@${PROMETHEUS_PINNED##*@}"
PROMETHEUS_IMAGE=hotline-e2e/prometheus:pinned
docker pull -q "$PROMETHEUS_DIGEST" && docker tag "$PROMETHEUS_DIGEST" "$PROMETHEUS_IMAGE"
images+=("$PROMETHEUS_IMAGE")
