# 0004 Secrets: GitHub as the source, sealed for the cluster, rotation without downtime

- Status: accepted (implemented in stage 4; the server still has to be bootstrapped)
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
   Secrets certificate (public keys are safe in a public repo). It proposes
   the `SealedSecret` manifests and the matching public NATS keys as a pull
   request. Only the controller in the cluster holds the private key.
3. **Delivery:** Argo CD syncs the manifests; the Sealed Secrets controller
   updates the Kubernetes `Secret`.
4. **Pickup:** services read secrets from mounted files. A changed secret
   rolls the deployment (`maxUnavailable: 0`), so there is always a healthy
   replica. For NATS the public key is part of the pod template, so the
   rollout follows from Git alone. Stakater Reloader covers secrets without
   such a link and is optional.
5. **Rotation without a gap:** secrets shared by two parties (for example a
   NATS credential or an HMAC key between producer and consumer) accept a
   *current* and a *previous* value. Rotation is: add the new value as
   current, keep the old as previous, roll out, then drop previous in a
   second rollout.
6. **AWS:** CI uses OIDC federation to an IAM role with short-lived
   credentials. There is no AWS access key to rotate.

## NATS credentials: nkeys

| Option | Why (not) |
| --- | --- |
| Password or token | The server needs the secret or its hash, so both ends must be sealed and swapped |
| JWT with operator and accounts (`.creds`) | Made for many tenants. Needs an operator key, an account resolver and revocation lists for three users |
| **nkeys (chosen)** | Ed25519 key pairs. The server lists public keys only, so its configuration is not a secret; two keys per service are two lines; dropping one closes its connections |

One user per service, all in one account, with the permissions in
`deploy/helm/hotline-platform/files/nats-permissions.conf`. The integration
test loads the same file. A small container next to the NATS server sends
SIGHUP when the mounted configuration changes; the server does not restart.

`NATS_CREDS_FILE` still works for a server in JWT mode. Without any credential
the services connect anonymously, which only Docker Compose and tests use.

## Dashboard login (stage 6)

Same path, same rotation: `DASHBOARD_USERS` (Argon2id hashes, never
passwords), `DASHBOARD_SESSION_KEY` and, during a rotation,
`DASHBOARD_PREVIOUS_SESSION_KEY` are sealed into one Secret. wallboard-api
signs sessions with the current key, accepts both, and reads the mounted
files again every 30 seconds, so a rotation needs no restart. Dropping the
previous key ends the sessions it signed.

## Third-party tools

The Sealed Secrets controller, kubeseal and Reloader are built from their Go
modules. The module hash is pinned in `deploy/orion/addons/versions.env` and
the build image by digest, so there is no prebuilt binary or image to trust.

## Consequences

- Swapping a secret is `gh secret set NAME` plus two workflow runs, each with
  a pull request to merge.
- A leaked repository leaks nothing usable: sealed values only decrypt in
  the cluster.
- The private sealing key must be backed up outside the cluster. Losing it
  means re-sealing every secret from GitHub, which the same workflow does.
- Every service may still change the definition of both streams, because each
  creates them on start. Moving that into one setup job would tighten it.
- Events pause while the simulator, a single pod, moves to its new key. It
  resumes where it stopped, so none are lost.
