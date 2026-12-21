# Demo server

The platform runs on an existing server next to other services. The setup
is built so that it cannot get in their way:

| Concern | How |
| --- | --- |
| Memory and CPU | The k3d node container is capped at 8 GiB and 4 CPUs (`docker update`) |
| Ports | Kubernetes API on `127.0.0.1:6445`, ingress on `127.0.0.1:8088`; nothing new is reachable from outside |
| Public entry | Only through the existing reverse proxy, with one extra site block |
| Access | Argo CD inside the cluster pulls from GitHub. GitHub has no credentials for the server |
| Removal | `deploy/orion/uninstall.sh` deletes the cluster and nothing else |

## Install

On the server, from a checkout of this repository:

```sh
deploy/orion/install.sh
```

The script checks that at least 10 GiB of memory are free, installs a
checksum-verified k3d, creates the cluster and installs Argo CD with the
`hotline-platform` application. It is idempotent.

## Public entry (Caddy)

One site block, then a graceful reload (`caddy reload`, no restart):

```caddyfile
hotline.dennisdiepolder.com {
	reverse_proxy 127.0.0.1:8088
	header -Server
}
```

DNS: an `A` record `hotline.dennisdiepolder.com` pointing at the server.

## Deploying a change

1. Merge a pull request. The release workflow publishes signed images.
2. The same workflow opens a pull request `chore/bump-digests-<version>` that
   pins their digests in `values-orion.yaml`. Merge it once the checks are
   green.
3. Argo CD syncs the chart from `main` within three minutes.

CI has no access to the server. Step 2 needs the optional secret
`RELEASE_PR_TOKEN` (a fine-grained token for this repository only, contents
and pull requests read and write). Without it the run attaches the updated
`values-orion.yaml` as an artifact, to be committed by hand:
`scripts/bump-digests.sh` does the same locally.

## Rolling back

Revert the bump pull request (the "Revert" button on GitHub) and merge it.
Argo CD then deploys the previous digests. `kubectl rollout undo` or a
rollback in Argo CD does not last: self-heal restores what `main` says.

What happens to a broken image until then:

- Event gateway, KPI service and wallboard API roll with `maxUnavailable: 0`.
  A new pod that never becomes ready replaces nothing, so the old pods keep
  serving. After six minutes without progress Argo CD shows `Degraded`.
- The simulator allows only one pod at a time (`Recreate`). A broken
  simulator image stops new events until the revert; the API keeps serving.
- **Argo CD does not revert by itself.** It renders the chart and never
  creates a Helm release, so Helm's automatic rollback
  (`helm upgrade --rollback-on-failure`, formerly `--atomic`) does not apply
  on this server. CI proves that rollback for the chart in a k3d cluster.

- With NATS authentication on, never go back to images from before it: they
  cannot authenticate. Switch `nats.auth.enabled` off in the same revert.

## Secrets

Design: [ADR 0004](../../docs/adr/0004-secrets.md). Each service has its own
NATS key pair (nkey). The private half, the seed, lives in the GitHub
environment `production` and, encrypted, in this repository. The public half
is all the NATS server knows.

| What | Where | Secret |
| --- | --- | --- |
| Seeds `NATS_SEED_SIMULATOR`, `NATS_SEED_EVENT_GATEWAY`, `NATS_SEED_KPI_SERVICE` | GitHub environment `production` | yes |
| Private sealing key | only in the cluster, namespace `sealed-secrets`, plus your backup | yes |
| Sealing certificate `deploy/orion/sealed-secrets-cert.pem` | this repository | no |
| Sealed seeds and public keys `deploy/helm/hotline-platform/sealed/orion/` | this repository | no |

### Bootstrap, once and in this order

NATS runs without authentication until step 5, exactly as before.

1. The images on the server must support it: merge the digest bump that
   follows the pull request with this section.
2. On the server, from a checkout of `main`:

   ```sh
   deploy/orion/addons.sh --cert-out deploy/orion/sealed-secrets-cert.pem
   ```

   It builds the Sealed Secrets controller from hash-checked source with two
   compile jobs, imports it into the cluster `hotline` and writes the public
   certificate. The build runs in Docker on the host, outside the cluster's
   8 GiB limit, and pulls the golang image; pick a quiet moment. Commit the
   certificate through a pull request.
3. Back up the private sealing key to a password manager, never to this
   repository:

   ```sh
   docker exec k3d-hotline-server-0 kubectl -n sealed-secrets get secret \
     -l sealedsecrets.bitnami.com/sealed-secrets-key=active -o yaml
   ```

4. Create the GitHub environment `production`, limit it to the branch `main`,
   and store the seeds. They go straight from the generator to GitHub:

   ```sh
   for s in SIMULATOR EVENT_GATEWAY KPI_SERVICE; do
     go run ./scripts/natskey generate | gh secret set "NATS_SEED_$s" --env production
   done
   ```

   Run the workflow `Roll out secrets` (action `rotate`) and merge its pull
   request. Without `RELEASE_PR_TOKEN` the run attaches the files as the
   artifact `sealed-orion` instead.
5. Set `nats.auth.enabled: true` in `values-orion.yaml` through a pull
   request. NATS and its clients restart once: events pause for a moment and
   catch up, the API keeps serving the last figures.

### Rotating a key

1. `go run ./scripts/natskey generate | gh secret set NATS_SEED_SIMULATOR --env production`
   (or any of the others, or all).
2. Run `Roll out secrets` with `rotate` and merge the pull request. NATS now
   accepts the new and the previous key; the deployments roll to the new one.
3. When Argo CD shows `Healthy`, run it again with `drop-previous` and merge.
   The old key stops working within about two minutes.

After a leak, run `drop-previous` straight away in step 2. The old key then
dies with the first rollout; event flow pauses until the new pods are up.

A pod that starts before its new seed has arrived refuses to run and is
retried by Kubernetes, while the old pods keep working.

### Losing the sealing key

A new cluster creates a new key. Either restore the backup before running
`addons.sh`, or commit the new certificate and run `Roll out secrets` with
`reseal`. GitHub is the source, so nothing is lost.

### Stakater Reloader (optional)

`deploy/orion/addons.sh --with-reloader` also installs Reloader, limited to
the namespace `hotline`. The deployments carry its annotation. NATS keys do
not need it, because a new public key changes the pod template and rolls the
deployment by itself; it is for later secrets without such a link. CI does not
install Reloader.

## Tested by

`scripts/e2e-k3d.sh` runs `addons.sh`, seals fresh seeds and rotates all of
them in a k3d cluster on every pull request.

The `Server install` workflow runs `install.sh` on a fresh GitHub runner
whenever these files change, checks the resource caps and that nothing
listens on a public interface, then runs `uninstall.sh`.
