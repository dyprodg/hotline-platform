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

Merge a pull request. The release workflow publishes signed images; Argo
CD syncs the chart from `main` within three minutes. There is no manual
deploy step and no access from CI to the server.

## Tested by

The `Server install` workflow runs `install.sh` on a fresh GitHub runner
whenever these files change, checks the resource caps and that nothing
listens on a public interface, then runs `uninstall.sh`.
