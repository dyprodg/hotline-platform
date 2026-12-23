#!/usr/bin/env bash
# Reports one phase of a release to the public deploy board
# (wallboard-api, POST /api/v1/deploy/webhook):
#
#   scripts/deploy-notify.sh building|signing|syncing|rolling_out|live|failed|idle
#
# DEPLOY_WEBHOOK_URL (repository variable) and DEPLOY_WEBHOOK_SECRET
# (repository secret, the same bytes as the file DEPLOY_WEBHOOK_SECRET_FILE
# on the server) come from the environment. Without either it does nothing.
# It never fails a release: the board is a display, not a gate. The body
# holds only the allowlisted fields; the secret never reaches a command line.
set -euo pipefail

phase=${1:?usage: deploy-notify.sh <phase>}
if [[ -z "${DEPLOY_WEBHOOK_URL:-}" || -z "${DEPLOY_WEBHOOK_SECRET:-}" ]]; then
  echo "deploy board not configured, skipped"
  exit 0
fi

sha=$(git rev-parse HEAD 2>/dev/null || echo "${GITHUB_SHA:-}")
title=$(git log -1 --format=%s 2>/dev/null || true)
body=$(PHASE="$phase" SHA="${sha:0:12}" TITLE="$title" python3 -c '
import json, os
print(json.dumps({"phase": os.environ["PHASE"], "short_sha": os.environ["SHA"], "title": os.environ["TITLE"][:80]},
                 separators=(",", ":")), end="")')
sig=$(BODY="$body" python3 -c '
import hashlib, hmac, os, sys
key = os.environ["DEPLOY_WEBHOOK_SECRET"].strip().encode()
sys.stdout.write(hmac.new(key, os.environ["BODY"].encode(), hashlib.sha256).hexdigest())')

if ! curl -fsS --max-time 10 --retry 2 -o /dev/null -X POST \
  -H "Content-Type: application/json" -H "X-Deploy-Signature: sha256=${sig}" \
  --data-binary "$body" "$DEPLOY_WEBHOOK_URL"; then
  echo "::warning::deploy board did not accept phase ${phase}"
fi
