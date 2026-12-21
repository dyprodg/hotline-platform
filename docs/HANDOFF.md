# Handoff

State on 2026-12-21, after pull requests #1 to #4, #6 and #7 were merged. Keep this file
current or delete it once the roadmap says everything it says.

## Pull requests

| PR | Content | State |
| --- | --- | --- |
| #1 | Stage 1: simulator, event format, KPIs, CLI, CI | merged, CI green |
| #2 | Stage 2: four services over NATS JetStream, Helm chart, k3d end-to-end job | merged, CI green |
| #3 | Stage 2: Terraform event platform against MiniStack, eventbridge-bridge, signed releases to GHCR | merged, CI green |
| #4 | Stage 3: server install script, Argo CD application, `Server install` job | merged, CI green |
| #6 | Stage 3: pinned image digests, digest bump in the release workflow, rollback test | merged, CI green |
| #7 | Stage 4: NATS keys, Sealed Secrets, rotation drill, OIDC module | merged, CI green |
| next | Branch `feat/stage5-frontend`. Stage 5: Parquet export, browser report with DuckDB-WASM, live wallboard, new `Web` check | committed locally, not pushed; see below |

`scripts/repo-settings.sh` has been applied: `main` needs a pull request,
linear history and all eight checks. The new `Web` job is not a required
check yet: add it to `scripts/repo-settings.sh` and run it once the job has
passed on GitHub (owner, needs admin rights).

## Front end (stage 5)

- `web/`: TypeScript, Vite, Preact. Two pages, `/` (live) and `/report`.
  Design and reasons: `docs/adr/0006-front-end.md`.
- wallboard-api serves the build from `/web` in its image (`WEB_DIR`); the
  Dockerfile stage `wallboard-api` adds it. Without the directory it serves
  the API only, as before. The ingress now routes `/` instead of `/api/`.
- `go run ./scripts/webtest` starts the real wallboard handler with a KPI
  service the browser tests control; `cd web && npm run dev` proxies to it.
- Checked locally on this branch: Go race tests, golangci-lint, govulncheck,
  helm lint, kubeconform, actionlint, gitleaks; `npm run build`, Vitest,
  Playwright with axe (21 tests), Lighthouse budgets. **Not run locally:**
  the Docker image build (Dockerfile stage `web`), `scripts/smoke-compose.sh`
  and `scripts/e2e-k3d.sh`; the `Container`, `Kubernetes` and `AWS` jobs
  cover them in CI.

## Release flow

- `values-orion.yaml` pins the signed images of release run 50881778109
  (`sha-a10701f71424`).
- From now on the release workflow proposes new digests as a pull request
  (`chore/bump-digests-<version>`), or as the artifact `values-orion` while the
  secret `RELEASE_PR_TOKEN` is not set. Details and rollback:
  `deploy/orion/README.md`.
- Merging a change to `values-orion.yaml` alone does not build new images, so
  a bump never triggers the next bump.

## Secrets (stage 4)

- Every service has its own NATS key pair. The chart lists public keys
  (current and previous), each pod mounts its own seed. Reasons:
  `docs/adr/0004-secrets.md`.
- `nats.auth.enabled` is **false** in `values-orion.yaml`, so merging changes
  nothing on the server. `values-ci.yaml` has it on.
- `Roll out secrets` fails with an explanation until
  `deploy/orion/sealed-secrets-cert.pem` exists.
- The Sealed Secrets controller is built from hash-pinned Go source by
  `deploy/orion/addons.sh`, on the server and in CI alike. Reloader is
  optional and not covered by CI.
- `infra/terraform/modules/github-oidc` is validated with a mocked provider
  and was never applied. Role: `repo:dyprodg/hotline-platform`, environment
  `production`, no IAM permissions.
- The eventbridge-bridge is not in the chart, so it has no NATS user yet. When
  it is deployed, add it to `files/nats-permissions.conf`, the key list in
  `templates/_helpers.tpl` and `scripts/seal-secrets.sh`.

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
5. **Needs an explicit yes, because it changes the server:** the secrets
   bootstrap in `deploy/orion/README.md`, section "Secrets". Order: new images
   live, `addons.sh`, back up the sealing key, GitHub environment `production`
   with three seeds, workflow, then `nats.auth.enabled: true`.
6. Decide: which AWS account (new or the website's), project and company
   names, licence.

## Next steps (from `docs/roadmap.md`)

1. Stage 3: the owner items above; decide whether the server also needs an
   automatic rollback (for example Argo Rollouts). Today a broken release is
   contained there and reverted through Git.
2. Stage 4 (merged): bootstrap the server, rotate once there. AWS: apply the
   OIDC module once an account is chosen, then let a CI job assume the role.
3. Stage 5: push `feat/stage5-frontend`, open the pull request, get all nine
   checks green, merge, then make `Web` a required check. The pages reach the
   server with the next digest bump; publicly only after the proxy block.
4. Stage 6: login for the dashboards, IAM Identity Center with time-limited
   role requests, monitoring and alerts on the event stream.

## Known limits

- Local k3d needs access to `ghcr.io` blobs; if blocked, rely on the CI job.
- `registry.terraform.io` must be reachable for `terraform init`, or use a
  local provider mirror.
