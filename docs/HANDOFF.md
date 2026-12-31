# Handoff

State on 2026-12-22, after Stages 1 through 10 (pull requests #1–#4, #6–#8,
#11–#15) were merged to `main` with all CI checks green.

## Pull requests

| PR | Content | State |
| --- | --- | --- |
| #1 | Stage 1: simulator, event format, KPIs, CLI, CI | merged, CI green |
| #2 | Stage 2: four services over NATS JetStream, Helm chart, k3d end-to-end job | merged, CI green |
| #3 | Stage 2: Terraform event platform against MiniStack, eventbridge-bridge, signed releases to GHCR | merged, CI green |
| #4 | Stage 3: server install script, Argo CD application, `Server install` job | merged, CI green |
| #6 | Stage 3: pinned image digests, digest bump in the release workflow, rollback test | merged, CI green |
| #7 | Stage 4: NATS keys, Sealed Secrets, rotation without downtime, OIDC module | merged, CI green |
| #8 | Stage 5: Parquet export, browser report with DuckDB-WASM, live wallboard, `Web` check | merged, CI green |
| #11 | Stage 6: dashboard login (Argon2id + HMAC), AWS guardrails & elevation (`identity-access`), Prometheus alerts (`promtool`) | merged, CI green |
| #12 | v2 contracts & stubs (`ADR 0008`, `internal/telco/api`, two-port `crm-service`, hook runners) | merged, CI green |
| #13 | Stage 8: lean in-cluster Prometheus (`deploy/orion/monitoring/`), 6 CRM/L2/MCP alert rules (18 planted incidents), `/api/v1/monitoring/status`, live k3d scrape hooks | merged, CI green |
| #14 | Stage 9: live particle traffic flow (`/flow`), Erlang C AI-deflection slider, Customer 360 (`/crm`), 2nd-Level console (`/queues`), Agent RBAC (`/agents`), Zero-Cost Call Lab (`/call-lab`), recorded demo video in `web-reports` | merged, CI green |
| #15 | Stage 7: HelvetiaTel AG Telco CRM domain (20 customers, Kombi pricing, CPE faults & actions, RBAC + four-eyes, tamper-evident hash-chained JSONL journal), 14-tool Streamable HTTP MCP server (`:8090`), hardened `wallboard-api` proxy, ElevenLabs blueprints (`deploy/elevenlabs/`) | merged, CI green |
| #17–#20 | Orion deployment: signed v2 images, `crm-service`, Prometheus status, Traefik `/mcp` prefix routing, Sealed Secrets certificate, NATS auth, and dashboard login | merged, CI green |
| Wave G (Stage 12) | v4 live control room: six engine branches merged, G0 realism in the ACD (abandonment, wrap-up, All-IP SIP/Q.850, multi-site spillover), REST + SSE wiring in `internal/app/crm/mod_*.go`, pages `/monitor`, `/routing`, `/flows`, `/integrations` (mock only), `/adherence` (named by default) | branch `feat/v4-wave-g` |
| v5 (storefront) | HelvetiaTel storefront `/helvetiatel` and isolated customer login `/portal/login` (own session realm, demo accounts C-1001…C-1030, simulated checkout into CRM/inbox, public status, QR-bill portal); see `docs/roadmap.md` Stage v5 | branch `feat/v5-storefront-portal` |
| Wave A (Stage 11) | Multi-user Argon2id accounts & 6-role RBAC + Admin View-As (`/admin/users`), editable Product/Kombi/Retention/Price-Announcement Catalog Studio (`/catalog`), Customer Onboarding + live Swiss PLZ coverage + Address Move warnings, Contract Lifecycle (Cancel/Retain/Ticker), Swiss QR-Bill Billing & Dunning (`/crm`), 19 MCP tools, `Cmd+K` quick switcher, `crm-service` 256Mi limit | branch `feat/v3-wave-a-backend` |

In review: Stage v6, the Agent Edu Suite (`/edu`, `/edu/desk`, `/edu/quests`,
`/edu/studio`; `internal/edu`, `internal/app/crm/mod_edu.go`, `web/src/edu/`,
[specification](edu-pack-spec.md)). Practising and authoring are writes, so a
stack without login and with `crmService.publicWrites: false`, like `orion`
today, shows the pages read-only.

In review: live voice on `/edu/desk` (`web/src/lib/voice.ts`, `web/src/edu/live.tsx`).
Text-Sim stays the default. A live call passes the FinOps gate of
`/api/v1/voice/signed-url`; it has not been tried against the real ElevenLabs
agent yet, because that costs credits.

In review: caller identity and live audio on `/voice` (`web/src/voice/`). "Call
as…" picks a CRM customer and shows a private cheat-sheet; Customer 360 opens
only after the verification. Live voice uses the same client as `/edu/desk` and
has not been tried against the real ElevenLabs agents yet. In a live call the
page learns of the verification from the CRM event stream, so the agents need
the MCP server; after a transfer the transcript still names the first agent.

In review: Agent Edu Suite v2 (`/edu/workspace`, `/edu/transcripts`,
`/edu/board`, `/edu/wbt/{pack}/{wbt}`; `internal/app/crm/mod_edu_v2.go`).
Everything lives in memory. The board needs a works-council agreement before a
pilot; its aliases can be guessed in a small team. In live voice the transcript
holds the scripted caller lines, not what the ElevenLabs agent said.

Repository protection (`protect-main`) was updated via `scripts/repo-settings.sh`
and enforces all nine required checks (`Lint`, `Test`, `Scenarios`, `Security`,
`Container`, `Kubernetes`, `AWS`, `Web`, `Analyze Go`) plus linear history.

## What runs locally right now (zero cost)

```sh
make images up
```

Open `http://localhost:8080`:

- `/` — live wallboard, monitoring status strip, and Erlang C AI-deflection slider
- `/flow` — live 60 fps particle river (caller → IVR → queue → AI L1 → MCP → CRM → L2 → audit) with vermilion anomalies, inspector, reduced-motion mode, and accessible table fallback
- `/crm` — Customer 360 for 20 synthetic *HelvetiaTel AG* customers (Kombi bundles, plan upgrades, quotes, router/TV-Box/SIM diagnostics & remote actions, invoices, credits, policy traces, confirm modal)
- `/queues` — 2nd-level escalation queue with counter-check, four-eyes rule enforcement, and live SHA-256 audit chain verification
- `/agents` — 5 RBAC agent profiles (`lea-l1`, `marco-l2`, `sara-sup`, `ai-voice-l1`, `ai-voice-l2`), permission matrix, and live supervisor policy editing
- `/call-lab` — zero-cost ElevenLabs-parity voice call simulator playing 5 deterministic scenarios (plus `tv_box_freeze`) through the real JSON-RPC MCP stack on a copy-on-write fork
- `/report` — self-hosted DuckDB-WASM Parquet report (zero external network calls)

Stop with `make down`.

## Demo server (`orion`) — untouched

Nothing was mutated on `orion` during v2 development:

- `values-orion.yaml` keeps `crmService.enabled: false`, `crmService.publicWrites: false`,
  `nats.auth.enabled: false`, and `wallboardApi.auth.enabled: false`.
- `deploy/orion/monitoring/` and `deploy/orion/argocd-monitoring.yaml` are committed and
  verified in k3d CI, never applied on `orion`.
- `deploy/elevenlabs/` blueprints are validated locally by `TestBlueprintParity` with
  zero ElevenLabs API calls and zero credits spent.
- `infra/terraform/` stays validated against MiniStack and mocked providers only (\$0 AWS spend).

## Open for the owner (explicit approval required)

1. **Release digests & `crm-service` on `orion`:** Once the `Release images` workflow
   publishes the signed v2 images (including `crm-service`), pin their digests in
   `values-orion.yaml` (`scripts/bump-digests.sh` or automatic PR if `RELEASE_PR_TOKEN`
   is set). Keep `crmService.publicWrites: false` until dashboard login is enabled.
2. **In-cluster Prometheus on `orion`:** Run `deploy/orion/monitoring.sh` (or apply
   `deploy/orion/argocd-monitoring.yaml`) on `orion` (ClusterIP only, 384 MiB cap,
   namespaced `Role` in `hotline`), then set `wallboardApi.prometheusUrl` in
   `values-orion.yaml` so the `/` monitoring strip shows live targets and alerts.
3. **Public DNS & Caddy block:** Create DNS `A` record `hotline.dennisdiepolder.com`
   and add the site block from [deploy/orion/README.md](../deploy/orion/README.md#public-entry-caddy)
   (back up Caddyfile, validate, graceful `caddy reload` only).
4. **Secrets bootstrap & Dashboard login:** Follow
   [deploy/orion/README.md](../deploy/orion/README.md#secrets) (`addons.sh`,
   `NATS_SEED_*`, `DASHBOARD_*`, `Roll out secrets`), then enable `nats.auth.enabled: true`
   and `wallboardApi.auth.enabled: true` before enabling `crmService.publicWrites: true`.
5. **ElevenLabs live connection (optional, consumes voice credits when called):**
   Generate two random MCP tokens (`ai-voice-l1`, `ai-voice-l2`), mount their SHA-256
   hashes on `crm-service`, expose `/mcp` via TLS Ingress, and import the blueprints in
   [deploy/elevenlabs/README.md](../deploy/elevenlabs/README.md).
6. **Optional housekeeping:** Review Dependabot PRs `#5` (MiniStack), `#9` (Node 26),
   and `#10` (`@types/node` 26), and decide whether to create `RELEASE_PR_TOKEN` or an
   AWS account for `github-oidc` and `identity-access`.
