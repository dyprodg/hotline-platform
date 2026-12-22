# Monitoring and alerts

Every service exposes Prometheus metrics on its ops port (`:8081/metrics`,
next to `/healthz` and `/readyz`). That port is never public and has no
login. The alert rules are in
[`deploy/monitoring/alerts.yaml`](../deploy/monitoring/alerts.yaml); a
matching scrape configuration is in
[`deploy/monitoring/prometheus.yaml`](../deploy/monitoring/prometheus.yaml).

The chart can ship the rules (`monitoring.rules.enabled`, as a
`PrometheusRule` for the Prometheus Operator or as a `ConfigMap`), off by
default. For a cluster without an operator there is a lean Prometheus of
its own, described next.

## The in-cluster Prometheus

[`deploy/orion/monitoring/`](../deploy/orion/monitoring/) is one small
Prometheus in the namespace `monitoring`, sized for the demo server, which
has 8 GiB and 4 CPUs for everything:

```
wallboard-api ──:9090──► prometheus (namespace monitoring, ClusterIP only)
                              │ scrapes :8081/metrics of every pod
                              ▼
               namespace hotline: simulator, event-gateway, kpi-service,
                                  wallboard-api, crm-service (when enabled)
```

| Concern | How |
| --- | --- |
| Image | `quay.io/prometheus/prometheus:v3.17.0`, pinned by its multi-arch index digest; the same version as the promtool that tests the rules |
| Size | 1 replica, `Recreate`; requests 50m CPU and 128Mi, memory limit 384Mi. TSDB on an `emptyDir` of at most 600Mi, kept 7 days or 400MB, whichever ends first. A restart loses the history |
| Access to Kubernetes | A `Role` in `hotline` (pods: get, list, watch) bound to the service account `monitoring/prometheus`. No `ClusterRole`: service discovery lists only that namespace |
| Network | Ingress only. Default deny in `monitoring`, then port 9090 only from pods labelled `app.kubernetes.io/name=wallboard-api` in `hotline` (one `from` entry with both selectors). The chart's `metrics` policy lets Prometheus scrape port 8081. No egress rules: Kubernetes API traffic is DNAT'd, and whether k3s matches a policy before or after that is fragile |
| Exposure | A `ClusterIP` Service on 9090. Never an Ingress or a public port. The admin and lifecycle APIs stay off |
| Pod security | Non-root (65534), read-only root file system, all capabilities dropped, `RuntimeDefault` seccomp; the namespace enforces the `restricted` Pod Security Standard |
| Configuration | `30-configmap.yaml` is generated from `deploy/monitoring/prometheus.yaml` and `alerts.yaml`; a test fails when it differs. The pod carries the ConfigMap's checksum, so a rule change rolls it |

The browser never talks to Prometheus. wallboard-api serves a reduced
summary at `GET /api/v1/monitoring/status`:

```json
{"configured": true, "targets": {"up": 6, "down": 0},
 "alerts": [{"name": "HotlineTargetDown", "severity": "critical", "since": "2026-12-22T10:00:00Z"}]}
```

- Without `PROMETHEUS_URL` (chart: `monitoring.prometheus.enabled: false`)
  it answers `{"configured": false, …}`, and the front end hides the panel.
- It calls exactly two fixed paths below `PROMETHEUS_URL`,
  `/api/v1/targets?state=active` and `/api/v1/alerts`. Nothing in the
  browser request reaches Prometheus, redirects are not followed, and an
  invalid `PROMETHEUS_URL` (not http(s), credentials, query) switches the
  summary off with one log line.
- Both calls share a 2 s timeout. The answer is cached for 10 s, and
  concurrent requests wait for one upstream call, so refreshing browsers
  never hammer Prometheus.
- Only firing alerts are listed, critical first, at most 50. Labels other
  than the name and severity, annotations, values and scrape errors are
  never passed on.
- When Prometheus fails or times out the answer is still 200, with
  `configured: true`, no targets and no alerts, and no upstream error text.

### Installing it

On the demo server this is a server change and waits for the owner. Until
then nothing of it runs there. When approved:

```sh
deploy/orion/monitoring.sh          # idempotent; prints the manifests with --print
```

