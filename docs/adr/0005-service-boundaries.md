# 0005 Split along the event flow, not inside the simulation

- Status: accepted
- Date: 2026-12-21
- Supersedes the service list in the first draft of the architecture

## Context

The first draft split the contact-center model itself into services:
caller generator, IVR, router, agents, quality. The model is a
discrete-event simulation with one clock and one random source
([ADR 0002](0002-discrete-event-simulation.md)). Spread over the network it
would need a distributed clock, would lose its determinism, and every
contact would cross five network hops per simulated second.

In the real world the contact center is a vendor platform (Genesys Cloud)
that the company does not build. What the company builds is the platform
behind it.

## Decision

The contact-center model stays one service, `simulator`, the stand-in for
Genesys Cloud. Services are cut along the event flow behind it, where real
teams would cut them:

| Service | Owns |
| --- | --- |
| simulator | Producing events, in step with the clock |
| event-gateway | The contract at the boundary; dead letters |
| kpi-service | Live figures, gRPC API, metrics |
| wallboard-api | The public read path for browsers |

Later stages add ingest (data lake), analytics and alerting behind the same
streams.

## Consequences

- The simulation stays deterministic and testable in one process.
- Each service can be replaced, scaled or redeployed on its own; the
  streams decouple them in time.
- Restart behaviour becomes a design topic per service: the simulator
  resumes without duplicates, the gateway keeps a durable position, the
  KPI service rebuilds from the stream. Each is covered by a test.
