{{/* Common labels. */}}
{{- define "hp.labels" -}}
app.kubernetes.io/part-of: hotline-platform
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end }}

{{/* Selector labels for one component. Usage: include "hp.selector" (list $ "kpi-service") */}}
{{- define "hp.selector" -}}
app.kubernetes.io/name: {{ index . 1 }}
app.kubernetes.io/instance: {{ (index . 0).Release.Name }}
{{- end }}

{{/* Image reference for one service. */}}
{{- define "hp.image" -}}
{{- $root := index . 0 -}}
{{- $name := index . 1 -}}
{{- $digest := get $root.Values.image.digest $name -}}
{{- if $digest -}}
{{ printf "%s/%s@%s" $root.Values.image.registry $name $digest }}
{{- else -}}
{{ printf "%s/%s:%s" $root.Values.image.registry $name (default $root.Chart.AppVersion $root.Values.image.tag) }}
{{- end -}}
{{- end }}

{{/* Restricted pod security, shared by every pod. */}}
{{- define "hp.podSecurity" -}}
automountServiceAccountToken: false
securityContext:
  runAsNonRoot: true
  runAsUser: 65532
  runAsGroup: 65532
  fsGroup: 65532
  seccompProfile:
    type: RuntimeDefault
{{- end }}

{{- define "hp.containerSecurity" -}}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop: [ALL]
{{- end }}

{{/* Environment shared by the Go services. */}}
{{- define "hp.commonEnv" -}}
- name: NATS_URL
  value: nats://{{ .Release.Name }}-nats:4222
- name: SCENARIO
  value: /scenarios/{{ .Values.scenario }}.yaml
- name: STREAM_RETENTION
  value: {{ .Values.streamRetention | quote }}
- name: LOG_LEVEL
  value: {{ .Values.logLevel | quote }}
- name: OPS_ADDR
  value: ":8081"
{{- end }}

{{/* Probes on the ops port. */}}
{{- define "hp.probes" -}}
startupProbe:
  httpGet: {path: /readyz, port: ops}
  periodSeconds: 2
  failureThreshold: 150
readinessProbe:
  httpGet: {path: /readyz, port: ops}
  periodSeconds: 5
livenessProbe:
  httpGet: {path: /healthz, port: ops}
  periodSeconds: 10
  failureThreshold: 3
{{- end }}
