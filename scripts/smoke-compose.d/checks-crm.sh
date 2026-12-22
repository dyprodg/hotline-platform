# shellcheck shell=bash
# Sourced by scripts/smoke-compose.sh once every event has arrived.
# Checks the CRM through wallboard-api, one Call Lab scenario, and the MCP
# endpoint on 127.0.0.1:8090: initialize, tools/list per token, refusals.
# Needs CRM_MCP_L1 and CRM_MCP_L2 from up-crm.sh.

crm_api=http://127.0.0.1:8080/api/v1/crm
crm_mcp=http://127.0.0.1:8090/mcp

echo "CRM through wallboard-api"
curl -fsS "$crm_api/customers?q=Beispiel" | jq -e '.items[0].id == "C-1007"' >/dev/null
curl -fsS "$crm_api/customers/C-1007" | jq -e '.bundle.name == "Kombi Trio" and (.devices | length) > 0' >/dev/null
curl -fsS "$crm_api/cases?status=pending_l2" | jq -e '.items | length >= 3' >/dev/null
curl -fsS "$crm_api/audit/verify" | jq -e '.ok == true' >/dev/null
curl -fsS -X POST -H 'Content-Type: application/json' -H 'X-Hotline-Persona: lea-l1' \
  -d '{}' "$crm_api/customers/C-1007/devices/D-3001/diagnostics" | jq -e '.fault == "OPTICAL_LOW_RX"' >/dev/null
code=$(curl -sS -o /dev/null -w '%{http_code}' -X POST -d '{}' "$crm_api/changes")
[[ "$code" == 415 ]] || { echo "write without JSON content type answered $code"; exit 1; }
echo "  read, verify and write guard ok"

echo "Call Lab"
curl -fsS -X POST -H 'Content-Type: application/json' -d '{"scenario":"billing_dispute_large"}' "$crm_api/calllab/runs" |
  jq -e '.outcome == "approved" and ([.steps[].trace // [] | .[] | select(.rule == "ai_l2.credit_cap" and .result == "deny")] | length) == 1' >/dev/null
echo "  billing_dispute_large: escalated, AI refused above CHF 100, human approved"

crm_rpc() { # token body
  curl -sS -X POST -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H "Authorization: Bearer $1" -d "$2" "$crm_mcp"
}
echo "MCP"
code=$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}' "$crm_mcp")
[[ "$code" == 401 ]] || { echo "unauthenticated initialize answered $code"; exit 1; }
ok=
# The token file is read again on an unknown token, at most every 2 s. Few
# tries: every failure counts against this address (10 a minute).
for _ in 1 2 3 4 5; do
  if crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' |
    jq -e '.result.serverInfo.name == "hotline-crm"' >/dev/null 2>&1; then
    ok=1
    break
  fi
  sleep 3
done
[[ -n "$ok" ]] || { echo "MCP initialize with a valid token failed"; exit 1; }
crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq -e '.result.tools | length == 12' >/dev/null
crm_rpc "$CRM_MCP_L2" '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq -e '.result.tools | length == 14' >/dev/null
crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"decide_case","arguments":{"case_id":"L2-0001","decision":"approve","reason":"x"}}}' |
  jq -e '.error.code == -32602' >/dev/null
crm_rpc "$CRM_MCP_L1" '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_customer_overview","arguments":{"customer_id":"C-1007","verification_id":"none"}}}' |
  jq -e '.result.isError == false and .result.structuredContent.outcome == "verification_required"' >/dev/null
echo "  initialize, 12 and 14 tools, level-2 tool refused for level 1, unverified call answered as a business outcome"
