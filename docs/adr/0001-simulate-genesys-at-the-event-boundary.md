# 0001 Simulate Genesys Cloud at the event boundary

- Status: accepted
- Date: 2026-12-21

## Context

The platform should consume contact-center events from Genesys Cloud via
Amazon EventBridge. Genesys offers no free developer org or emulator; access
to a demo org requires a partner agreement. The project must cost nothing.

## Decision

Build our own simulator and make it emit events in the Genesys EventBridge
format: same envelope, same topic names, field names modelled on the public
documentation. Keep the simulator's internal model vendor-neutral
(`internal/domain`) and translate only at the edge (`internal/genesys`).
Pin the format in a JSON Schema and validate every emitted event in tests.

## Consequences

- The platform behind EventBridge is built exactly as it would be for a real
  org; swapping the source is a configuration change.
- Field-level fidelity is unverified. The contract is ours; docs say so.
- A second real source without licence cost is possible later (Amazon
  Connect, pay per use) behind the same boundary.
