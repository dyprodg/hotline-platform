# Security policy

## Reporting a vulnerability

Please use GitHub's private vulnerability reporting ("Security" tab,
"Report a vulnerability"). Do not open a public issue. You will get an answer
within five working days.

## What this repository does

- All data is synthetic. No real customer, agent or company data is used.
- No secrets are committed. A secret scan runs on every push and pull
  request; GitHub push protection is enabled.
- Dependencies are checked with `govulncheck` and updated by Dependabot.
- GitHub Actions are pinned to commit SHAs and run with read-only tokens by
  default.
- Container images are distroless, run as non-root and have no shell.
- See [ADR 0004](docs/adr/0004-secrets.md) for how runtime secrets are
  handled and rotated.
