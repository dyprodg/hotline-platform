# In-cluster Prometheus

A lean Prometheus for the namespace `hotline`: one pod in the namespace
`monitoring`, ClusterIP only, reachable only from wallboard-api. Design,
limits, tests and runbooks: [docs/monitoring.md](../../../docs/monitoring.md#the-in-cluster-prometheus).

| File | What |
| --- | --- |
| `00-namespace.yaml` | Namespace `monitoring`, Pod Security `restricted` |
| `10-rbac.yaml` | ServiceAccount; Role and RoleBinding in `hotline` (pods: get, list, watch) |
| `20-networkpolicy.yaml` | Ingress only: default deny, 9090 from wallboard-api in `hotline` |
| `30-configmap.yaml` | Generated from `deploy/monitoring/`; do not edit |
| `40-prometheus.yaml` | Deployment (pinned image, 384Mi, 7d / 400MB) and Service |

Install with [`../monitoring.sh`](../monitoring.sh), or let Argo CD sync it
with [`../argocd-monitoring.yaml`](../argocd-monitoring.yaml). Both are server
changes and wait for the owner. After changing a rule or the scrape config:

```sh
go test ./internal/monitoring/ -run TestRulesShippedToTheInClusterPrometheus -update
```
