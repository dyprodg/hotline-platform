# hotline-platform

A contact-center simulator, an event platform and live monitoring, built
the way a production system would be: small services, contracts, tests,
pipelines and documentation.

The simulator plays a full customer-service hotline for a fictional energy
utility, *Musterwerk Energie AG*: customers call, chat and write, an IVR
sorts them, an ACD routes them to agents with skills, shifts and breaks,
agents talk, put on hold, transfer and wrap up, and customers come back when
their problem was not solved. Every step is emitted as an event in the format
that **Genesys Cloud** delivers to **Amazon EventBridge**.

> All data is synthetic. Genesys offers no free sandbox, so this project
> reproduces the event boundary from public documentation instead of
> connecting to a real org. See [ADR 0001](docs/adr/0001-simulate-genesys-at-the-event-boundary.md).

## What it shows

```mermaid
flowchart LR
  subgraph sim["1 · The hotline (Go, Kubernetes)"]
    callers[Callers] --> ivr[IVR] --> acd[ACD routing] --> agents[Agents]
    agents --> quality[Quality]
  end
  sim -->|Genesys events| eb[(EventBridge)]
  eb -->|rule 1| sqs[SQS] --> lake[(S3 data lake)] --> bi[DuckDB-WASM report]
  eb -->|rule 2| live[KPI + Wallboard API] --> ui["/ · /flow · /crm · /queues · /agents · /call-lab"]
  ui <-->|REST + SSE proxy| crm["crm-service (HelvetiaTel CRM)"]
  voice[ElevenLabs Voice AI L1/L2] <-->|"Streamable HTTP /mcp :8090"| crm
  prom[Prometheus] -.->|scrapes :8081| live
  prom -.->|scrapes :8081| crm
```

