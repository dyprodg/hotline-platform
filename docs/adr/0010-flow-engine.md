# 0010 Flow Studio engine and CSP-safe designer

- Status: accepted (contracts in Wave E0)
- Date: 2026-12-22

## Context

Supervisors and engineers need to design, validate, version, debug, and run
inbound and in-queue call flows without deploying code. The platform runs under
a strict Content Security Policy (`default-src 'none'; script-src 'self'
'wasm-unsafe-eval'; style-src 'self'; connect-src 'self'`), which forbids inline
`style` attributes and dynamic code evaluation.

## Decision

1. **Declarative flow document.** Flows are JSON documents with a single `start`
   node, typed `variables`, and graph `nodes` covering prompt playback, input
   collection, AI triage, data actions, branching decisions, variable/skill/
   priority updates, schedule and emergency checks, data table lookups, reusable
   modules, ACD transfer, in-queue loops, callback offers, webhook emits,
   voicemail, and disconnect.
2. **Hand-written expression parser.** Conditions and `{{path}}` interpolations
   are parsed and evaluated in pure Go stdlib with bounded depth and no `eval`.
3. **Immutable published versions.** Publishing validates reachability, terminal
   nodes, cycle guards, referenced entities, and variable definitions, then
   produces an immutable version tagged with a SHA-256 hash. Rollback reactivates
   a prior published version.
4. **Step-wise deterministic interpreter.** The `FlowRunner` interface returns
   `StepResult` records (`node`, `effects`, `vars_diff`, `next`) with a hard
   step cap of 200 per execution. In-queue loops are paced by the ACD clock, not
   by busy loops in the interpreter.
5. **CSP-safe Flow Studio UI.** The visual designer (`/flows`) positions nodes
   with SVG attributes (`transform`, `d`, `x`, `y`) and represents state with CSS
   classes only—never inline `style` attributes. A keyboard-accessible node list
   runs alongside the SVG canvas.

## Consequences

- Flow Studio satisfies the strict CSP with zero `securitypolicyviolation`
  events.
- Flow validation and execution are fully deterministic and testable without
  network calls or external runtimes.
- `internal/flowengine` depends only on `internal/ops/api` interfaces such as
  `ActionInvoker`, so it can be developed and tested independently of
  `internal/integrations`.
