# Roadmap and status

What is built, what is open, and how each item is (or will be) tested.
"Done" means merged into `main` with the named test passing in CI. Nothing
else counts as done.

Legend: ✅ done · 🔨 in progress · ⬜ open

## Stage 1: Simulation core (pull request #1)

| Item | Status | How it is tested |
| --- | --- | --- |
| Discrete-event simulator (agents, shifts, breaks, queues, overflow, abandonment, transfers, repeats) | 🔨 PR open | Unit tests for engine and random source; lifecycle invariants per conversation; an agent never handles two contacts; same seed gives identical output |
| Genesys EventBridge event format | 🔨 PR open | Every event of a full scenario validated against the JSON Schema; drift test rejects unknown fields, missing fields, bad enums |
| KPIs (service level, abandon rate, ASA, AHT, occupancy, FCR, CSAT, Erlang C) | 🔨 PR open | Known Erlang C values; KPI bands for a normal week; planted patterns must stay visible (Monday morning dip, billing FCR, outage) |
| CLI (`run`, `check`, `validate`, `schema`) | 🔨 PR open | Run and check round trip; check fails on broken events |
| Container image (distroless, non-root) | 🔨 PR open | CI builds the image and runs it as a smoke test. Not tested on a server yet |
| CI pipeline (lint, race tests, scenarios, govulncheck, gitleaks, CodeQL) | 🔨 PR open | Runs on every push and pull request |
| Repository protection (protected `main`, secret scanning, Dependabot, read-only Actions token) | ⬜ script ready | `scripts/repo-settings.sh`, must run once with an admin login |

## Stage 2: Services on Kubernetes (pull request #2)

| Item | Status | How it is tested |
| --- | --- | --- |
| Services: simulator, event gateway, KPI service (gRPC), wallboard API, over NATS JetStream ([ADR 0005](adr/0005-service-boundaries.md)) | 🔨 PR open | Integration test of the whole chain against a real NATS server: every event arrives, restart without duplicates, broken event dead-lettered, figures equal a direct computation, JSON and SSE served |
| Live figures (waiting contacts, agent states, today, current interval) | 🔨 PR open | A simulated day checked hour by hour; live figures equal the batch aggregator |
| One container image per service, Docker Compose | 🔨 PR open | CI starts the real images, plays a scenario and requires every event at the public API |
| Helm chart: restricted pods, default-deny network policies, disruption budgets | 🔨 PR open | helm lint, kubeconform; CI installs it in a fresh k3d cluster, follows every event to the API, probes the network policies, restarts the KPI service |
| gRPC contract | 🔨 PR open | buf lint; CI fails if generated code is out of date |
| Images published to GHCR with SBOM and provenance, signed with cosign (keyless) | 🔨 PR open, runs after merge | The workflow verifies every signature against its own identity; deploys pin digests |
| Terraform for the AWS side (event bus, rules, SQS with dead-letter queues, data lake bucket) | 🔨 PR open | `terraform fmt` and `validate`; CI applies it to MiniStack, requires an empty second plan, and requires every conversation and agent event in the right queue with the body intact |
| eventbridge-bridge service: validated events to EventBridge in batches of ten | 🔨 PR open | Unit test against a failing fake (whole-call and per-entry failures are retried, junk is dropped); covered end to end by the AWS job |
| Provider lock file for Linux and macOS | 🔨 PR open | Hashes from the official HashiCorp checksums; `terraform init` in CI verifies them; Dependabot updates it |

## Stage 3: Deployment to the server

| Item | Status | How it will be tested |
| --- | --- | --- |
| k3d on the server with hard limits (8 GiB, 4 cores), removable with one command | 🔨 PR #4 open, installed on the server | Install script tested in CI on a fresh VM image first; resource limits checked after install |
| Argo CD pulls from Git (GitHub has no access to the server) | 🔨 PR #4 open, installed, syncs after merge | Change in Git shows up in the cluster without manual steps |
| Public access only through the existing reverse proxy | ⬜ DNS and proxy block wait for go-ahead | External port scan shows only 80/443 open; existing services unaffected |
| Release flow: tag, images, Helm version bump, Argo CD sync, health check, automatic rollback | ⬜ | A deliberately broken release must roll back on its own |

## Stage 4: Secrets and rotation

| Item | Status | How it will be tested |
| --- | --- | --- |
| GitHub secrets as the only source, sealed for the cluster | ⬜ | gitleaks finds nothing; sealed files decrypt only in the cluster |
| Rotation: swap secret, redeploy, nothing breaks | ⬜ | Automated rotation drill: traffic runs while a secret is swapped; zero failed requests allowed |
| AWS access through OIDC, no stored keys | ⬜ | CI job assumes the role without any AWS secret |

## Stage 5: Front end and analytics

| Item | Status | How it will be tested |
| --- | --- | --- |
| Browser report (Parquet + DuckDB-WASM) in the website's look | ⬜ | Component tests; end-to-end tests with Playwright; figures match the Go KPI output |
| Live wallboard | ⬜ | Playwright; load test with a full simulated day |
| Accessibility and performance | ⬜ | axe checks and Lighthouse budgets in CI |

## Stage 6: Access and monitoring

| Item | Status | How it will be tested |
| --- | --- | --- |
| Login for the dashboards (no public admin surfaces) | ⬜ | Tests for unauthenticated access, session expiry, rate limits |
| AWS Organization, IAM Identity Center, time-limited role requests | ⬜ | Request, approval, expiry and audit log checked end to end |
| Monitoring on the event stream, alerts | ⬜ | Planted incidents must raise alerts within a set time |
