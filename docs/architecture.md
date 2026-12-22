# Architecture

## Goal

Show a production-grade event platform for a contact center without paying
for one. Everything runs locally or on a single existing server; nothing in
the default setup costs money.

## The boundary

The most important line in this system is the event boundary. On the left
is what a customer already owns: a contact-center product, here Genesys
Cloud, replaced by a simulator. On the right is what a consultant builds:
an AWS event platform that turns raw events into figures and alerts.

```mermaid
flowchart LR
  subgraph product["Contact-center product (simulated)"]
    direction TB
    scenario[Scenario YAML] --> engine[Discrete-event engine]
    engine --> domain[Domain events]
    domain --> edge[Event edge: Genesys mapping + schema check]
  end
  edge -->|EventBridge envelopes| platform
  subgraph platform["Event platform (built here)"]
    direction TB
    eb[(EventBridge)] --> r1[Rule: analytics] --> sqs[SQS + DLQ] --> ingest[Ingest] --> lake[(S3: raw / clean / curated)]
    eb --> r2[Rule: live] --> kinesis[Kinesis] --> live[Live service]
  end
```

Because the platform only sees Genesys-format events, replacing the
simulator with a real Genesys org changes the source and nothing else.

## Simulation core (today)

| Component | Responsibility |
| --- | --- |
| `scenario` | Parses and validates the scenario; `extends` lets scenarios share a base |
| `sim.Engine` | Priority queue of callbacks in simulated time; ties keep schedule order |
| `sim.Simulator` | Arrivals, IVR, queues, overflow, abandonment, agents, wrap-up, repeat contacts |
| `domain` | Vendor-neutral events; the simulator knows nothing about Genesys |
| `genesys` | Maps domain events to EventBridge envelopes; validates them against the schema |
| `kpi` | Aggregates 15-minute intervals from Genesys events, like a downstream consumer |

### Model

- **Arrivals:** a non-homogeneous Poisson process per opening hour, shaped by
  a weekday factor, an hourly profile and a small daily noise term. Incidents
  add extra arrivals for one intent during a window.
- **IVR:** voice contacts spend a log-normal time in the menu. Some are solved
  there (self-service); some are routed into the wrong queue (misroute).
- **Queues:** each queue requires one skill. Contacts are served by priority,
  then the agent's strongest skill, then waiting time. Queues can overflow to
  another queue after a time.
- **Patience:** callers hang up after a log-normal patience; e-mails wait.
  Half of the callers who give up try again later.
- **Agents:** teams with skills, seniority, shifts with per-day overrides,
  staggered breaks and a meal break. Seniors are faster and resolve more.
- **Handling:** alerting, talk, optional hold, after-call work, all
  log-normal. Misrouted contacts are transferred after a short talk.
- **Outcome:** resolution depends on the intent, the agent and the history;
  unresolved contacts may come back within days. A share of customers rate
  the contact from 1 to 5.

Every random draw comes from one seeded generator, so a scenario and seed
always produce the identical event stream. Tests rely on that.

## Services (stage 2)

The model runs as one service, the stand-in for Genesys Cloud. The platform
behind it is split along the event flow
([ADR 0005](adr/0005-service-boundaries.md)).

```mermaid
flowchart LR
  sim[simulator] -->|genesys.*| g[(GENESYS stream)]
  g --> gw[event-gateway]
  gw -->|platform.events.*| p[(PLATFORM stream)]
  gw -->|contract violations| dl[(platform.deadletter.genesys)]
  p --> kpi[kpi-service]
  kpi -->|gRPC KPIService| wb[wallboard-api]
  wb -->|JSON + server-sent events| browser[Browser]
  kpi -->|/metrics| prom[Prometheus]
```

| Service | Reads | Writes | Restart behaviour |
| --- | --- | --- | --- |
| simulator | scenario file | GENESYS | Replays silently up to the newest event in the stream, then publishes; message ids make retries safe |
| event-gateway | GENESYS (durable consumer) | PLATFORM | Continues from its acknowledged position |
| kpi-service | PLATFORM (ordered replay) | gRPC, metrics | Rebuilds all figures from the stream, ready once caught up |
| wallboard-api | kpi-service watch | HTTP | Reconnects with backoff, serves the last snapshot meanwhile |

