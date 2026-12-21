# Monitoring and alerts

Every service exposes Prometheus metrics on its ops port (`:8081/metrics`,
next to `/healthz` and `/readyz`). That port is never public and has no
login. The alert rules are in
[`deploy/monitoring/alerts.yaml`](../deploy/monitoring/alerts.yaml); a
matching scrape configuration is in
[`deploy/monitoring/prometheus.yaml`](../deploy/monitoring/prometheus.yaml).

Nothing runs a Prometheus by default: the demo server has 8 GiB and 4 CPUs
for everything. The chart can ship the rules (`monitoring.rules.enabled`,
as a `PrometheusRule` for the Prometheus Operator or as a `ConfigMap`), off
by default.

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
([rolling back](../deploy/orion/README.md#rolling-back)).

### HotlineTargetMissing

Prometheus finds no pod of a service for 2 minutes: the deployment is
scaled to zero, deleted, or the labels changed. Compare with
`helm -n hotline get manifest` and the Argo CD sync status.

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