Then set `monitoring.prometheus.enabled: true` in `values-orion.yaml`
through a pull request. To let Argo CD keep it in sync with `main` instead,
apply [`deploy/orion/argocd-monitoring.yaml`](../deploy/orion/argocd-monitoring.yaml)
once. `monitoring.sh --delete` removes the namespace, the Role and the
RoleBinding again, and nothing else.

### How it is tested

- `internal/monitoring/orion_test.go`: the ConfigMap matches the sources
  byte for byte and the pod's checksum matches the ConfigMap; promtool
  checks the configuration as deployed and with a 5 s scrape interval; the
  manifests keep the pinned image, the limits, the Role, the policies and
  the ClusterIP Service listed above.
- `internal/app/wallboard/monitoring_test.go` (with `-race`), against a fake
  Prometheus: not configured, healthy targets and firing alerts, no
  passthrough, cache, concurrent requests, timeout, 5xx, bad JSON,
  redirects, invalid URLs.
- `scripts/e2e-k3d.sh` runs three hooks in a fresh k3d cluster:
  `images-monitoring.sh` imports the pinned image by digest,
  `installed-monitoring.sh` runs `monitoring.sh` with a 5 s scrape interval
  while the events arrive, and `checks-monitoring.sh` requires every
  service's target to be up and both rule groups loaded, switches
  `monitoring.prometheus.enabled` on, requires
  `/api/v1/monitoring/status` to report the targets, and requires a pod in
  `hotline` without the wallboard-api label to be refused on 9090. Each
  wait ends after at most 120 s.

## Metrics

| Service | Metric | Meaning |
| --- | --- | --- |
| simulator | `hotline_sim_events_published_total`, `hotline_sim_publish_retries_total`, `hotline_sim_time_seconds` | Events sent to the GENESYS stream, retries, simulated time of the newest event |
| event-gateway | `hotline_gateway_events_total{result}` | `valid` forwarded, `invalid` dead-lettered, `retry` |
| event-gateway | `hotline_gateway_pending_events` | Raw events not processed yet (consumer lag) |
| kpi-service | `hotline_kpi_pending_events`, `hotline_kpi_events_consumed`, `hotline_kpi_as_of_seconds` | Lag, events consumed, newest event time |
| kpi-service | `hotline_queue_contacts_total{queue,outcome}` | Contacts today: `offered`, `answered`, `answered_in_sl`, `abandoned`, `short_abandoned`. Restarts at midnight, which PromQL treats as a counter reset |
| kpi-service | `hotline_queue_waiting`, `hotline_queue_longest_wait_seconds`, `hotline_agents{state}`, `hotline_agents_logged_in` | Live figures |
| wallboard-api | `hotline_wallboard_http_responses_total{code}` | Answers of the public port by class (`2xx` … `5xx`) |
| wallboard-api | `hotline_wallboard_logins_total{result}` | `success`, `failure`, `rate_limited`, `cross_origin`, `bad_request` |
| wallboard-api | `hotline_wallboard_stream_clients`, `hotline_wallboard_last_snapshot_timestamp_seconds` | Open event streams, newest snapshot from the KPI service |
| crm-service | `hotline_crm_http_responses_total{listener,code}` | Answers of the REST (`api`) and MCP (`mcp`) ports by class |
| crm-service | `hotline_crm_mcp_calls_total{tool,outcome}`, `hotline_crm_mcp_call_duration_seconds{tool}` | Tool calls by business outcome, or `error` when the call itself failed; their latency |
| crm-service | `hotline_crm_mcp_auth_failures_total` | MCP requests refused for a missing, unknown or rate-limited bearer token |
| crm-service | `hotline_crm_cases_pending`, `hotline_crm_changes_total{kind,outcome}` | Level-2 queue length; change requests |
| crm-service | `hotline_crm_audit_entries_total`, `hotline_crm_audit_chain_valid` | Journal lines written; 1 while the hash chain verifies |
| crm-service | `hotline_crm_event_stream_clients` | Open CRM event streams |

The names are frozen in `internal/telco/api/metrics.go`. crm-service is
optional (`crmService.enabled`). Its rules sit in their own group,
`hotline-crm`, and each needs crm-service's own series, so none can fire
where it is switched off. For the same reason crm-service is part of
`HotlineTargetDown` (a target exists only when it is deployed) but not of
`HotlineTargetMissing`.

## How the rules are tested

