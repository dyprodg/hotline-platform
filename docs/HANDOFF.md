# Handoff

State on 2026-12-21, after pull requests #1 to #4 and #6 to #8 were merged.
Keep this file current or delete it once the roadmap says everything it says.

## Pull requests

| PR | Content | State |
| --- | --- | --- |
| #1 | Stage 1: simulator, event format, KPIs, CLI, CI | merged, CI green |
| #2 | Stage 2: four services over NATS JetStream, Helm chart, k3d end-to-end job | merged, CI green |
| #3 | Stage 2: Terraform event platform against MiniStack, eventbridge-bridge, signed releases to GHCR | merged, CI green |
| #4 | Stage 3: server install script, Argo CD application, `Server install` job | merged, CI green |
| #6 | Stage 3: pinned image digests, digest bump in the release workflow, rollback test | merged, CI green |
| #7 | Stage 4: NATS keys, Sealed Secrets, rotation drill, OIDC module | merged, CI green |
| #8 | Stage 5: Parquet export, browser report with DuckDB-WASM, live wallboard, `Web` check | merged, CI green |
| next | Branch `feat/stage6-access-monitoring`. Stage 6: dashboard login, AWS guardrails and time-limited access (validated only), metrics and alerts tested against planted incidents | committed locally, not pushed; see below |

`scripts/repo-settings.sh` now lists `Web` as a required check. It has not
been run: the owner runs it once stage 6 is merged (needs admin rights).

## Stage 6

- **Login** (`internal/app/wallboard/auth.go`): off unless `AUTH_USERS_FILE`
  is set, so Compose, k3d and the server behave as before. Argon2id hashes,
  HMAC-SHA256 session cookie with a current and a previous key (files read
  again every 30 s), 12 h lifetime, per-address token bucket on
  `POST /api/v1/login` (5, then one per 12 s; 429 with `Retry-After`),
  `http.CrossOriginProtection` on every unsafe request. `/login` is a
  server-rendered page with its own CSP; the front end follows a 401 there and
  shows "Sign out". Ops port unchanged.
- Chart: `wallboardApi.auth.*`, mounts the Secret `hotline-dashboard-auth`;
  `values-orion.yaml` keeps it **off**. `scripts/seal-secrets.sh` and the
  `Roll out secrets` workflow seal it from `DASHBOARD_USERS`,
  `DASHBOARD_SESSION_KEY` and `DASHBOARD_PREVIOUS_SESSION_KEY`.
  `go run ./scripts/dashboard-user NAME` writes a users line.
- **AWS access** (`infra/terraform/modules/identity-access`, ADR 0007): SCPs,
  Identity Center permission sets (PT4H read-only, PT1H operator), elevation
  with a request table, SNS, an Object Lock audit bucket and an elevated role
  only the executor can assume. **Never applied**; the Lambda code is not
  written. `internal/access` simulates the request, approval, expiry and audit
  rules.
- **Monitoring**: new metrics (contacts by outcome, consumer lag, logins,
  HTTP status classes); ten alerts in `deploy/monitoring/alerts.yaml` with
  runbooks in `docs/monitoring.md`. `internal/monitoring` evaluates them with
  promtool against simulated weeks: the normal week stays silent, each of ten
  planted incidents fires in time. The chart ships the rules off by default;
  no Prometheus runs on the server.
- Checked locally on this branch: `go test -race ./...`, `go vet`,
  golangci-lint v2.16.0, govulncheck, the alert evaluation with promtool
  3.17.0, `npm test`, `npm run build`, Playwright (27 tests, 6 new for the
  login), Lighthouse budgets, helm 4.3.3 lint, kubeconform, `terraform fmt`,
  `validate` and `test` for `identity-access` (14) and `github-oidc` (3),
  actionlint, gitleaks. **Not run locally:** Docker image builds,
  `scripts/smoke-compose.sh`, `scripts/e2e-k3d.sh`, `scripts/e2e-aws.sh`;
  the `Container`, `Kubernetes` and `AWS` jobs cover them.

## Release flow

- `values-orion.yaml` pins the signed images of release run 50881778109
  (`sha-a10701f71424`), which have neither the front end nor the login.
- The release workflow proposes new digests as a pull request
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
  and was never applied.
- The eventbridge-bridge is not in the chart, so it has no NATS user yet. When
  it is deployed, add it to `files/nats-permissions.conf`, the key list in
  `templates/_helpers.tpl` and `scripts/seal-secrets.sh`.

## Demo server

- Installed with `deploy/orion/install.sh`: k3d cluster `hotline` (8 GiB,
  4 CPUs, only on `127.0.0.1:6445` and `127.0.0.1:8088`) and Argo CD v3.6.7
  with the `hotline-platform` application.
- Undo: `deploy/orion/uninstall.sh` removes the cluster and nothing else.

## Open for the owner

1. Push `feat/stage6-access-monitoring`, open the pull request, get all nine
   checks green, merge. Then run `scripts/repo-settings.sh` so `Web` becomes
   required.
2. Check on the server that Argo CD shows `Synced` and `Healthy`.
3. **Needs an explicit yes:** the DNS record `hotline.dennisdiepolder.com`
   and the reverse-proxy site block (Caddy, see `deploy/orion/README.md`).
   Back up the proxy config, validate, reload only. Then an external port
   scan must show only 80/443.
4. Optional: create `RELEASE_PR_TOKEN` (fine-grained, this repository only,
   contents and pull requests read and write).
5. **Needs an explicit yes, because it changes the server:** the secrets
   bootstrap in `deploy/orion/README.md`, section "Secrets", then
   `nats.auth.enabled: true`.
6. **Needs an explicit yes:** the dashboard login, `deploy/orion/README.md`,
   section "Dashboard login": `DASHBOARD_*` secrets, workflow, then
   `wallboardApi.auth.enabled: true`, then check `proxyHops` from outside.
   Before the proxy block is live, nobody outside can reach the pages anyway.
7. Decide: which AWS account (new, or an organization with Identity Center),
   then apply `github-oidc` and `identity-access` and write the executor.
8. Decide: Prometheus on the server or elsewhere. Rules and scrape config are
   ready; whatever runs it must fit the 8 GiB budget next to the platform.
9. Decide: project and company names, licence.

## Next steps (from `docs/roadmap.md`)

1. Stage 3: the owner items above; decide whether the server also needs an
   automatic rollback (for example Argo Rollouts).
2. Stage 4: bootstrap the server, rotate once there.
3. Stage 5: the pages reach the server with the next digest bump; publicly
   only after the proxy block.
4. Stage 6: merge; then login, AWS and Prometheus as above.

## Known limits

- Local k3d needs access to `ghcr.io` blobs; if blocked, rely on the CI job.
- `registry.terraform.io` must be reachable for `terraform init`, or use a
  local provider mirror.
- Session-key rotation: a session started within about two minutes of the
  rollout may need one more login on a pod that has not reloaded yet.
- The login rate limit is per pod (two replicas), so the effective limit is
  up to twice the configured one.
