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
| Repository protection (protected `main`, secret scanning, Dependabot, read-only Actions token) | ✅ done | Applied with `scripts/repo-settings.sh`: pull request, linear history and eight green checks required on `main` |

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

## Stage 5: Front end and analytics

Design: [ADR 0006](adr/0006-front-end.md). The `Web` job in CI runs every
test named here.

| Item | Status | How it is tested |
| --- | --- | --- |
| Parquet export from `hotline-sim run -parquet`, key figures as JSON with `-kpis` | 🔨 PR open | `TestParquetReproducesTheKPIs` reads the file back and recomputes every figure (total, per queue, per day, per day and queue) from the rows alone: equal to `internal/kpi` for two scenarios. `TestParquetIsReproducible` |
| Browser report (Parquet + DuckDB-WASM, self-hosted) in the website's look | 🔨 PR open | Vitest runs the KPI SQL in the real DuckDB on hand-checked rows. Playwright loads the Go-generated week and requires every rendered figure, unfiltered, per day and per queue, to equal the Go KPI JSON; then opens the outage file from disk and rejects broken files. Any request to another server fails the test |
| Live wallboard served by wallboard-api (no extra pod) | 🔨 PR open | Component tests of the stream reducer, reconnect and backoff. Playwright against the real wallboard handler: first snapshot, live update over SSE, offline with the last figures kept, recovery without reload, a full simulated day at top speed with no layout shift. Go tests for static files, compression, caching, path traversal and a slow SSE client |
| Accessibility and performance | 🔨 PR open | axe with no violations on both pages, light and dark, desktop and phone, and in the offline state. Lighthouse budgets: performance ≥ 0.9, accessibility, best practices and SEO 1.0, CLS ≤ 0.05 |
| Front end on the server | ⬜ with the next digest bump and the owner's proxy block | `scripts/e2e-k3d.sh` and `scripts/smoke-compose.sh` require the pages and the sample from the image |

## Stage 6: Access and monitoring

| Item | Status | How it will be tested |
| --- | --- | --- |
| Login for the dashboards (no public admin surfaces) | ⬜ | Tests for unauthenticated access, session expiry, rate limits |
| AWS Organization, IAM Identity Center, time-limited role requests | ⬜ | Request, approval, expiry and audit log checked end to end |
| Monitoring on the event stream, alerts | ⬜ | Planted incidents must raise alerts within a set time |