`internal/monitoring/alerts_test.go` plays real scenarios through the KPI
service's own metrics collector, one sample per simulated minute, and plants
incidents on top. promtool (built from the pinned Prometheus module) then
evaluates the rules over those series:

| Case | Must fire | Within |
| --- | --- | --- |
| Normal week (7 days, with its planted Monday-morning dip) | nothing | – |
| Grid outage (scenario `outage`, Monday 10:15) | `HotlineOutageCallSurge` | 30 min |
| Annual billing run (scenario `billing-run`, Monday of week two, 07:00) | `HotlineHighAbandonRate`, `HotlineServiceLevelBreach` | 90 min |
| Simulator stalls (Tuesday 10:00) | `HotlineNoEventsIngested` | 25 min |
| 10 % of events break the contract | `HotlineDeadLetters` | 15 min |
| 5000 events wait at the gateway | `HotlineEventBacklog` | 12 min |
| kpi-service fails its scrapes | `HotlineTargetDown` | 4 min |
| wallboard-api disappears | `HotlineTargetMissing` | 9 min |
| A quarter of wallboard requests fail with 5xx | `HotlineWallboardErrors` | 10 min |
| Ten rate-limited logins a minute | `HotlineLoginRateLimited` | 5 min |
| crm-service is switched off (no series at all, 3 hours) | nothing | – |
| crm-service fails its scrapes | `HotlineTargetDown` | 4 min |
| Ten of thirty CRM answers a minute are 5xx | `HotlineCRMErrors` | 10 min |
| Ten refused MCP requests a minute | `HotlineMCPAuthFailures` | 5 min |
| 30 % of MCP tool calls fail | `HotlineMCPToolErrors` | 10 min |
| Every MCP tool call takes 0.9 s | `HotlineMCPSlowToolCalls` | 10 min |
| 25 cases wait for level 2 | `HotlineL2QueueBacklog` | 35 min |
| The audit chain stops verifying | `HotlineAuditChainBroken` | 3 min |

Normal crm-service traffic in every recording: 20 answers and 12 tool
calls a minute, each call 40 ms, three cases waiting for level 2, an intact
audit chain and no refused MCP requests.

For every incident nothing may fire before it starts, and exactly the named
alerts must have fired by the deadline. Other tests require every alert to
have a runbook entry below and an incident that raises it, and every metric a
rule uses to be exported by a service. Locally:

```sh
go install github.com/prometheus/prometheus/cmd/promtool@v0.317.0
go test ./internal/monitoring/ -args -promtool "$(go env GOPATH)/bin/promtool"
```

Thresholds were chosen from the simulations, not guessed: over an hour the
normal week peaks at an abandon rate of 0.28 and drops to a service level of
0.34 (Saturday morning); the billing run reaches 0.70 and 0.07. The outage
queue takes at most 13 contacts in 15 minutes in any normal week and 56
during the outage. The longest pause without events while agents are logged
in is 15 minutes, after closing.

## Runbooks

### HotlineTargetDown

