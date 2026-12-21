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

## Target architecture

The next stages split the core into services. The same Go packages power
three build targets: a single binary for fast tests (today), microservices
for the cluster, and a WebAssembly build that runs the simulation in the
visitor's browser on the project website.

| Service | Role |
| --- | --- |
| scenario-control | Loads scenarios, starts and stops runs, sets the speed |
| caller-generator | Arrivals and customers |
| ivr | Voice menu |
| router | Queues, priorities, overflow |
| agents | Shifts, breaks, handling |
| quality | Resolution, surveys, repeat contacts |
| event-edge | Genesys mapping, schema check, publishing to EventBridge |
| ingest | SQS consumer, deduplication, raw storage |
| analytics | Builds contacts and interval tables (Parquet) |
| live | Reads Kinesis, keeps current state, feeds wallboard and alerts |

Internal traffic uses gRPC for requests and NATS JetStream for events. The
cluster runs in k3d, locally and on the demo server, deployed by Argo CD
from this repository. Terraform builds the AWS resources against an
emulator locally and against real AWS where it is free.
