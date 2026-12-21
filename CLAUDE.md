# Working on this repository

Read `docs/HANDOFF.md` first: current state, open pull requests and next steps.

## Rules

- The repository is **public**. Never commit secrets, server addresses,
  credentials or personal data. Secrets live only in GitHub Secrets
  (design: `docs/adr/0004-secrets.md`). A secret must be swappable with a
  redeploy and nothing may break.
- Status is always reported against `docs/roadmap.md`. "Done" means merged
  into `main` with the named test green in CI. Update the roadmap in the same
  pull request as the work.
- Work on a branch, open a pull request, let CI run. `main` is protected
  (`scripts/repo-settings.sh`): squash merge, linear history, required checks.
- Pin everything: actions by commit SHA, images by digest, downloaded tools by
  checksum.
- The demo server runs other production services. Only the k3d cluster
  `hotline` and the one reverse-proxy site block belong to this project.
  Never stop, restart or change anything else there, and ask the owner
  before any change on the server, DNS or reverse proxy.
- Language: code, commits and docs in English. Talk to the owner in German
  (Swiss spelling, "ss").

## Commands

```sh
make check        # lint, race tests, scenarios, vuln scan
make test         # unit and integration tests
make up / down    # whole platform in Docker Compose
make smoke        # compose smoke test
scripts/e2e-aws.sh   # Terraform + bridge against MiniStack
scripts/e2e-k3d.sh   # Helm chart in a fresh k3d cluster
```
