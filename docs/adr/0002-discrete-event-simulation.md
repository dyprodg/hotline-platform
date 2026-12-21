# 0002 Discrete-event simulation with one seeded generator

- Status: accepted
- Date: 2026-12-21

## Context

The simulator must be realistic, fast enough for CI, playable in real time
for demos, and reproducible so tests can assert on its output.

## Decision

Use a discrete-event engine: a priority queue of callbacks ordered by
simulated time, ties by insertion order. All randomness comes from one
seeded PCG generator. Real-time playback is a pacer hook that sleeps before
each step; the model itself never reads the wall clock.

## Consequences

- A week of a 46-agent hotline (about 124,000 events) runs in under two
  seconds, so CI can run every scenario on every pull request.
- Same scenario and seed give a byte-identical event stream; a test enforces
  it.
- The model is single-threaded by design. Splitting it into services (next
  stage) needs a shared simulated clock; see the architecture document.
