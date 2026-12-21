# 0004 Secrets: GitHub as the source, sealed for the cluster, rotation without downtime

- Status: accepted (implemented with the deployment stage)
- Date: 2026-12-21

## Context

The repository is public. Deployment is pull-based (Argo CD on the server
pulls from Git); GitHub must not get access to the server. The owner wants
to replace a secret, trigger a redeploy, and have every service pick up the
new value without breaking.

## Decision

1. **Source of truth:** GitHub Actions secrets in an environment named
   `production`, set with `gh secret set`. No plaintext secret is ever
   committed; gitleaks scans every push and the full history.
2. **Transport:** a manually triggered workflow, `Roll out secrets`, reads
   the GitHub secrets and encrypts them with the cluster's public Sealed
   Secrets certificate (public keys are safe in a public repo). It commits
   only the `SealedSecret` manifests. Only the controller in the cluster holds
   the private key.
3. **Delivery:** Argo CD syncs the manifests; the Sealed Secrets controller
   updates the Kubernetes `Secret`.
4. **Pickup:** services read secrets from mounted files and reload on change
   where they can. Where they cannot, Stakater Reloader restarts the
   deployment with a rolling update (`maxUnavailable: 0`), so there is always
   a healthy replica.
5. **Rotation without a gap:** secrets shared by two parties (for example a
   NATS credential or an HMAC key between producer and consumer) accept a
   *current* and a *previous* value. Rotation is: add the new value as
   current, keep the old as previous, roll out, then drop previous in a
   second rollout.
6. **AWS:** CI uses OIDC federation to an IAM role with short-lived
   credentials. There is no AWS access key to rotate.

## Consequences

- Swapping a secret is `gh secret set NAME` plus one workflow run.
- A leaked repository leaks nothing usable: sealed values only decrypt in
  the cluster.
- The sealing certificate must be backed up outside the cluster; losing the
  controller key means re-sealing every secret from GitHub, which the same
  workflow does.
