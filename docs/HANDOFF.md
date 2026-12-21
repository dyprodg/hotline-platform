# Handoff

State on 2026-12-21, 19:00 UTC. Keep this file current or delete it once the
roadmap says everything it says.

## Pull requests (stacked, merge in this order)

| PR | Branch | Base | Content | CI |
| --- | --- | --- | --- | --- |
| #1 | `feat/simulation-core` | `main` | Stage 1: simulator, event format, KPIs, CLI, CI | all green |
| #2 | `feat/services` | `feat/simulation-core` | Stage 2: four services over NATS JetStream, Helm chart, k3d end-to-end job | all green |
| #3 | `feat/aws-event-platform` | `feat/services` | Stage 2: Terraform event platform against MiniStack, eventbridge-bridge, signed releases to GHCR | all green |
| #4 | `feat/demo-server` | `feat/aws-event-platform` | Stage 3: server install script, Argo CD application, `Server install` job, this handoff | all green |

All four are ready for review. Merge #1 first with squash; GitHub retargets
the next one to `main`. If a retarget leaves duplicate commits, rebase the
next branch onto `main` and push with `--force-with-lease`.

## Right after #1 is merged

Run `scripts/repo-settings.sh` again with an admin login (`gh auth login` as
the owner). It adds the required checks `Kubernetes` and `AWS` to the
`protect-main` ruleset. Running it earlier would block #1, which has no such
jobs.

## Demo server

- Installed with `deploy/orion/install.sh` from a checkout of
  `feat/demo-server`: k3d cluster `hotline` (8 GiB, 4 CPUs, only on
  `127.0.0.1:6445` and `127.0.0.1:8088`) and Argo CD v3.6.7 with the
  `hotline-platform` application. Other services on the host were verified
  unchanged afterwards.
- Argo CD shows `Unknown` until `deploy/helm/hotline-platform` exists on
  `main`, i.e. until #2 is merged. Images exist only after the release
  workflow ran on `main` (#3). GHCR packages may start out private: make them
  public in the package settings, or the pods cannot pull.
- **Not done yet, needs the owner's explicit yes:** the DNS record
  `hotline.dennisdiepolder.com` and the reverse-proxy site block (see
  `deploy/orion/README.md`). Back up the proxy config, validate, reload only.
- Undo: `deploy/orion/uninstall.sh` removes the cluster and nothing else.

## Next steps (from `docs/roadmap.md`)

1. Stage 3: verify Argo CD syncs after the merges; digest bump workflow
   (release writes image digests into the chart); automatic rollback of a
   broken release (Argo Rollouts or a health-gated sync); external port scan
   shows only 80/443.
2. Stage 4: Sealed Secrets (controller + `kubeseal` in CI from GitHub
   Secrets), NATS accounts with credentials, Reloader, a rotation drill that
   swaps a secret under traffic with zero failed requests, AWS via OIDC.
3. Stage 5: browser report (Parquet + DuckDB-WASM) and live wallboard in the
   look of dennisdiepolder.com, Playwright, axe, Lighthouse budgets.
4. Stage 6: login for the dashboards, IAM Identity Center with time-limited
   role requests, monitoring and alerts on the event stream.

Open questions for the owner: which AWS account (new or the website's),
project and company names, licence.

## Known limits

- Local k3d needs access to `ghcr.io` blobs; if blocked, rely on the CI job.
- `registry.terraform.io` must be reachable for `terraform init`, or use a
  local provider mirror.