A pod answers no scrapes for 2 minutes. `kubectl -n hotline get pods`, then
`kubectl -n hotline describe pod` and the logs of the one that is not ready.
A crash loop after a release: revert the digest bump
([rolling back](../deploy/orion/README.md#rolling-back)). For crm-service,
also check its journal volume: a pod that cannot replay the journal does not
become ready (`kubectl -n hotline logs deploy/<release>-crm-service`).

### HotlineTargetMissing

Prometheus finds no pod of a service for 2 minutes: the deployment is
scaled to zero, deleted, or the labels changed. Compare with
`helm -n hotline get manifest` and the Argo CD sync status. crm-service is
not watched here, because it may be switched off on purpose.

### HotlineNoEventsIngested

Agents are logged in, so the hotline is open, but the gateway has forwarded
nothing for 20 minutes. Check in this order: simulator logs
(`publish failed`), `hotline_sim_publish_retries_total`, NATS
(`kubectl -n hotline logs statefulset/<release>-nats`), the gateway's
`hotline_gateway_pending_events`. The simulator resumes from the newest
event in the stream after a restart, so restarting it loses nothing.

### HotlineDeadLetters

More than 1 % of events break the contract and go to the dead-letter
subject. The gateway logs each one as `contract violation` with the reason.
Usually a producer changed its format: compare with
`internal/genesys/schemas/genesys-eventbridge.json`.

### HotlineEventBacklog

A consumer has more than 1000 unprocessed events for 10 minutes. After a
KPI service restart the replay is normal and takes seconds; a backlog that
stays means the consumer is stuck or too slow. Check its logs and CPU
throttling.

### HotlineOutageCallSurge

More than 30 calls in 15 minutes on the outage queue (`q-outage`); normal
is at most 13. Callers are reporting a grid outage: confirm it with the
network operations centre and switch on the outage announcement, which
answers most callers before they reach an agent.

### HotlineHighAbandonRate

Over the last hour, more than 40 % of callers hung up (at least 50
contacts). Demand exceeds staffing, as in the billing run. Pull agents from
back-office work onto the queues and check whether a known event (bills,
price letters) explains the volume.

### HotlineServiceLevelBreach

Over the last hour, fewer than a quarter of callers were answered within
the queue's threshold (at least 50 contacts). Same measures as for the
abandon rate; this one often fires first.

### HotlineWallboardErrors

wallboard-api answers more than 5 % of requests with 5xx. `503 no data yet`
means it has no connection to the KPI service: check that the KPI service
is ready. `503 too many clients` means the event-stream limit (500) is
reached.

### HotlineLoginRateLimited

More than 20 logins refused by the rate limit in 10 minutes: someone is
guessing passwords, or a script retries a wrong one. The limit holds them
off (5 attempts, then one every 12 seconds per address). Check the
`login failed` log lines for the addresses. If `AUTH_PROXY_HOPS` is wrong,
every visitor shares the proxy's address and real users are locked out:
compare the logged addresses with real client addresses.

### HotlineCRMErrors

crm-service answers more than 5 % of REST and MCP requests with 5xx (at
least 10 in 5 minutes). `hotline_crm_http_responses_total{listener}` tells
which port: `api` is the CRM behind wallboard-api, `mcp` the voice agents'
endpoint. Check `kubectl -n hotline logs deploy/<release>-crm-service`; a
full journal volume makes every write fail
(`kubectl -n hotline describe pvc`).

### HotlineMCPAuthFailures

More than 20 requests to `/mcp` were refused in 10 minutes for a missing,
unknown or rate-limited bearer token. Usual cause: a token was rotated but
the ElevenLabs workspace secret still holds the old one, so every call of
that agent fails. Compare the agent ids in the crm-service log with the
lines of the `hotline-mcp-tokens` Secret, and finish the rotation
([ADR 0004](adr/0004-secrets.md)). Refusals from unknown addresses with no
agent id are probing; the per-address rate limit holds them off.

### HotlineMCPToolErrors

More than 10 % of tool calls end in an error (at least 5 in 10 minutes).
Business outcomes such as `denied` or `escalated` do not count, only calls
the agent could not use: schema-invalid arguments, unknown ids, internal
errors. `hotline_crm_mcp_calls_total{outcome="error"}` by `tool` shows
which tool. After a change to an agent's prompt or tool description,
arguments that no longer match the schema are the usual cause: compare with
the blueprints in `deploy/elevenlabs/`.

### HotlineMCPSlowToolCalls

The slowest 5 % of tool calls take longer than half a second over 5
minutes (at least 10 calls); the target is 300 ms. Callers hear the agent
pause. Check crm-service's CPU throttling
(`kubectl -n hotline top pod`), the journal volume's latency (every write
waits for `fsync`) and `hotline_crm_mcp_call_duration_seconds` by `tool`.

### HotlineL2QueueBacklog

More than 10 cases have waited for a level-2 decision for 30 minutes.
Callers wait for credits, SIM swaps or technician visits that the first
level may not approve. Assign level-2 specialists to the queue in
`/queues`; the four-eyes rule means the person who requested a case cannot
approve it. Many escalations of one kind point to a policy limit that is
too low, which `/agents` shows.

### HotlineAuditChainBroken

The hash chain of crm-service's audit journal no longer verifies: a line
was changed, removed or cut off outside the service. Every change since
that line is in doubt. Do not restart or reset the service, which would
hide the evidence. `GET /api/v1/crm/audit/verify` names the first bad
`seq`. Copy the journal off the volume, compare it with a backup, and only
then decide whether to restore it.
