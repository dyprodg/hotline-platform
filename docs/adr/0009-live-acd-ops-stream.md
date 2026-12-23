# 0009 Live ACD engine and ops SSE stream

- Status: accepted (contracts and opsbus foundation in Wave E0)
- Date: 2026-12-22

## Context

Hotline Platform has a discrete-event simulator (`internal/sim`) that emits
vendor-shaped events over NATS for KPI aggregation and the wallboard, and a
stateless WFM routing calculator (`internal/wfm`). Neither gives supervisors a
stateful live Automatic Call Distributor (ACD) where commands such as presence
changes, queue assignments, priority boosts, or bulk moves take immediate effect
and produce explainable routing decisions.

Version 4 adds live operations (`/monitor`), routing configuration (`/routing`),
Flow Studio (`/flows`), API integrations (`/integrations`), and Real-Time
Adherence (`/adherence`). To keep parallel worktrees conflict-free and avoid
adding a new deployable service, image, Helm chart, or NATS credential set, we
need shared contracts and an in-process event bus first.

## Decision

1. **Co-located inside `crm-service`.** All v4 backend packages run inside the
   existing `crm-service` process alongside `internal/wfm` and `internal/omni`.
   `internal/genesys` and its event schema remain untouched.
2. **Dependency boundaries.** `internal/ops/api` uses the Go standard library
   only and imports nothing from the repository. `internal/acd`,
   `internal/flowengine`, and `internal/integrations` do not import each other;
   they communicate exclusively through interfaces in `internal/ops/api`
   (`FlowRunner`, `ActionInvoker`, `ConfigSource`, `ArrivalSource`,
   `ScheduleSource`).
3. **In-process event bus (`internal/opsbus`).** Events are assigned a monotonic
   `uint64` sequence number and stored in a 2048-delta ring buffer. Publishers
   never block: slow subscribers are dropped by closing their channel.
4. **SSE stream contract (`/v1/ops/stream`).** Clients connect with an optional
   `topics` filter and may resume with `Last-Event-ID`. If the requested
   sequence is missing from the ring buffer (or unknown after a restart), the
   stream signals that a full `snapshot` is required before streaming `delta`
   batches.
5. **Neutral UI terminology and named reporting.** Public UI screens use
   neutral terms: **Flow Studio** and **Ring-Routing**. Adherence (`/adherence`)
   and League (`/league`) show **named agents by default**, with an optional
   pseudonymize toggle for privacy-sensitive demonstrations.

## Consequences

- No new container image, Kubernetes Deployment, NetworkPolicy, or NATS user is
  required for v4.
- Frontend waves can build and test against `internal/ops/api` fixtures and
  `ops-stream.ndjson` before the live ACD engine lands.
- The live ACD world and the legacy simulator wallboard remain separate and
  clearly labeled until a later ADR decides whether to unify their feeds.
