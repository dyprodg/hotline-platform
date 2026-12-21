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

## Tested by

The `Server install` workflow runs `install.sh` on a fresh GitHub runner
whenever these files change, checks the resource caps and that nothing
listens on a public interface, then runs `uninstall.sh`.
