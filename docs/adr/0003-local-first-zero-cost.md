# 0003 Local first, zero running cost

- Status: accepted
- Date: 2026-12-21

## Context

The budget is zero. The project owner works on a Mac (no Power BI Desktop)
and has one existing Hetzner server with spare capacity.

## Decision

- Kubernetes runs as k3d (k3s in Docker): on the Mac, in CI, and on the
  existing server with hard CPU and memory limits.
- AWS services (EventBridge, SQS, Kinesis, S3, Athena) run in a local
  emulator. Terraform targets the emulator or real AWS by endpoint only.
- Real AWS is used only where it is free: Organizations, IAM Identity
  Center, IAM roles, OIDC federation for CI.
- The analytics report runs in the browser (Parquet + DuckDB-WASM) instead of
  Power BI or QuickSight; tables are modelled as a star schema so Power BI
  can be attached later without rework.

## Consequences

- No monthly bill. Services with hourly prices (Kinesis, EKS) never run in
  real AWS by default.
- Emulator fidelity varies by service; the choice of emulator is validated
  by running the Terraform against it in CI.
