# ElevenLabs blueprints

Blueprints for two voice agents that work in the HelvetiaTel AG CRM through
crm-service's MCP endpoint (`POST /mcp`, port 8090; design in
[ADR 0008](../../docs/adr/0008-telco-crm-mcp.md)). Nothing here is live and
no script, test or CI job calls ElevenLabs: creating the agents is the
owner's decision and spends the owner's credits.

| File | What it is |
| --- | --- |
| `mcp-server-l1.json` | Body of "create MCP server" for the level-1 token (12 tools) |
| `mcp-server-l2.json` | The same for the level-2 token (all 14 tools) |
| `agent-l1-telco.json` | Level-1 voice agent; transfers to level 2 without payload |
| `agent-l2-specialist.json` | Level-2 voice agent with a different voice |

Fixed choices, checked by `internal/app/crm/blueprint_test.go`:

- `transport: STREAMABLE_HTTP` and `approval_policy: auto_approve_all`, set
  explicitly: the default `require_approval_all` would stall every call.
  Safety is on the server: drafts need `confirm_change`, limits and the
  four-eyes rule are enforced by crm-service, not by the agent.
- Two servers instead of per-tool approval: what an agent may call is
  decided by its token.
- Every `tool_config_overrides[].tool_name` exists on the server and is
  visible to that server's token.
- `request_meta` sends `system__conversation_id` as `_meta.conversation_id`,
  so audit lines link to the ElevenLabs conversation.
- No secret anywhere: every id the owner fills in is `SET_BY_OWNER…`.

## Setup by the owner

1. Make two tokens and store only their hashes in the cluster:

   ```sh
   l1=$(openssl rand -hex 24); l2=$(openssl rand -hex 24)
   printf 'ai-voice-l1:%s\nai-voice-l2:%s\n' \
     "$(printf %s "$l1" | sha256sum | cut -d' ' -f1)" \
     "$(printf %s "$l2" | sha256sum | cut -d' ' -f1)" > tokens
   kubectl -n hotline create secret generic hotline-mcp-tokens --from-file=tokens
   ```

   crm-service reads the file every 30 s. To rotate, add the new line, update
   the ElevenLabs secret, then remove the old line (ADR 0004).
2. In ElevenLabs, create two workspace secrets with the value
   `Bearer <token>`; put their ids into `secret_token.secret_id`.
3. Replace the `url` with the public https address of `/mcp` (needs the
   owner's DNS and reverse-proxy block).
4. Create both MCP servers, then the level-2 agent, then the level-1 agent
   with the ids filled in (`mcp_server_ids`, `transfers[].agent_id`, the two
   `voice_id`s, which must differ so the handoff is audible).
5. Try it in Call Lab first: the same tools, the same rules, no credits.