Every service exposes `/healthz`, `/readyz` and `/metrics` on port 8081,
logs JSON, reads its configuration from the environment and reports all
configuration errors at once. The gRPC contract is in
[`proto/hotline/kpi/v1/kpi.proto`](../proto/hotline/kpi/v1/kpi.proto),
linted with buf; generated code is checked in CI.

### Running it

| Where | How | Tested by |
| --- | --- | --- |
| One process | `go test ./internal/app` with an in-process NATS server | Integration test |
| Docker Compose | `make images up` | `scripts/smoke-compose.sh` in CI |
| Kubernetes | Helm chart in `deploy/helm/hotline-platform` | `scripts/e2e-k3d.sh` in CI, in a fresh k3d cluster |

The chart runs every pod as non-root with a read-only root file system, no
capabilities and the default seccomp profile. Network policies deny all
ingress by default and open only the paths in the diagram; the end-to-end
test checks that a pod without the client label cannot reach NATS.

## The AWS side

`eventbridge-bridge` reads the validated stream and calls `PutEvents` in
batches of ten. Rules on the bus route by detail-type: conversation events
to one SQS queue, agent events to another, each with a dead-letter queue.
The data lake bucket is private, encrypted, versioned and TLS-only.
Terraform for all of it lives in `infra/terraform`: a module and one
environment per target. `envs/local` points every endpoint at MiniStack, an
MIT-licensed AWS emulator, so nothing costs money.

The bridge publishes under its own source (`hotline.simulator`), because
sources starting with `aws.` are reserved for AWS and its partners. It keeps
detail-type and detail unchanged, so the same rules serve a real Genesys
partner bus: pass its name as `event_bus_name`.

## Telco CRM, MCP server and operations workspace (stages 7–9)

Design: [ADR 0008](adr/0008-telco-crm-mcp.md). `crm-service` simulates a Swiss
telecom operator (*HelvetiaTel AG*) with 20 synthetic customers, Kombi bundles,
CPE devices with faults and remote actions, invoices, five RBAC agent profiles
with four-eyes enforcement, a hash-chained JSONL audit journal, and a
copy-on-write Call Lab.

To keep browser authentication (`internal/app/wallboard/auth.go`) isolated from
machine-to-machine AI traffic, `crm-service` exposes two distinct HTTP ports:

- `:8080` (internal REST + SSE): reachable only from `wallboard-api` via
  NetworkPolicy and proxied under `/api/v1/crm/*`.
- `:8090` (Streamable HTTP JSON-RPC 2.0 `/mcp`): 14 flat-schema tools
  (12 for L1 voice AI, 14 for L2 voice AI) authenticated via SHA-256 hashed
  Bearer tokens reloaded every 30 s, with origin checks and per-token rate
  limits. Matching ElevenLabs agent and MCP blueprints live in
  `deploy/elevenlabs/`.
- `:8081` (ops): `/healthz`, `/readyz` and `/metrics` for Prometheus.

The front end (`web/`) splits into route chunks keeping the shell under 18 kB gz
and `/flow` under 8 kB gz: live wallboard with Erlang C AI-deflection, 60 fps
Canvas 2D particle traffic flow (`/flow`), Customer 360 (`/crm`), 2nd-Level
queue with live audit verification (`/queues`), agent RBAC console (`/agents`),
zero-cost Call Lab (`/call-lab`), and the DuckDB-WASM report (`/report`).

## In-cluster Prometheus monitoring (stage 8)

`deploy/orion/monitoring/` packages a single-pod, ClusterIP-only Prometheus
(`v3.17.0` pinned by digest, 384 MiB cap, 7 d / 400 MB retention) in namespace
`monitoring` with a namespaced `Role` limited to `hotline` and an ingress-only
NetworkPolicy allowing port `9090` solely from `hotline/wallboard-api`.
`wallboard-api` exposes a reduced, cached summary at `/api/v1/monitoring/status`
(2 s timeout, 10 s TTL, fixed upstream paths). Alert rules covering both the
event pipeline and CRM/L2/MCP metrics are tested against 18 planted incidents
with `promtool` on every build.

## Next

The ingest service writes the queues into the data lake. Server-side opt-ins
(digest bump with `crmService.enabled`, `deploy/orion/monitoring.sh`, Caddy
reverse-proxy block, Sealed Secrets bootstrap, dashboard login, and ElevenLabs
registration) wait for explicit owner approval. See [roadmap.md](roadmap.md)
and [HANDOFF.md](HANDOFF.md).
