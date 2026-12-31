# Roadmap and status

What is built, what is open, and how each item is (or will be) tested.
"Done" means merged into `main` with the named test passing in CI. Nothing
else counts as done.

Legend: ✅ done · 🔨 in progress · ⬜ open

## Stage 1: Simulation core (pull request #1)

| Item | Status | How it is tested |
| --- | --- | --- |
| Discrete-event simulator (agents, shifts, breaks, queues, overflow, abandonment, transfers, repeats) | ✅ done | Unit tests for engine and random source; lifecycle invariants per conversation; an agent never handles two contacts; same seed gives identical output |
| Genesys EventBridge event format | ✅ done | Every event of a full scenario validated against the JSON Schema; drift test rejects unknown fields, missing fields, bad enums |
| KPIs (service level, abandon rate, ASA, AHT, occupancy, FCR, CSAT, Erlang C) | ✅ done | Known Erlang C values; KPI bands for a normal week; planted patterns must stay visible (Monday morning dip, billing FCR, outage) |
| CLI (`run`, `check`, `validate`, `schema`) | ✅ done | Run and check round trip; check fails on broken events |
| Container image (distroless, non-root) | ✅ done | CI builds the image and runs it as a smoke test. Not tested on a server yet |
| CI pipeline (lint, race tests, scenarios, govulncheck, gitleaks, CodeQL) | ✅ done | Runs on every push and pull request |
| Repository protection (protected `main`, secret scanning, Dependabot, read-only Actions token) | ✅ done | Applied with `scripts/repo-settings.sh`: pull request, linear history and all nine required checks (`Lint`, `Test`, `Scenarios`, `Security`, `Container`, `Kubernetes`, `AWS`, `Web`, `Analyze Go`) on `main` |

## Stage 2: Services on Kubernetes (pull requests #2 and #3)

| Item | Status | How it is tested |
| --- | --- | --- |
| Services: simulator, event gateway, KPI service (gRPC), wallboard API, over NATS JetStream ([ADR 0005](adr/0005-service-boundaries.md)) | ✅ done | Integration test of the whole chain against a real NATS server: every event arrives, restart without duplicates, broken event dead-lettered, figures equal a direct computation, JSON and SSE served |
| Live figures (waiting contacts, agent states, today, current interval) | ✅ done | A simulated day checked hour by hour; live figures equal the batch aggregator |
| One container image per service, Docker Compose | ✅ done | CI starts the real images, plays a scenario and requires every event at the public API |
| Helm chart: restricted pods, default-deny network policies, disruption budgets | ✅ done | helm lint, kubeconform; CI installs it in a fresh k3d cluster, follows every event to the API, probes the network policies, restarts the KPI service |
| gRPC contract | ✅ done | buf lint; CI fails if generated code is out of date |
| Images published to GHCR with SBOM and provenance, signed with cosign (keyless) | ✅ done | The workflow verifies every signature against its own identity; deploys pin digests |
| Terraform for the AWS side (event bus, rules, SQS with dead-letter queues, data lake bucket) | ✅ done | `terraform fmt` and `validate`; CI applies it to MiniStack, requires an empty second plan, and requires every conversation and agent event in the right queue with the body intact |
| eventbridge-bridge service: validated events to EventBridge in batches of ten | ✅ done | Unit test against a failing fake (whole-call and per-entry failures are retried, junk is dropped); covered end to end by the AWS job |
| Provider lock file for Linux and macOS | ✅ done | Hashes from the official HashiCorp checksums; `terraform init` in CI verifies them; Dependabot updates it |

## Stage 3: Deployment to the server (pull requests #4 and #6)