| Stage | Status |
| --- | --- |
| 1 · Simulation core, event contract, KPIs, CLI, CI | done (#1) |
| 2 · Services with NATS and gRPC, Helm chart, Terraform for EventBridge, SQS and S3 against MiniStack | done (#2, #3) |
| 3 · Argo CD on the server, signed releases, digest bumps, rollback | done (#4, #6); public DNS and proxy wait for the owner |
| 4 · NATS keys per service, Sealed Secrets, rotation without downtime | done (#7); server bootstrap waits for the owner, see [ADR 0004](docs/adr/0004-secrets.md) |
| 5 · Live wallboard and browser report (Parquet, DuckDB-WASM), Playwright, axe, Lighthouse | done (#8), see [ADR 0006](docs/adr/0006-front-end.md) |
| 6 · Dashboard login (Argon2id + HMAC), AWS guardrails and time-limited access, alerts tested with promtool | done (#11); server login and AWS account wait for the owner, see [monitoring](docs/monitoring.md) and [ADR 0007](docs/adr/0007-access.md) |
| 7 · Telco CRM (*HelvetiaTel AG*), RBAC + four-eyes, hash-chained journal, 14-tool MCP server, Call Lab, ElevenLabs blueprints | done (#12, #15), see [ADR 0008](docs/adr/0008-telco-crm-mcp.md) and [deploy/elevenlabs](deploy/elevenlabs/README.md) |
| 8 · Lean in-cluster Prometheus (384 MiB cap), CRM/L2/MCP alerts (18 planted incidents), `/api/v1/monitoring/status` | done (#13); server install (`deploy/orion/monitoring.sh`) waits for the owner |
| 9 · Live particle traffic flow (`/flow`), Erlang C AI-deflection slider, Customer 360, 2nd-Level queue, Agents, Call Lab, recorded CI demo | done (#14) |

The full checklist with the test for each item is in [docs/roadmap.md](docs/roadmap.md).

## Quick start

Requires Go 1.27 (the toolchain is pinned in `go.mod`, so any recent `go`
downloads the right one).

```sh
make build
./bin/hotline-sim run -scenario scenarios/normal-week.yaml -out week.ndjson
./bin/hotline-sim check -in week.ndjson
```

`run` prints a KPI report at the end:

```
      queue  offered  answered     SL  abandon  ASA     AHT  transfers  overflow
  q-billing     3614      3455  93.2%     1.5%   3s   5m57s        120       106
   q-expert      663       486  81.5%    13.7%   7s  11m18s          0       100
  q-general     1050      1015  87.0%     3.3%  51s   4m50s          5         0
   q-moving     1916      1842  92.6%     1.1%   4s   5m36s          0        53
   q-outage      720       716  91.8%     0.6%   4s   3m25s          0         0
    q-sales     2167      2022  82.9%     6.7%  14s    8m8s          0         0
      total    10130      9536  89.4%     3.4%  11s   6m19s        125       259
```

A week is about 124,000 events and runs in under two seconds. `-speed 60`
plays it in real time at 60x, for live demos.

### The whole platform

Requires Docker. Builds one image per service and starts NATS, the
simulator, the event gateway, the KPI service, the HelvetiaTel CRM/MCP
service and the wallboard API:

```sh
make images up
open http://localhost:8080/               # wallboard, /flow, /crm, /queues, /agents, /call-lab, /report
curl -s localhost:8080/api/v1/snapshot | jq '{asOf, events, agents}'
curl -sN localhost:8080/api/v1/stream     # live updates as server-sent events
curl -s localhost:8080/api/v1/crm/customers/C-1007 | jq '{customer: .customer.name, bundle: .bundle.name}'
make down
```

By default the simulator plays the current week in step with the clock.
`FOLLOW_CLOCK=false SPEED=600 make up` plays a week in about 17 minutes.

Without configuration the pages and the API are open, as in Compose. With
`AUTH_USERS_FILE` and `AUTH_SESSION_KEY_FILE` the wallboard API asks for a
login (users file lines from `go run ./scripts/dashboard-user NAME`); the
server setup is in [deploy/orion/README.md](deploy/orion/README.md#dashboard-login).

### Alerts

`make alerts` builds promtool from the pinned Prometheus module and checks
the rules in `deploy/monitoring/alerts.yaml` against simulated weeks with
planted incidents: each must fire in time, the normal week must stay silent.
See [docs/monitoring.md](docs/monitoring.md).

### With the AWS side, locally

Requires Terraform and the AWS CLI. Everything runs against MiniStack, a
local AWS emulator; no AWS account is needed:

```sh
make images
scripts/e2e-aws.sh     # applies infra/terraform/envs/local, plays a scenario, checks every event in SQS
```

### Report in the browser

`run` can also write the figures as a Parquet table and as JSON:

```sh
./bin/hotline-sim run -scenario scenarios/outage.yaml -out /dev/null \
  -parquet outage.parquet -kpis outage.json
```

The report page (`/report`) opens such a file with DuckDB-WASM and computes
every figure in the browser; the file never leaves the machine. The front
end lives in `web/` (Node 22.19 or newer, and Go for the sample data):

```sh
cd web
npm ci
npm run build      # sample report, DuckDB extension (checksum verified), types, bundle
npm test           # Vitest
npm run e2e        # Playwright with axe, against the real wallboard handler
npm run lighthouse # Lighthouse budgets
```

## Scenarios

| File | Story |
| --- | --- |
| [`normal-week.yaml`](scenarios/normal-week.yaml) | An ordinary week, Monday to Saturday, with planted patterns |
| [`outage.yaml`](scenarios/outage.yaml) | A grid outage on Monday 10:15; outage calls rise twelvefold for two hours |
| [`billing-run.yaml`](scenarios/billing-run.yaml) | Two weeks; the annual bills go out and billing questions double |
| [`understaffed.yaml`](scenarios/understaffed.yaml) | The ordinary week with three agents absent |

The ordinary week hides patterns a good dashboard must reveal: a shift that
starts 30 minutes late on Mondays, an intent with poor first-contact
resolution, two agents with slow after-call work, and an IVR branch that
misroutes callers into the wrong queue. Tests make sure these patterns stay
visible. See [docs/scenarios.md](docs/scenarios.md).

## Repository layout

| Path | Contents |
| --- | --- |
| `cmd/hotline-sim` | Command-line entry point |
| `web/` | Front end: wallboard, `/flow` particle river, Customer 360, 2nd-Level console, RBAC, Call Lab, DuckDB-WASM report |
| `internal/export` | Parquet export of the interval figures |
| `cmd/simulator`, `cmd/event-gateway`, `cmd/kpi-service`, `cmd/wallboard-api`, `cmd/crm-service` | Service entry points |
| `internal/app` | The services (`crm`, `kpiservice`, `wallboard`, `gateway`, `simulator`), plus integration tests |
| `internal/telco` | *HelvetiaTel AG* CRM domain, Kombi pricing, CPE faults/actions, RBAC + policy trace, hash-chained JSONL journal, frozen API contract (`internal/telco/api`) |
| `deploy/elevenlabs/` | ElevenLabs Voice AI L1/L2 and Streamable HTTP MCP server blueprints (validated without API calls) |
| `deploy/orion/` | Server k3d installer, Argo CD apps, Sealed Secrets addon, lean in-cluster Prometheus (`deploy/orion/monitoring/`) |
| `internal/bus` | NATS JetStream streams and subjects |
| `internal/platform` | Logging, configuration, health, readiness, metrics |
| `proto/`, `gen/` | gRPC contract and generated code |
| `deploy/helm/` | Helm chart |
| `deploy/monitoring/` | Alert rules and a matching Prometheus scrape configuration |
| `internal/monitoring` | Alert tests: simulated weeks, planted incidents, promtool |
| `internal/access` | Time-limited access requests: approval, expiry, hash-chained audit log (simulated) |
| `infra/terraform/` | AWS side: event platform, OIDC role for CI, organization guardrails and Identity Center (validated only) |
| `scripts/` | Smoke and end-to-end tests, repository settings |
| `internal/scenario` | Scenario format, loading with `extends`, validation |
| `internal/sim` | Discrete-event engine and the contact-center model |
| `internal/domain` | Vendor-neutral event model |
| `internal/genesys` | Mapping to the Genesys EventBridge format, JSON Schema contract |
| `internal/kpi` | Service level, abandon rate, AHT, occupancy, Erlang C |
| `scenarios/` | Scenario files |
| `docs/` | Architecture, event contract, decisions |

## Quality gates

Every pull request runs lint (golangci-lint), unit tests with the race
detector, contract tests that validate every emitted event against the JSON
Schema, plausibility tests that keep the simulated KPIs realistic, all
scenarios end to end, `govulncheck`, a secret scan, CodeQL and a container
build with smoke test. The `Web` job builds the front end and runs Vitest,
Playwright with axe (with and without the login) and Lighthouse budgets. The
`Test` job also evaluates every alert rule with promtool against planted
incidents. Actions are pinned to commit SHAs and updated by Dependabot.
Details in [CONTRIBUTING.md](CONTRIBUTING.md).

## Documentation

- [Roadmap and status](docs/roadmap.md): what is done, what is open, how each part is tested
- [Architecture](docs/architecture.md)
- [Event contract](docs/events.md)
- [Scenarios and planted patterns](docs/scenarios.md)
- [Monitoring, alerts and runbooks](docs/monitoring.md)
- [Decisions (ADRs)](docs/adr/)
- [Security policy](SECURITY.md)
