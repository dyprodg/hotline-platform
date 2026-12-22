# shellcheck shell=bash
# Sourced by scripts/e2e-k3d.sh before the chart is installed (phase
# "images"; the cluster exists). Creates the MCP token Secret crm-service
# mounts, so it is there on the pod's first start: two random tokens for
# this run, only their SHA-256 hashes in the cluster. Helm's
# --create-namespace accepts the namespace created here.

CRM_MCP_L1=$(openssl rand -hex 24)
CRM_MCP_L2=$(openssl rand -hex 24)
crm_hash() { printf %s "$1" | openssl dgst -sha256 -r | cut -d' ' -f1; }
kubectl create namespace "$NS" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
printf 'ai-voice-l1:%s\nai-voice-l2:%s\n' "$(crm_hash "$CRM_MCP_L1")" "$(crm_hash "$CRM_MCP_L2")" >"$WORK/mcp-tokens"
kubectl -n "$NS" create secret generic hotline-mcp-tokens --from-file=tokens="$WORK/mcp-tokens" \
  --dry-run=client -o yaml | kubectl apply -f - >/dev/null
rm -f "$WORK/mcp-tokens"
echo "MCP token hashes stored in secret hotline-mcp-tokens"
