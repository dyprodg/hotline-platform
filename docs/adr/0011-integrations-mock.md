# 0011 Mock-only integrations hub

- Status: accepted (contracts in Wave E0)
- Date: 2026-12-22

## Context

Flow Studio and agent scripts rely on Data Actions to look up customer records,
open tickets, or trigger downstream webhooks. Allowing arbitrary outbound HTTP
requests from a browser-facing demo platform introduces SSRF risk, secret
management overhead, egress firewall changes, and external dependency flakiness
during tests and live demonstrations.

## Decision

1. **Mock-only execution.** The `/integrations` hub operates strictly in
   mock-only mode with **no external network egress**. An in-process
   `http.RoundTripper` answers requests to `mock.hotline.internal` without
   opening any socket.
2. **Configurable fault injection.** Mock responders support synthetic fixtures
   for common CRM/ticketing blueprints and configurable failure modes (latency,
   HTTP 429, HTTP 500, timeout, malformed JSON) so retry logic, circuit
   breakers, and flow failure paths remain observable end-to-end.
3. **Zero secret exposure.** Auth profiles accept write-only placeholder secrets
   and expose only fingerprints through APIs and logs. Authorization headers
   and sensitive field keys are redacted from all execution traces.
4. **Decoupled invocation contract.** Callers depend solely on the
   `ActionInvoker` interface in `internal/ops/api`. No external egress path is
   enabled in code, Helm defaults, or tests.

## Consequences

- Zero SSRF or outbound data-exfiltration exposure on the public demo host.
- Deterministic, zero-cost, offline-capable tests for Flow Studio and Data
  Actions.
- Any future real outbound egress would require a new ADR, explicit admin
  allowlisting, `Dialer.Control` IP validation, Helm NetworkPolicy rules, and
  owner approval.
