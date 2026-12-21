# Handoff

State on 2026-12-21, after pull requests #1 to #4 were merged. Keep this file
current or delete it once the roadmap says everything it says.

## Pull requests

| PR | Content | State |
| --- | --- | --- |
| #1 | Stage 1: simulator, event format, KPIs, CLI, CI | merged, CI green |
| #2 | Stage 2: four services over NATS JetStream, Helm chart, k3d end-to-end job | merged, CI green |
| #3 | Stage 2: Terraform event platform against MiniStack, eventbridge-bridge, signed releases to GHCR | merged, CI green |
| #4 | Stage 3: server install script, Argo CD application, `Server install` job | merged, CI green |
| next | Branch `feat/stage3-release-flow`. Stage 3: pinned image digests, digest bump in the release workflow, rollback test | in review |

`scripts/repo-settings.sh` has been applied: `main` needs a pull request,
linear history and all eight checks.

## Release flow

- `values-orion.yaml` pins the signed images of release run 50881778109
  (`sha-a10701f71424`).
- From now on the release workflow proposes new digests as a pull request
  (`chore/bump-digests-<version>`), or as the artifact `values-orion` while the
  secret `RELEASE_PR_TOKEN` is not set. Details and rollback:
  `deploy/orion/README.md`.
- Merging a change to `values-orion.yaml` alone does not build new images, so
  a bump never triggers the next bump.

## Demo server

- Installed with `deploy/orion/install.sh`: k3d cluster `hotline` (8 GiB,
  4 CPUs, only on `127.0.0.1:6445` and `127.0.0.1:8088`) and Argo CD v3.6.7
  with the `hotline-platform` application. Other services on the host were
  verified unchanged afterwards.
- Until the pinned digests are on `main`, the pods cannot start: the chart
  falls back to the tag `:dev`, which was never published.
- Undo: `deploy/orion/uninstall.sh` removes the cluster and nothing else.

## Open for the owner

1. After this pull request is merged: check on the server that Argo CD shows
   `Synced` and `Healthy`.
2. **Needs an explicit yes:** the DNS record `hotline.dennisdiepolder.com`
   and the reverse-proxy site block (Caddy, see `deploy/orion/README.md`).
   Back up the proxy config, validate, reload only.
3. After that: an external port scan must show only 80/443.
4. Optional: create `RELEASE_PR_TOKEN` (fine-grained, this repository only,
   contents and pull requests read and write).
5. Decide: which AWS account (new or the website's), project and company
   names, licence.

## Next steps (from `docs/roadmap.md`)

1. Stage 3: the owner items above; decide whether the server also needs an
   automatic rollback (for example Argo Rollouts). Today a broken release is
   contained there and reverted through Git.
2. Stage 4: Sealed Secrets (controller + `kubeseal` in CI from GitHub
   Secrets), NATS accounts with credentials, Reloader, a rotation drill that
   swaps a secret under traffic with zero failed requests, AWS via OIDC.
3. Stage 5: browser report (Parquet + DuckDB-WASM) and live wallboard in the
   look of dennisdiepolder.com, Playwright, axe, Lighthouse budgets.
4. Stage 6: login for the dashboards, IAM Identity Center with time-limited
   role requests, monitoring and alerts on the event stream.

## Known limits

- Local k3d needs access to `ghcr.io` blobs; if blocked, rely on the CI job.
- `registry.terraform.io` must be reachable for `terraform init`, or use a
  local provider mirror.
