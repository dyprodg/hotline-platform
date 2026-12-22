# shellcheck shell=bash
# Sourced by scripts/smoke-compose.sh after `docker compose up`.
# Gives crm-service a level-1 and a level-2 MCP token for this run only:
# random tokens, and only their SHA-256 hashes go into the container
# (/data/mcp-tokens, which crm-service reads when MCP_TOKENS_FILE is unset).

CRM_MCP_L1=$(openssl rand -hex 24)
CRM_MCP_L2=$(openssl rand -hex 24)
crm_hash() { printf %s "$1" | openssl dgst -sha256 -r | cut -d' ' -f1; }
crm_tokens=$(mktemp)
printf 'ai-voice-l1:%s\nai-voice-l2:%s\n' "$(crm_hash "$CRM_MCP_L1")" "$(crm_hash "$CRM_MCP_L2")" >"$crm_tokens"
chmod 0644 "$crm_tokens"
docker compose cp "$crm_tokens" crm-service:/data/mcp-tokens
rm -f "$crm_tokens"
echo "  MCP tokens for this run installed (hashes only)"
