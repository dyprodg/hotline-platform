# Contributing

## Workflow

1. Branch from `main`, one topic per branch.
2. Open a pull request. `main` is protected: changes only land through pull
   requests with green checks.
3. Squash-merge. The pull request title becomes the commit message, written
   as [Conventional Commits](https://www.conventionalcommits.org/)
   (`feat:`, `fix:`, `docs:`, `ci:`, `refactor:`, `test:`).

## Before you push

```sh
make check   # lint, tests, every scenario end to end
```

## Checks on every pull request

| Check | What it guards |
| --- | --- |
| Lint | golangci-lint with gosec, errorlint, revive and others |
| Test | Unit tests with the race detector, `go mod tidy` is clean |
| Contract | Every event of a full scenario validates against the JSON Schema |
| Plausibility | Simulated KPIs stay in realistic bands; planted patterns stay visible |
| Scenarios | Every scenario runs end to end; reports appear in the job summary |
| Security | govulncheck, secret scan over the full history, CodeQL |
| Container | Image builds and passes a smoke test |

## Changing behaviour

- A change to the simulation model that moves the KPIs must keep the
  plausibility tests green. If a band is wrong, change it in the same pull
  request and explain why.
- A change to the event format follows [docs/events.md](docs/events.md).
- A decision that is hard to reverse gets an ADR in `docs/adr/`.

## Repository settings

Branch protection, secret scanning, Dependabot and the Actions token
permissions are kept as code in
[`scripts/repo-settings.sh`](scripts/repo-settings.sh). Run it once with an
admin `gh` login; run it again after changing it. `main` needs a pull request
with all checks green. No approval is required because the project has a
single maintainer; code owners are still requested as reviewers.
