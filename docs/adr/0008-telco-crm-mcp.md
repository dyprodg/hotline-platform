# 0008 Telco CRM and MCP server

- Status: accepted (contracts and stubs; the domain follows in stage 7)
- Date: 2026-12-22

## Context

The platform simulates a contact centre. Version 2 adds what the agents work
in: a CRM of the fictional Swiss telco **HelvetiaTel AG** (customers, Kombi
bundles, devices with diagnostics, invoices, credits, a level-2 queue), and an
MCP server so a voice AI (ElevenLabs) can do level-1 and level-2 work through
the same rules as a human agent. It must cost nothing, run on the demo server
next to other services, and keep every existing CI check green.

## Decision

1. **One new service, `crm-service`, with three ports.** The port is the
   security boundary:

   | Port | Serves | Reached by |
   | --- | --- | --- |
   | 8080 | internal REST `/v1/*` and server-sent events `/v1/events` | only `wallboard-api` (NetworkPolicy), as `/api/v1/crm/*` |
   | 8090 | MCP, `POST /mcp`, Streamable HTTP | the Ingress path `/mcp`, directly |
   | 8081 | `/healthz`, `/readyz`, `/metrics` | kubelet, Prometheus (existing `metrics` policy) |

   `/mcp` never passes the dashboard login, so `auth.go` needs no bypass.
   The proxy in wallboard-api has a fixed target from configuration, strips
   `/api/v1/crm`, refuses unclean or encoded paths, drops `Cookie`,
   `Authorization` and every inbound `X-Hotline-*`, then sets
   `X-Hotline-User` (the session user or `anonymous`) and a well-formed
   `X-Hotline-Persona`. Bodies are capped at 64 KiB; events are not buffered.
2. **No NATS for the CRM.** CRM events go out over its own SSE stream. The
   flow view derives core traffic from successive wallboard snapshots and
   overlays the CRM events. No NATS user, permission, secret or rotation
   changes.
3. **Persistence is a tamper-evident, hash-chained JSONL journal.** State is
   `fold(deterministic seed, journal)`. Each line carries `seq`, `ts`,
   `actor`, `kind`, `payload`, `prev` and
   `hash = SHA-256(prev ‖ canonical JSON of the other fields)`. Append, then
   `fsync`; a torn last line is cut on start; the chain is verified on start
   and on demand (`GET /v1/audit/verify`). No new Go module, no cgo. One
   replica, `strategy: Recreate`, a 256Mi PVC (`emptyDir` in CI). The chain
   makes edits *evident*, not impossible: whoever can write the volume can
   rewrite it, which a verification against an earlier head exposes.
4. **A persona is a simulation, not authorisation.** The dashboard lets any
   signed-in user act as any of the five agent profiles (two voice AIs, a
   level-1 agent, a level-2 specialist, a supervisor) to show what each may
   do. It proves nothing about who is calling. `crm-service` trusts the
   `X-Hotline-*` headers only on port 8080, which only the proxy reaches.
   Without a session (`X-Hotline-User: anonymous`) and with
   `crmService.publicWrites: false`, shared state is read-only (403). Call Lab
   runs on a copy-on-write fork of the seed and changes nothing shared.
5. **Rules the AI cannot talk its way around.** Every decision returns a
   policy trace (`[{rule, limit, requested, unit, result}]`). Requests become
   drafts that need `confirm_change`. Deciding a level-2 case requires
   approver ≠ requester (four-eyes). The level-2 voice AI may approve credits
   up to CHF 100 and never a SIM swap, a cancellation or an optical
   dispatch; those need a human level-2 specialist or supervisor.
6. **MCP wire contract.** JSON-RPC 2.0 answered as a single JSON object
   (`202` for notifications, arrays for batches, never SSE); stateless, no
   `Mcp-Session-Id`; protocol versions 2025-11-25, 2025-06-18 and 2025-03-26;
   `GET` and `DELETE` get `405`. Bearer tokens are stored only as SHA-256
   hashes (`agent-id:hex`, one per line, file reloaded every 30 s, rotation by
   adding the new line before removing the old, as in ADR 0004); `401` carries
   `WWW-Authenticate: Bearer realm="hotline-mcp"` and no OAuth metadata.
   Failures are rate-limited per address and counted. A request with an
   `Origin` that is not allow-listed gets `403` (DNS rebinding). Fourteen tools
   with names matching `^[a-z0-9_]{1,64}$` and flat input schemas; the
   level-1 token sees twelve, the level-2 token all fourteen
   (`internal/telco/api/tools.go`). Business outcomes (escalated, denied,
   verification needed) are `isError: false` so the agent can say them.
7. **ElevenLabs costs nothing until the owner decides.** The repository holds
   blueprints, not live agents: two MCP servers (level-1 and level-2 token),
   `transport: "STREAMABLE_HTTP"`, `approval_policy: "auto_approve_all"` set
   explicitly (the default would stall every call), the token as
   `{"secret_id": "SET_BY_OWNER"}`, the URL as an https placeholder, and a
   transfer to the level-2 agent without payload. A Go test checks the
   blueprints against the server's tool list. No test, no CI job and no
   script calls ElevenLabs.
8. **Contracts first.** `internal/telco/api` freezes the DTOs, event kinds,
   flow edges, error codes, outcomes, tool names and metric names, with one
   strictly decoded fixture per shape. The chart keys, the proxy and
   monitoring routes, the hook directories of the end-to-end scripts and the
   page routes exist before any feature, so three worktrees can build the
   CRM, monitoring and the workspace UI in parallel without touching the same
   file.

## Consequences

- One more image and pod. On the demo server it stays off
  (`crmService.enabled: false`) until a release has published the image and
  its digest is pinned; `publicWrites` stays off while the dashboard login is
  off.
- The MCP endpoint needs https from the reverse proxy before ElevenLabs can
  reach it, which waits for the owner's DNS and proxy block.
- All data is synthetic: IBANs with check digits `00` (never valid), phone
  numbers `+41 00 000 00 xx`, `example.com` addresses. A test enforces it.