| Item | Status | How it is tested |
| --- | --- | --- |
| k3d on the server with hard limits (8 GiB, 4 cores), removable with one command | ✅ done (#4), installed on the server | Install script tested in CI on a fresh VM image first; resource limits checked after install |
| Argo CD pulls from Git (GitHub has no access to the server) | 🔨 merged (#4) and installed; the owner still has to verify the sync on the server | Change in Git shows up in the cluster without manual steps |
| Public access only through the existing reverse proxy | ⬜ DNS and proxy block wait for go-ahead | External port scan shows only 80/443 open; existing services unaffected |
| Digest bump: the release workflow pins the new images for the server through a pull request | ✅ done (#6) | Unit tests of `scripts/bump-digests.sh`; CI fails if the server values render an image without a digest |
| Safe rollout and automatic Helm rollback | ✅ done (#6) | CI upgrades a healthy k3d install to a broken image: Helm must roll back on its own with the previous pods intact and no failed API request |
| Automatic rollback on the server | ⬜ Argo CD contains a broken release but does not revert it; today: revert the bump pull request ([how](../deploy/orion/README.md#rolling-back)) | A deliberately broken release on the server must roll back on its own |

## Stage 4: Secrets and rotation (pull request #7)

| Item | Status | How it is tested |
| --- | --- | --- |
| NATS authentication: one key pair per service, least privilege | ✅ done (#7); off on the server until the owner's bootstrap | `TestLeastPrivilege` against the permissions file the chart ships; the k3d job runs with authentication on and requires unknown and missing keys to be rejected |
| GitHub secrets as the only source, sealed for the cluster | ✅ done (#7); the server waits for the owner's [bootstrap](../deploy/orion/README.md#secrets) | `TestSealSecretsRotation` seals and decrypts with a throwaway key; the k3d job lets the real controller decrypt; gitleaks finds nothing |
| Rotation: swap secret, redeploy, nothing breaks | ✅ done (#7) | `TestCredentialRotation` swaps every key while events flow: none lost, none twice, old keys rejected. The k3d job does the same through sealed secrets with zero failed API requests and without a NATS restart |
| Rotation on the server | ⬜ owner only: after the bootstrap | One rotation through the workflow; Argo CD stays `Healthy`, the API answers throughout |
| AWS access through OIDC, no stored keys | 🔨 Terraform module merged (#7), never applied; ⬜ owner only: needs an AWS account | Now: `terraform validate` and `terraform test` with a mocked provider. Then: CI job assumes the role without any AWS secret |

## Stage 5: Front end and analytics (pull request #8)

Design: [ADR 0006](adr/0006-front-end.md). The `Web` job in CI runs every
test named here.

| Item | Status | How it is tested |
| --- | --- | --- |
| Parquet export from `hotline-sim run -parquet`, key figures as JSON with `-kpis` | ✅ done (#8) | `TestParquetReproducesTheKPIs` reads the file back and recomputes every figure (total, per queue, per day, per day and queue) from the rows alone: equal to `internal/kpi` for two scenarios. `TestParquetIsReproducible` |
| Browser report (Parquet + DuckDB-WASM, self-hosted) in the website's look | ✅ done (#8) | Vitest runs the KPI SQL in the real DuckDB on hand-checked rows. Playwright loads the Go-generated week and requires every rendered figure, unfiltered, per day and per queue, to equal the Go KPI JSON; then opens the outage file from disk and rejects broken files. Any request to another server fails the test |
| Live wallboard served by wallboard-api (no extra pod) | ✅ done (#8) | Component tests of the stream reducer, reconnect and backoff. Playwright against the real wallboard handler: first snapshot, live update over SSE, offline with the last figures kept, recovery without reload, a full simulated day at top speed with no layout shift. Go tests for static files, compression, caching, path traversal and a slow SSE client |
| Accessibility and performance | ✅ done (#8) | axe with no violations on both pages, light and dark, desktop and phone, and in the offline state. Lighthouse budgets: performance ≥ 0.9, accessibility, best practices and SEO 1.0, CLS ≤ 0.05 |
| Front end on the server | ⬜ with the next digest bump and the owner's proxy block | `scripts/e2e-k3d.sh` and `scripts/smoke-compose.sh` require the pages and the sample from the image |

## Stage 6: Access and monitoring (pull request #11)

Design: [ADR 0007](adr/0007-access.md) for AWS access,
[docs/monitoring.md](monitoring.md) for metrics, alerts and runbooks. Login
setup on the server: [Dashboard login](../deploy/orion/README.md#dashboard-login).

| Item | Status | How it is tested |
| --- | --- | --- |
| Login for the dashboards: Argon2id passwords, HMAC-signed session cookie (HttpOnly, SameSite=Lax, Secure, `__Host-`), expiry, logout, per-address rate limit, cross-origin check; health, readiness and metrics stay on the ops port | ✅ done (#11) | `internal/app/wallboard/auth_test.go`: API 401 and page redirect without a session, cookie flags, wrong password, expiry, tampered cookies, key rotation (old session valid while the previous key is listed, rejected once it is dropped), password change ends sessions, logout, 429 with `Retry-After` (also behind proxies), cross-origin refusal, open-redirect guard. Playwright (`login.spec.ts`) against the real handler with the login on: redirect, axe on the login page light and dark, error state, sign in and out, an ended session returns to the login. Login off: all earlier tests unchanged |
| Login secrets sealed and rotated like the NATS keys | ✅ done (#11) | `TestSealDashboardLogin`: sealed and decrypted with a throwaway key, nothing in plaintext, unchanged input not resealed, two-step key rotation. CI renders the chart with the login on and requires it to refuse a missing sealed Secret |
| Login on the server | ⬜ owner only: off in `values-orion.yaml` until the secrets bootstrap, `DASHBOARD_*` secrets and the proxy block | Sign in through the public host; a wrong password from outside is logged with the real client address |
| AWS Organization guardrails (SCPs), IAM Identity Center permission sets (read-only PT4H, operator PT1H), time-limited elevation with an Object Lock audit log | ✅ done (#11, validated only, never applied) | `terraform validate` and 14 `terraform test` runs with a mocked provider in the `AWS` job: SCP statements, session limits (longer ones rejected), no AdministratorAccess, only read-only assigned permanently, audit bucket in compliance mode with KMS and versioning, table encrypted with point-in-time recovery, no `*` principal, elevated role at most one hour and only for the executor |
| Request, approval, expiry, audit log | ✅ done (#11, simulated) | `internal/access`: request to approval to grant to expiry, self-approval and non-approvers refused, over-long requests refused, pending requests lapse, early revoke, hash-chained audit log detects edits, inserts, removals and reordering |
| AWS access in a real account | ⬜ owner only: needs the AWS-account decision | Apply the module, request and approve elevation once, find each step in the audit bucket |
| Metrics on the event stream (lag, dead letters, contacts by outcome, logins, HTTP status) | ✅ done (#11) | `TestRulesUseRealMetrics` builds every service and requires every metric a rule uses to be exported |
| Alerts: no events, dead letters, backlog, outage surge, abandon rate, service level, target down or missing, wallboard 5xx, login rate limit | ✅ done (#11) | `TestAlertsFireOnPlantedIncidents` (CI `Test` job, promtool from the pinned Prometheus module): the normal week raises no alert; for ten planted incidents (grid outage and billing run from the scenarios, eight more on top of the normal week) nothing fires before the start and exactly the expected alert fires within its stated time. Every alert needs a runbook entry and an incident |
| Prometheus on the server | ⬜ owner decision: manifests ready in stage 8 (#13), not applied on the server without approval | `helm template` with `monitoring.rules.enabled` passes kubeconform; `promtool check config` on `deploy/monitoring/prometheus.yaml`; live k3d scrape in `checks-monitoring.sh` |

## Stage 7: Telco CRM and MCP server (pull request #15)

Design: [ADR 0008](adr/0008-telco-crm-mcp.md). Contract:
`internal/telco/api`.

| Item | Status | How it is tested |
| --- | --- | --- |
| CRM domain of HelvetiaTel AG: 20 customers, Kombi bundles, devices with diagnostics and remote actions, invoices and credits, five agent profiles | ✅ done (#15) | `internal/telco`: pricing table tests (Duo, Trio with free Mesh Pod, Quattro, Family Advantage); seed is deterministic, synthetic and uses the fixture ids; remote actions resolve exactly the faults they fix; `TestEveryContractRouteAnswers` decodes every REST answer strictly into the contract types |
| Policy trace, drafts with confirmation, four-eyes rule, level-2 limits for the voice AI | ✅ done (#15) | `TestEvaluateChange`, `TestEvaluateDecisionFourEyes`, `TestFourEyesOverREST`: approver = requester refused; the level-2 AI refused above CHF 100 and for SIM swap, cancellation, optical dispatch; only the drafting agent confirms, within 15 minutes |
| Hash-chained JSONL journal (fsync, torn-line repair, verification) | ✅ done (#15) | `TestJournalFlippedByteFailsAtThatSeq` (fails at exactly seq 3), torn-line and restart tests; `TestReplayRebuildsTheSameState` and `TestJournalAcrossRestart` require identical state and head; k3d hook deletes the pod (same head when a volume is mounted, a valid fresh chain with `emptyDir` in CI) |
| MCP server on port 8090: 14 tools, SHA-256 bearer tokens, origin check, rate limit | ✅ done (#15) | Golden `tools/list` per token and golden JSON-RPC transcripts in `internal/app/crm/testdata/mcp`; strict schema validation with `jsonschema/v6`; 401, 403, 429 and token rotation tests; smoke and k3d hooks call `initialize`, `tools/list` and denied calls |
| Hardened proxy in wallboard-api | ✅ done (#15) | `crmproxy_test.go`: header scrubbing, browser host kept for the cross-origin check, path guard (dot segments, encoded slash and backslash), 64 KiB body limit, SSE pass-through against the real service |
| Call Lab: five deterministic scenarios on a copy-on-write fork (plus `tv_box_freeze`) | ✅ done (#15) | `TestCallLabScenarios`: same transcript on every run, golden transcripts, shared state and journal unchanged afterwards, events reach the live stream |
| ElevenLabs blueprints (no credits used) | ✅ done (#15) | `TestBlueprintParity` against the server's tool registry and token split; `TestBlueprintsHoldNoSecrets`; no call to ElevenLabs anywhere |

## Stage 8: In-cluster Prometheus monitoring (pull request #13)

Installing on the server waits for the owner.

| Item | Status | How it is tested |
| --- | --- | --- |
| Prometheus manifests (pinned by digest, ClusterIP only, namespaced Role, ingress-only policy, 384Mi cap) | ✅ done (#13) | `TestInClusterPrometheusIsLocked`; `TestRulesShippedToTheInClusterPrometheus` (ConfigMap = `deploy/monitoring/`, checksum); `TestRulesLoadInTheInClusterPrometheus` (`promtool check config`, 30 s and 5 s); `kubeconform` in CI; k3d hook `checks-monitoring.sh` requires every target `up`, both rule groups loaded and port 9090 closed to other pods |
| CRM, level-2 and MCP alert rules | ✅ done (#13) | `TestAlertsFireOnPlantedIncidents`: 7 new planted incidents (18 total), including "crm-service off fires nothing"; `TestRulesUseRealMetrics` against `crm.New` |
| `/api/v1/monitoring/status`: reduced summary, fixed upstream paths, 2 s timeout, 10 s cache | ✅ done (#13) | `monitoring_test.go` (`-race`) against a fake Prometheus: startup URL validation, timeout, 5xx, bad JSON, redirect, cache, concurrent requests, no passthrough; k3d hook requires the targets in the summary |
| Prometheus on the server | ⬜ owner decision | `deploy/orion/monitoring.sh` (`TestMonitoringShRendersTheManifests`) and `deploy/orion/argocd-monitoring.yaml`, tested in k3d only; nothing applied on the server |

## Stage 9: Live traffic flow and operations workspace UI (pull request #14)

Routes: `/`, `/wallboard`, `/flow`, `/crm`, `/queues`, `/agents`,
`/call-lab`, `/report`.

| Item | Status | How it is tested |
| --- | --- | --- |
| Route-split workspace shell (≤ 18 kB gz), persona selector, typed CRM client | ✅ done (#14) | `scripts/budget.ts` fails `npm run build` above 18 kB (shell: 14.9 kB gz) or 8 kB (`/flow`: 5.8 kB gz); `crm-api.test.ts`; `pages.spec.ts` checks that each page is its own chunk |
| `/` wallboard with the Erlang C AI-deflection slider and active alerts | ✅ done (#14) | `erlang.test.ts` golden values from `internal/kpi`; `workspace.spec.ts` |
| `/flow` Canvas particle view with table fallback and reduced motion | ✅ done (#14) | `flow.test.ts` (step reducer, 600-particle cap); Playwright and axe light, dark, phone (375 px); Lighthouse on `/flow` |
| `/crm`, `/queues` (level-2 console, audit chain check), `/agents`, `/call-lab` | ✅ done (#14) | 87 Vitest tests; 58 Playwright and axe tests against the real `crm-service` (0 violations light/dark/375 px); Lighthouse across 5 routes (15 runs); `smoke-compose.d/checks-web.sh` |
| Recorded demo (`demo.spec.ts`, video in the `web-reports` artifact) | ✅ done (#14) | Playwright project `demo` with `video: on`, in the `Web` job on every build |

## Stage 10: Integration and release (pull requests #12–#15 + polish)

| Item | Status | How it is tested |
| --- | --- | --- |
| Contracts and stubs: `internal/telco/api`, stub `crm-service`, proxy and monitoring routes, all page routes, chart keys, hook runners in the end-to-end scripts | ✅ done (#12) | `fixtures_test.go` decodes every fixture strictly; `crm_test.go` answers every contract route and the MCP handshake; `TestOrionPinsCRMServiceOnlyWhenEnabled` |
| Merge Monitoring (#13), CRM+MCP (#15) and Workspace UI (#14) with all required checks green | ✅ done (#13, #14, #15) | All 10 CI checks green on every merge, including Playwright against the real `crm-service` and k3d E2E with live Prometheus scraping `crm-service` |
| Documentation (`HANDOFF.md`, `README.md`, `architecture.md`, `roadmap.md`) and `kubeconform` check on `deploy/orion/monitoring/` | ✅ done | Verified in CI |
| `crm-service`, Prometheus and ElevenLabs on the server | ⬜ owner only: digest bump with `crmService.enabled`, `deploy/orion/monitoring.sh`, dashboard login before `publicWrites`, Caddy block, MCP tokens, ElevenLabs blueprint registration | `/mcp` answers `initialize` through the public host; Prometheus targets `up` |

## Stage 11: Enterprise Telco CRM, Catalog Studio & Multi-User RBAC (v3 Wave A)

Routes added: `/catalog` (*Catalog studio*), `/admin/users` (*Accounts and governance*), plus lazy `Cmd+K` quick switcher across all routes.

| Item | Status | How it is tested |
| --- | --- | --- |
| Multi-user Argon2id accounts (bootstrap Sealed Secret + CRM-managed CRUD), 6 platform roles (`agent_l1`..`admin`), `X-Hotline-View-As` live role switcher & route/API enforcement | 🔨 in progress (Wave A) | Go `-race` tests in `internal/app/wallboard/accounts_test.go` and `internal/telco/v3_test.go`; Playwright login + `/admin/users` E2E and Vitest unit tests; Helm `crmService.resources.limits.memory` bumped to `256Mi` for Argon2id headroom |
| Editable product catalog, Kombi Duo/Trio/Quattro discount editor, retention offers manager, and regulatory price announcements granting fee-free special cancellation rights | 🔨 in progress (Wave A) | Go `-race` tests (`catalog_ops.go`, `rest_v3.go`); `/catalog` Vitest & Playwright + axe E2E tests |
| Customer onboarding with live Swiss PLZ fibre availability check (`/v1/coverage`), master data editing & rural address move warnings, unified Customer 360 timeline | 🔨 in progress (Wave A) | Go `-race` tests (`customers.go`, `coverage.go`, `timeline.go`); `/crm` Vitest & Playwright + axe E2E tests |
| Full contract lifecycle (ordinary/extraordinary/provider cancellation, calculated effective date & ETF, retention saves, lifecycle clock ticker terminating contracts, deprovisioning devices & issuing final settlement invoices) | 🔨 in progress (Wave A) | Go `-race` tests (`lifecycle.go`, `v3_test.go`); `/crm` lifecycle ticker Vitest & Playwright E2E tests |
| Itemised Swiss billing (8.1% MWST, 27-digit QR reference, printable Swiss QR-Bill dialog, `qr_bill`/`lsv`/`card`/`twint` payments, 5-stage dunning escalation, line items, manual invoices) & 19 MCP tools | 🔨 in progress (Wave A) | Go `-race` tests (`billing.go`, MCP golden tests); `/crm` billing & QR-Bill Vitest + Playwright + axe E2E tests; shell chunk `≤ 18 kB gz`, Lighthouse 100/100/100/90+ |

## Stage 12: v4 live control room (Waves E0–F merged into Wave G)

Routes added: `/monitor` (*Live operations*), `/routing` (*Routing hub*),
`/flows` (*Flow Studio*), `/integrations` (*API docking, mock only*),
`/adherence` (*Real-time adherence*). Engines: `internal/acd`, `internal/opsbus`,
`internal/routingcfg`, `internal/flowengine`, `internal/integrations`,
`internal/rta` (ADRs 0009–0011), wired in `internal/app/crm/mod_*.go`.

| Item | Status | How it is tested |
| --- | --- | --- |
| Merge of the six engine branches (`feat/v4-e0-contracts`, `-e1-acd`, `-e3-routing`, `-f1-flows`, `-f2-integrations`, `-f3-adherence`) with lint clean-ups | 🔨 in progress (Wave G) | All engine tests under `go test -race ./...`; `golangci-lint` 0 issues |
| G0 realism in `internal/acd` (opt-in `Options.Realism`): caller patience and `interaction.abandoned`, repeat callers, wrap-up codes with ACW duration (`call.wrapup`), synthetic All-IP SIP/Q.850 metadata (no ISDN), ZH/BE/GE/TI sites with language spillover (RM → DE, FR → Biel/Bienne), site outage | 🔨 in progress (Wave G) | `realism_test.go`: `TestAbandonEmitsEventWithSIP487`, `TestAbandonCancelledOnAssign`, `TestAbandonRateRisesWithWait`, `TestWrapUpRecordedOnCallEnd`, `TestSIPLegCausesConsistent`, `TestRomanshSpillsToGerman`, `TestFrenchSpillsFromGenevaToBiel`, `TestSiteDownDropsCallsAndSpills`, `TestRepeatCallerLinksOriginal`, `TestRealismIsDeterministic`, `TestRealismOffKeepsStream` |
| Wiring: `GET /v1/ops/stream` (hello, snapshot, deltas, `Last-Event-ID` resume), `/v1/acd/*` (snapshot, commands with `dry_run=1` Erlang-C preview, trace, chaos), `/v1/routing/*`, `/v1/flows/*`, `/v1/integrations/*` (mock only), `/v1/rta/*` (named by default, `?pseudonymize=1`) | 🔨 in progress (Wave G) | `mod_v4_test.go`: `TestV4OpsStreamSnapshotDeltaAndResume`, `TestV4CommandsDryRunAndRoles`, `TestV4ChaosSiteDown`, `TestV4RoutingPublishAndEmergency`, `TestV4FlowsRoundTripPublishDebug`, `TestV4IntegrationsMockOnly`, `TestV4AdherenceNamedByDefault`, `TestV4ACDSnapshotIsAliveAndRealistic` |
| Five CSP-safe pages (no `style=`, no new dependencies, one lazy chunk each) | 🔨 in progress (Wave G) | Vitest: `monitor.test.tsx`, `routing.test.tsx`, `flows.test.tsx`, `integrations.test.tsx`, `adherence.test.tsx`; `scripts/budget.ts` (shell ≤ 18 kB gz) |

## Stage v4.5: Fullscreen control-room UI

Edge-to-edge frame for 1440×900, 1920×1080 and 2560×1080, dark first with an
equal light theme. Slices 1, 2, 4 and 6 of the v4.5 UI spec, plus the
`Panel` primitive of slice 3; no new dependency, no Go or Helm change.

| Item | Status | How it is tested |
| --- | --- | --- |
| Design tokens (`web/src/tokens.css`): five obsidian surface steps, hairline edges, ink scale, status trios (ok ● / warn ▲ / breach ■), ring, AI/human, channel and simulation colours as `light-dark()` pairs; `<html data-theme>` overrides the system; the old names (`--page`, `--surface`, `--ink`, `--line` …) stay as aliases; WFM, inbox and portal tokens follow the theme too | 🔨 in review | `test/tokens.test.ts` converts OKLCH to sRGB and checks every text pair at 4.5:1 on four surfaces and every mark at 3:1, light and dark; axe 0 violations light and dark on every route (`pages.spec.ts`, desktop and 375 px) |
| App frame: grouped, collapsible rail (Operations, Planning, Automation, Customers, Admin; `[` toggles, arrow keys walk the links), 48 px status topbar (breadcrumb, reserved emergency slot fed by critical alerts, simulation badge, Zurich clock, ⌘K, persona, theme, kiosk with `F` and `?kiosk=1`), no `max-width`, only the canvas scrolls; icons in a cached `/icons.svg` sprite | 🔨 in review | `test/shell.test.tsx` (groups, roving tab stop, emergency slot, no monitoring poll without the wallboard role); `pages.spec.ts` keyboard and back-button navigation, no horizontal overflow at 375 px; `wallboard.spec.ts` kiosk test; `scripts/budget.ts`: shell JS 17.8 kB of 18 kB gz, new shell CSS budget 8.8 kB of 9 kB gz |
| `/` war room: status strip, hero panels with gauge and five-minute trend, KPI tiles with thresholds (`wallboard/thresholds.ts`), Erlang panel, queue table sorted by urgency with glyphs and heat; 12/16/20 columns by canvas width (container queries); zero scroll from 100rem × 52rem | 🔨 in review | `wallboard.spec.ts`: 1920×1080 and 2560×1080 without scrolling and edge to edge, layout shift < 0.02 over a simulated day, reduced motion leaves no running animation; `shell.test.tsx` thresholds and trend baseline; all `data-testid`s unchanged (`wallboard.test.tsx`) |
| CSP: no `style` attribute left (`/flow` stage ratio in CSS, report tooltip through CSSOM custom properties); `api/monitoring.ts` split out so the shell no longer carries the CRM client | 🔨 in review | `test/csp.test.ts` (no `style=` or `dangerouslySetInnerHTML` in any `.tsx`; stage ratio equals `flow/model.ts`); Playwright fails on any CSP console error; Lighthouse 5 routes × 3 runs |
| v4 pages in the rail: `/monitor` (Operations), `/adherence` (Planning), `/routing` and `/flows` (Automation), `/integrations` (Admin), each with its own symbol in `/icons.svg` | 🔨 in review | `test/shell.test.tsx`: `gives every page its own symbol from the sprite` (every icon exists, none twice) and the group order; `scripts/budget.ts` shell JS ≤ 18 kB gz |
| Desk and WFM on container-query grids (slice 5), v4 pages restyled on panels and tokens (slice 7), remaining page CSS on panels and tokens (slice 8) | ⬜ open | — |

## Stage v4.5 Wave H: Flex showpieces

Routes added: `/warroom` (*Executive war room*, Operations) and `/twin`
(*Time machine*, Planning); the agent copilot sits in `/workspace`. All
contracts and customers are synthetic, nothing leaves the process (the
ticketing fault goes to the in-process mock), the copilot is rule-based and
costs 0 CHF. Signalling stays SIP + Q.850 (no ISDN). No new Go or npm
dependency; no `style=` attribute.

| Item | Status | How it is tested |
| --- | --- | --- |
| Deterministic time travel in `internal/acd/replay.go`: event-sourced `Scenario` (seed, staff, queues, arrival script, scripted changes), `Checkpoint` with a state fingerprint, `Fork` into independent engines, what-ifs `ring_expand` (Ring-Routing tweak), `add_agents`, `overflow` (donor queue behind an emergency ring), `RunTwin` side by side with SL, abandon, AHT and B2B SLA credits (`SLAContract`, pure `Accrue` with credit ladder and cap) | 🔨 in review | `replay_test.go`: `TestReplayForkDeterministic` (identical checkpoints, four concurrent baseline forks bit-identical, what-if diverges, same arrivals in both futures), `TestTwinComparisonComputesCHFSaved`, `TestAccrueLadderAndCap` (`-race`) |
| `GET /v1/warroom/snapshot`: SL, abandon rate, caller mood, penalty risk in CHF per synthetic contract as a ticker that only rises within a Zurich day, three-sentence rule-based briefing (root cause, breaching contracts, recommendation with the last twin delta), ZH/BE/GE/TI status and spillover flows (language RM→DE, site FR GE→BE, failover) | 🔨 in review | `mod_warroom_test.go`: `TestWarRoomSLAPenaltyTicker` |
| `POST /v1/chaos/scenario` 7-step guided «Glasfaserschnitt Zürich-Altstetten» (trigger / step / reset): surge ×3, call wave, outage announcement (emergency), ticketing mock 503, Zürich site down (SIP 503 / Q.850 38, failover to Bern), B2B credits, rewind link into `/twin`; reset restores site, demand, emergency and mock | 🔨 in review | `TestChaosZurichFiberCutSteps` (roles, every step's effect, briefing names the cause, 409 after step 7, clean reset) |
| `POST /v1/twin/run`: scripted fiber-cut morning of the seed contact center (09:00–11:00, cut at 09:42), rewind 0..90 min, horizon 10..60 min, supervisor / admin / WFM / product roles | 🔨 in review | `TestTwinRunEndpoint` (deterministic, every strategy improves SL with identical arrivals, briefing cache) |
| `POST /v1/copilot/suggest`: trilingual DE/FR/IT lexicon, sentiment -1..1, markers with evidence, next-best action with reasons, policy refs and a script line in the caller's language, two wrap-up codes of `/workspace`; open to anonymous visitors like Call Lab | 🔨 in review | `TestCopilotTrilingualSuggestions` |
| Pages `/warroom` (tiles, ticker, briefing, Swiss SVG map with arcs and dashed failover, chaos stepper, kiosk mode), `/twin` (rewind slider, strategies, two SVG curves, delta table with CHF saved, fingerprint proof), desk copilot (thermometer, NBA card, one-click wrap-ups); one lazy chunk each | 🔨 in review | Vitest `warroom.test.tsx`, `twin.test.tsx`, `copilot.test.tsx` (each asserts no `[style]`), Playwright `pages.spec.ts` for `/warroom` and `/twin` (axe light and dark, desktop and 375 px, no overflow); `scripts/budget.ts`: shell JS 17986 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| `/warroom` polish & bridge: contracts table wraps its text columns so the credit column is never clipped (1440/1920/2560 px); map arc labels placed collision-free on dark pills (same-route arcs fan out); "ACD live world" note linking `/monitor` and `/`; chaos feedback line (step activated, waiting delta, link to `/monitor`); quiet-shift hint on `/` when no agent is logged in | 🔨 in review | Vitest `warroom.test.tsx` (label layout clear of sites, names and each other; feedback with measured delta; bridge links), `wallboard.test.tsx` (quiet hint only at 0 logged in); `scripts/budget.ts`: shell JS 17892 B of 18000 B gz, shell CSS 8779 B of 9000 B gz; Playwright `pages.spec.ts` `/warroom` axe light and dark with the feedback line |

## Stage v5: HelvetiaTel storefront & customer login (`/helvetiatel`, `/portal/login`)

HelvetiaTel AG is fictional. Every storefront and portal page carries the
non-dismissible fiction banner and the footer stamp, sends `X-Robots-Tag:
noindex` and a CSP of its own without `wasm-unsafe-eval` or third-party
origins. Path based on the existing host: no DNS, Caddy or Helm change.

| Item | Status | How it is tested |
| --- | --- | --- |
| Storefront API in `crm-service` (`mod_storefront.go`): live catalog, quote with the CRM's own pricing engine and the VAT taken out of the inclusive price (never added), coverage via `telco.CheckCoverage`, public ZH/BE/GE/TI status from WFM incidents and ACD sites, simulated checkout creating customer, contracts, first QR invoice, customer login, inbox ticket, CRM and ops-bus events; contact form with deterministic AI triage, deflection on known outages, honeypot; per-address quotas (orders 3/h, messages 5/h), daily caps (200 orders, 500 messages) that survive a demo reset | 🔨 in review | `TestStorefrontVATIncludedNotDoubled`, `TestStorefrontCheckoutCreatesCRMRecords`, `TestStorefrontRateAndDailyCap`, `TestContactFormTriageIntoInbox`, `TestPublicStatusReflectsOutage` (`go test -race ./internal/app/crm/...`) |
| Customer realm in `wallboard-api` (`customer_auth.go`): own cookie `__Host-hotline_customer_session` (HMAC, audience `customer`, 30 min idle, 8 h absolute, `SameSite=Strict`), Argon2id demo accounts `C-1001`…`C-1030` (public password `demo-helvetiatel`) under the shared two-slot hash limit, allowlist proxy that sets `X-Hotline-Customer` from the session only; the staff proxy refuses `/shop`, `/customer-portal` and `/internal`; staff `/portal` unchanged | 🔨 in review | `TestCustomerSessionIsolatedFromStaff`, `TestCustomerCannotSpoofOtherCustomerID` (`go test -race ./internal/app/wallboard/...`) |
| Front end: `web/src/shop/` (editorial hero with Canvas 2D particle Switzerland and live pulse, configurator, checkout, coverage map, status, contact) and `web/src/customer/` (login with demo personas, dashboard, QR-bill marked NICHT EINZAHLEN, simulated payment, upgrade, cancellation with one retention offer, tickets, AI support scoped to the session); lazy chunks loaded by `main.tsx`, no `style=`, no new dependency | 🔨 in review | Vitest `src/shop/shop.test.tsx`, `src/customer/customer.test.tsx`, `test/csp.test.ts`; `scripts/budget.ts` shell JS 17.9 kB of 18 kB gz, shell CSS unchanged |
| Owner decisions: public orders on `orion`, `CUSTOMER_SESSION_KEY_FILE` as Sealed Secret, own host `helvetiatel.dennisdiepolder.com`, customer credentials surviving a restart (journal) | ⬜ owner only | — |

## Stage v5.1: Public live deployment board (`/deploy`)

The release pipeline becomes visible: a public, read-only board follows a
rollout from the commit to the cluster, and the storefront shows a quiet
toast while an update rolls out. Public-safe by construction: the webhook
accepts only an allowlist (`phase`, `short_sha`, `title`, `services` with five
known names and four states) and refuses everything else; nothing but these
fields, timestamps, the duration and the last ten rollouts ever reaches a
browser. No new Go or npm dependency; no `style=` attribute; no DNS, Caddy
or Helm change (without `DEPLOY_WEBHOOK_SECRET_FILE` the webhook answers 503
and the board stays idle).

| Item | Status | How it is tested |
| --- | --- | --- |
| `wallboard-api` (`deploy.go`): `POST /api/v1/deploy/webhook` with `X-Deploy-Signature: sha256=<hex>` (HMAC-SHA256, constant-time compare, secret file read per request so a rotation needs no restart, 503 without secret, 401 on a bad signature, 8 KiB body, `DisallowUnknownFields`, phase / SHA / service validation, title stripped of control characters and cut to 80); public `GET /api/v1/deploy/status` and `GET /api/v1/deploy/stream` (SSE, heartbeat, slow clients dropped, 200 streams max); ring history of 10; a silent active rollout expires to idle after 30 min; `/deploy` page under the storefront CSP; no session needed (like the voice webhook) | 🔨 in review | `TestDeployWebhookRejectsWithoutSecret`, `TestDeployWebhookHMACVerify`, `TestDeployWebhookStrictAllowlist`, `TestDeployPublicStatusSanitized`, `TestDeploySSEBroadcast`, `TestDeployStaleRolloutExpires` (`go test -race ./internal/app/wallboard/...`) |
| Front end: `web/src/deploy/` (Commit → CI → Cosign Sign → GHCR → Argo CD → Rollout → Live as animated SVG stages with arrow-key navigation, five service pills, skew-free elapsed timer, history table, `aria-live` announcements, reduced motion) as its own chunk from `main.tsx`; `web/src/shop/deploy-toast.tsx` on `/helvetiatel` (active: «Update rollt gerade aus (sha) — Live ansehen», live: check for 6 s, idle or failed: hidden, dismissible) | 🔨 in review | Vitest `src/deploy/deploy.test.tsx` (asserts no `[style]`), `src/shop/shop.test.tsx`; `scripts/budget.ts`: shell JS 17848 B of 18000 B gz (+48 B for the route), shell CSS 8779 B of 9000 B gz (unchanged) |
| `release.yml`: optional, non-failing steps `building`, `signing`, `syncing`, `failed` through `scripts/deploy-notify.sh`, skipped without the `DEPLOY_WEBHOOK_URL` variable and a no-op without the `DEPLOY_WEBHOOK_SECRET` secret | 🔨 in review | YAML parsed; no new action |
| Owner decisions: `DEPLOY_WEBHOOK_SECRET_FILE` as Sealed Secret on `orion`, `DEPLOY_WEBHOOK_URL` / `DEPLOY_WEBHOOK_SECRET` in GitHub, cluster-side `rolling_out` / `live` reports (for example an Argo CD notification) | ⬜ owner only | — |

## Stage v5.2: L1 Auto-Resolve Inbox (Decision Preview + Accept / Deny)

Human-in-the-loop L1 automation in `/inbox`: the agent asks for a decision
preview, reads the exact reply and credit, and accepts or denies. Nothing
changes before the decision, and every decision is journaled first in the
hash-chained audit log (`inbox.auto_resolve_decided`, audited only).

| Item | Status | How it is tested |
| --- | --- | --- |
| Tiered Kulanz / temper policy (`internal/omni/autoresolve.go`): Privat CHF 20 `calm_standard` (threshold 85 %), Business CHF 100 `sla_focused` (outage and SLA breach escalate at once, threshold 80 %), VIP CHF 250 `proactive_warm` (enterprise roster, medium risk fast-tracked to L2, CHF 25 complaint gesture, threshold 70 %); risk `low`/`medium`/`high`, verdict `auto_resolve_l1`/`escalate_l2`, actions `resolve_with_reply`/`credit_and_resolve`/`escalate_l2`, replies in DE/FR/IT/EN | 🔨 in review | `TestAutoResolveTieredPolicyLimits` (credit at each cap resolves, one Rappen over escalates; private vs. VIP threshold; business outage; VIP fast-track), `TestAutoResolveReplyLanguages` (`go test -race ./internal/omni/...`) |
| Optional Gemini LLM behind the FinOps gate: only with `GEMINI_API_KEY_FILE` mounted (read per preview, rotatable) and when the estimate fits the shared daily/monthly cap (`AuthorizeLLM` reserves, `SettleLLM` books the real tokens); otherwise the zero-cost deterministic analyzer (`mode: "simulated"`). The model may only rewrite summary and reply and lower the confidence; verdict, action and credit stay with the policy; no customer name or id in the prompt | 🔨 in review | `TestAutoResolvePreviewSimulatedFallback` (no key, closed gate and failing endpoint: zero cost, no spend, no request when closed), `TestAutoResolvePreviewLiveLLMCannotRaiseCredit` |
| `POST /v1/tickets/{id}/auto-resolve/preview` and `/decision` (`accept` executes reply, goodwill credit within the tier cap and the agent's own approval limit, resolve or escalate; `deny` needs a reason, adds an internal note and leaves the ticket open); single-use previews with 15 min TTL, refused when the ticket changed after the preview | 🔨 in review | `TestAutoResolveAcceptExecutesActionAndAudits`, `TestAutoResolveDenyKeepsTicketOpen`, `TestAutoResolveExceedingCapEscalatesL2` (`go test -race ./internal/app/crm/...`) |
| Obsidian Decision Preview card in the ticket detail pane (`web/src/inbox/autoresolve.tsx`): summary, stepped CSS confidence bar with tier threshold mark, segment badge (`Privat CHF 20` / `Business CHF 100` / `VIP CHF 250`), mode pill (`Simulated · 0 CHF` / `Live LLM`), exact reply + credit + action, Accept / Deny with journaled reason; no `style=`, no new dependency, preview only on demand | 🔨 in review | Vitest `src/inbox/inbox.test.tsx` (preview + accept, deny needs a reason, no `[style]`, bar step helper), `test/csp.test.ts`; `scripts/budget.ts` shell JS 17815 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| Owner decision: mount a Gemini key on `orion` (Sealed Secret → `GEMINI_API_KEY_FILE`, optional `GEMINI_MODEL`) | ⬜ owner only | — |

## Live Voice Studio: caller identity and live audio

`/voice` lets the person at the microphone pick who they are, and speak with
Nina (L1) or Alexander (L2). No new Go or npm dependency, no API change.

| Item | Status | How it is tested |
| --- | --- | --- |
| "Call as…" picker: showcase callers first, every other CRM customer, an anonymous caller; quick prompts follow the choice (`web/src/voice/callers.ts`, `caller.tsx`) | 🔨 in review | Vitest `src/voice/voice.test.tsx` (order, prompts, unknown date of birth, CRM down, dates of birth equal to `internal/telco/seed.go`) |
| Caller Cheat-Sheet "(only you see this)", apart from Customer 360; Customer 360 opens only after the verification, no longer when a name is heard | 🔨 in review | Vitest `src/voice/voice.test.tsx`; Playwright `e2e/voice.spec.ts` against the real CRM |
| Live voice with the client of `/edu/desk`, now shared (`web/src/lib/voice.ts`): microphone, playback, barge-in, mute, transcript, typed lines, hang-up at the budget limit. Text / Sim (0 CHF) is the default and the fallback when budget, microphone or ElevenLabs refuse; it no longer asks for a signed URL, which with a mounted key used up a live call | 🔨 in review | Vitest `src/lib/voice.test.ts`, `src/voice/voice.test.tsx`; Playwright `e2e/voice.spec.ts` (synthetic microphone, ElevenLabs played by the test), `e2e/pages.spec.ts` (axe, phone and desktop); `TestCRMProxyBlocksInternalVoiceRoutesAndServesWaveDPages` (CSP and Permissions-Policy); `scripts/budget.ts`: shell JS 17959 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| Owner: one live call on `/voice` against the real agents, with the MCP server connected | ⬜ owner only | — |

## Stage v6: Agent Edu Suite

Onboarding for new agents: practice calls against a scripted caller, micro
lessons during a paused call, quests per product family, a studio for
trainers, transcripts with missions, a mandate matrix and a simulated agent
workspace. Everything specific to a client lives in one `edu-pack.v1` document
([specification](edu-pack-spec.md)). Synthetic data and pseudonyms only, no
ranking, no model call except in the optional live voice mode. Packs, calls and progress live in memory. No new Go or
npm dependency, no `style=` attribute, no DNS, Caddy or Helm change.

| Item | Status | How it is tested |
| --- | --- | --- |
| Wave EDU-1: pack format, JSON Schema, validation, HelvetiaTel starter pack (de, fr, it, en), authoring store, deterministic practice engine with pause-and-learn, scorecard, XP, mastery and locked boss calls (`internal/edu`) | 🔨 in review | `go test -race ./internal/edu/...`: `TestEduPackValidation`, `TestEduEveryScenarioIsWinnable`, `TestEduPauseAndLearnFlow`, `TestEduBossCallLockedUntilMastery`, `TestEduPackImportExportRoundTrip`, `TestEduSpecDocument` |
| Wave EDU-2, API: `/v1/edu/*` in `crm-service` (packs, authoring, validation, progress, sessions), modules outside a call, difficulty override, authoring for product managers, supervisors and administrators only, 4 MiB body limit for packs only, pages behind the staff login | 🔨 in review | `TestEduPackExportImport`, `TestEduAuthoring`, `TestEduValidationErrors`, `TestEduRoles`, `TestEduPauseAndLearnSession`, `TestEduStandaloneWBTSubmitAndReset`, `TestEduStandaloneWBT`, `TestEduDifficultyOverride`, `TestEduPagesNeedASession`, `TestCRMProxyPackBodyLimit` |
| Wave EDU-2, pages: `/edu`, `/edu/desk`, `/edu/quests`, `/edu/studio` as a site of their own (`web/src/edu/`, lazy chunk from `main.tsx`) | 🔨 in review | Vitest `src/edu/edu.test.tsx`, `test/csp.test.ts`; Playwright `e2e/edu.spec.ts` and `e2e/pages.spec.ts` (axe, phone and desktop); `scripts/budget.ts`: shell JS 17937 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| Live voice on `/edu/desk`: speak with the ElevenLabs caller agent (microphone up, voice down, barge-in, live transcript, mute, hold during Pause & Learn, hang-up at the budget limit), Text-Sim (0 CHF) as default and fallback, graded by the same engine (`web/src/lib/voice.ts`, `web/src/edu/live.tsx`) | 🔨 in review | Vitest `src/lib/voice.test.ts`, `src/edu/edu.test.tsx`; Playwright `e2e/edu-voice.spec.ts` (synthetic microphone, ElevenLabs played by the test); `TestEduPagesNeedASession` (CSP and Permissions-Policy on `/edu/*`); `scripts/budget.ts`: shell JS 17937 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| Owner: one live call on `/edu/desk` against the real agent, and allow the `language` override of the caller agent so that it greets in the language of the call | ⬜ owner only | — |
| v2, sandboxes: deep-cloned, resettable copy of a starter pack per learner (`internal/edu/staging.go`, `/v1/edu/sandboxes`) | 🔨 in review | `TestEduSandboxIsIsolated`, `TestEduSandboxAndRecordingRoutes`, `TestEduSandboxResetRoute` |
| v2, transcripts: text recording of every finished call with rubric hits and misses, step-by-step calibration replay, missions assigned from the misses (`internal/edu/transcripts.go`, `/edu/transcripts`) | 🔨 in review | `TestEduRecordingAndMissions`, `TestEduMissionSelfReport`, `TestEduRecordingLimitPerLearner`; Vitest `src/edu/edu-v2.test.tsx`; Playwright `e2e/edu-v2.spec.ts` |
| v2, aptitude questions during a call with the clock stopped, and the Suitability Board: readiness per mandate under an alias, sorted by alias, team view for supervisors and administrators only (`internal/edu/aptitude.go`, `/edu/board`) | 🔨 in review | `TestEduAptitudeBank`, `TestEduAptitudeNeverTouchesTheCall`, `TestEduBreakEndsWithTheNextStep`, `TestEduAptitudeDrawsFreshQuestionsFirst`, `TestEduBoard`, `TestEduAptitudeAndBoardRoutes` |
| v2, fair play: a running quiz closes learning material in the other tabs of the browser, over SSE and BroadcastChannel (`internal/edu/guard.go`, `web/src/edu/guard.ts`) | 🔨 in review | `TestEduGuard`, `TestEduGuardStream`; Vitest `src/edu/edu-v2.test.tsx`; Playwright `e2e/edu-v2.spec.ts` with three tabs |
| v2, lesson permalinks `/edu/wbt/{pack}/{wbt}` with copy-link, mandatory campaigns, and `/edu/workspace` with presence, Sim Idle push and simulated calls (`internal/edu/workspace.go`) | 🔨 in review | `TestEduCampaigns`, `TestEduSimIdlePush`, `TestEduReadyOffersCalls`, `TestEduCampaignAndWorkspaceRoutes`, `TestEduPagesNeedASession`; Playwright `e2e/edu-v2.spec.ts`, `e2e/pages.spec.ts` (axe, phone and desktop); `scripts/budget.ts`: shell JS 17945 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| v2, dead air: a caller who hears nothing asks, complains and hangs up, by temper and difficulty, in Text-Sim and live voice; a hang-up assigns a mission; paused during lessons, can be switched off (`internal/edu/silence.go`, `web/src/edu/silence.tsx`) | 🔨 in review | `TestEduSilenceThresholds`, `TestEduSilenceSpeaksTheLanguageOfTheCall`, `TestEduSilenceNeverDrainsTwice`, `TestEduSilenceStartsAgainWhenTheAgentIsHeard`, `TestEduSilenceWaitsForLessonsAndBreaks`, `TestEduSilenceHangUp`, `TestEduSilenceRoute`; Vitest `src/edu/silence.test.tsx`; Playwright `e2e/edu.spec.ts`; `scripts/budget.ts`: shell JS 17942 B of 18000 B gz, shell CSS 8779 B of 9000 B gz |
| Owner: one live call on `/edu/desk` in which you say nothing, to hear how the real caller agent speaks the dead-air lines and hangs up | ⬜ owner only | — |
| Right answers stay on the server: the pack sent to the browser still contains `correct_index`, so the fair-play lock stops looking up, not developer tools | ⬜ open | — |
| Keeping packs and progress across restarts | ⬜ open | — |
| Owner decision: works-council agreement on who may see progress and the Suitability Board, for how long and for what purpose, before a pilot | ⬜ owner only | — |
