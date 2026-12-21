#!/usr/bin/env bash
# Starts the platform with Docker Compose, plays one scenario as fast as
# possible and checks that every event made it through the gateway and the
# KPI service to the public API. Expects the images to exist locally
# (docker buildx bake --load).
#
#   VERSION=dev scripts/smoke-compose.sh [scenario]
set -euo pipefail

SCENARIO="${1:-outage}"
VERSION="${VERSION:-dev}"
REGISTRY="${REGISTRY:-ghcr.io/dyprodg/hotline-platform}"
API="http://127.0.0.1:8080/api/v1/snapshot"
export VERSION REGISTRY SCENARIO FOLLOW_CLOCK=false SPEED=0 LOOP=false

cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    docker compose logs --no-color --tail 50 || true
  fi
  docker compose down --volumes --remove-orphans >/dev/null 2>&1 || true
  exit "$status"
}
trap cleanup EXIT

echo "Expected event count from the CLI"
expected=$(docker run --rm "${REGISTRY}/hotline-sim:${VERSION}" run \
  -scenario "/scenarios/${SCENARIO}.yaml" -out /dev/null -report=false 2>&1 |
  sed -n 's/.*"events":\([0-9]*\).*/\1/p; s/.* events=\([0-9]*\).*/\1/p' | tail -1)
[[ -n "$expected" ]] || { echo "could not read the event count"; exit 1; }
echo "  ${expected} events"

docker compose up -d --quiet-pull

echo "Waiting for the API to report all events"
for _ in $(seq 1 120); do
  got=$(curl -fsS "$API" 2>/dev/null | jq -r '.events // "0"' || echo 0)
  if [[ "$got" == "$expected" ]]; then
    echo "  ${got} of ${expected}: complete"
    curl -fsS "$API" | jq '{asOf, events, agents}'
    echo "Front end"
    curl -fsS http://127.0.0.1:8080/report | grep -q '<div id="app">'
    curl -fsS -o /dev/null http://127.0.0.1:8080/data/report.parquet
    curl -fsSI http://127.0.0.1:8080/ | grep -qi "^content-security-policy: default-src 'none'"
    echo "  pages, sample report and headers served"
    exit 0
  fi
  sleep 1
done
echo "  only ${got:-0} of ${expected} events arrived"
exit 1
