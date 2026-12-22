# shellcheck shell=bash
# Sourced by scripts/e2e-k3d.sh after the core checks (phase "checks"), with
# the API port-forwarded on 127.0.0.1:18080. Needs CRM_MCP_L1 and CRM_MCP_L2
# from images-crm.sh.
#   1. the CRM API through wallboard-api's proxy, Call Lab
#   2. MCP on the crm-service pod: initialize, tools/list, refusals
#   3. a write, then the audit chain verifies
#   4. the pod is deleted: it comes back healthy with a valid chain; with a
#      PersistentVolumeClaim the replayed head is the same as before
#   5. the rest of the platform kept answering

crm_api=http://127.0.0.1:18080/api/v1/crm
crm_deploy="deploy/${RELEASE}-crm-service"
CRM_PF_PID=

crm_forward() { # pod ports: MCP on 18090, ops on 18091
  [[ -n "$CRM_PF_PID" ]] && kill "$CRM_PF_PID" 2>/dev/null || true
  kubectl -n "$NS" port-forward "$crm_deploy" 18090:8090 18091:8081 >/dev/null 2>&1 &
  CRM_PF_PID=$!
  for _ in $(seq 1 30); do
    curl -fsS --max-time 2 -o /dev/null http://127.0.0.1:18091/readyz 2>/dev/null && return 0
    sleep 1
  done
  echo "crm-service ops port not reachable"
  return 1
}
crm_rpc() { # token body
  curl -sS --max-time 10 -X POST -H 'Content-Type: application/json' \
    -H "Authorization: Bearer $1" -d "$2" http://127.0.0.1:18090/mcp
}
crm_head() { curl -fsS --max-time 10 "$crm_api/audit/verify" | jq -r 'select(.ok) | "\(.entries) \(.head)"'; }

log "CRM through the proxy"
curl -fsS "$crm_api/customers/C-1007" | jq -e '.customer.id == "C-1007" and .bundle.name == "Kombi Trio"' >/dev/null
curl -fsS -X POST -H 'Content-Type: application/json' -d '{"scenario":"sim_swap"}' "$crm_api/calllab/runs" |
  jq -e '.outcome == "approved"' >/dev/null
echo "overview and Call Lab ok"

log "MCP on crm-service"
crm_forward
code=$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' http://127.0.0.1:18090/mcp)
[[ "$code" == 401 ]] || { echo "unauthenticated initialize answered $code"; exit 1; }
crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' |
  jq -e '.result.protocolVersion == "2025-06-18"' >/dev/null
crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq -e '.result.tools | length == 17' >/dev/null
crm_rpc "$CRM_MCP_L2" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq -e '.result.tools | length == 19' >/dev/null
crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"decide_case","arguments":{"case_id":"L2-0001","decision":"approve","reason":"x"}}}' |
  jq -e '.error.code == -32602' >/dev/null
metrics=$(curl -fsS http://127.0.0.1:18091/metrics)
grep -q '^hotline_crm_mcp_auth_failures_total 1$' <<<"$metrics"
echo "initialize, 17 and 19 tools, refusals, auth failure counted"

log "CRM write and audit chain"
curl -fsS -X POST -H 'Content-Type: application/json' -H 'X-Hotline-Persona: lea-l1' \
  -d '{"customer_id":"C-1001","kind":"credit","amount_rappen":2350,"reason":"roaming billed in error"}' "$crm_api/changes" |
  jq -e '.outcome == "draft"' >/dev/null
before=$(crm_head)
[[ -n "$before" && "${before%% *}" -ge 1 ]] || { echo "audit chain after the write: ${before:-invalid}"; exit 1; }
echo "chain: $before"

log "Delete the crm-service pod"
persistent=0
kubectl -n "$NS" get pvc "${RELEASE}-crm-service" >/dev/null 2>&1 && persistent=1
kubectl -n "$NS" delete pod -l app.kubernetes.io/name=crm-service --wait=true --timeout=60s
timeout 120 kubectl -n "$NS" rollout status "$crm_deploy" --timeout=110s
crm_forward
after=""
for _ in $(seq 1 30); do
  after=$(crm_head 2>/dev/null || true)
  [[ -n "$after" ]] && break
  sleep 1
done
[[ -n "$after" ]] || { echo "audit chain does not verify after the restart"; exit 1; }
if [[ "$persistent" == 1 ]]; then
  [[ "$after" == "$before" ]] || { echo "replayed head $after differs from $before"; exit 1; }
  echo "journal replayed from the volume: same head"
else
  echo "no volume (emptyDir): fresh chain $after"
fi
curl -fsS http://127.0.0.1:18091/healthz >/dev/null
metrics=$(curl -fsS http://127.0.0.1:18091/metrics)
grep -q '^hotline_crm_audit_chain_valid 1$' <<<"$metrics"
curl -fsS "$crm_api/customers?limit=50" | jq -e '.items | length == 30' >/dev/null
curl -fsS http://127.0.0.1:18080/api/v1/snapshot | jq -e --arg want "$expected" '(.events | tostring) == $want' >/dev/null
kill "$CRM_PF_PID" 2>/dev/null || true
echo "crm-service healthy after the restart; the platform kept its figures"
