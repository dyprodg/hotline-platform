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

## Stage 2: Services on Kubernetes

| Item | Status | How it will be tested |
| --- | --- | --- |
| Split into services (generator, router, agent desktop, event gateway, KPI service) with gRPC and NATS | ⬜ | Unit tests per service; contract tests on gRPC and NATS messages |
| Helm charts and k3d cluster | ⬜ | `helm lint`, kubeconform; CI starts a k3d cluster and runs an end-to-end test through all services |
| Container images published to GHCR, signed, with SBOM | ⬜ | Signature verified before deploy |
| Terraform for local AWS emulator (EventBridge, SQS, S3) | ⬜ | `terraform validate`, tflint; CI applies against the emulator and checks events arrive in SQS |

## Stage 3: Deployment to the server

| Item | Status | How it will be tested |
| --- | --- | --- |
| k3d on the server with hard limits (8 GiB, 4 cores), removable with one command | ⬜ needs go-ahead before install | Install script tested in CI on a fresh VM image first; resource limits checked after install |
| Argo CD pulls from Git (GitHub has no access to the server) | ⬜ | Change in Git shows up in the cluster without manual steps |
| Public access only through the existing reverse proxy | ⬜ | External port scan shows only 80/443 open; existing services unaffected |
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
