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

{{/*
Public NATS keys per service as YAML, current key first. Values win over the
file scripts/seal-secrets.sh writes next to the sealed seeds.
*/}}
{{- define "hp.natsPublicKeys" -}}
{{- $auth := .Values.nats.auth -}}
{{- $keys := $auth.publicKeys -}}
{{- if and (not $keys) $auth.sealedDir -}}
{{- $keys = .Files.Get (printf "%s/nats-public-keys.yaml" $auth.sealedDir) | fromYaml -}}
{{- end -}}
{{- range $service := list "simulator" "event-gateway" "kpi-service" -}}
{{- if not (get $keys $service) -}}
{{- fail (printf "nats.auth is enabled but there is no public key for %s; run the 'Roll out secrets' workflow first (deploy/orion/README.md)" $service) -}}
{{- end -}}
{{- range get $keys $service -}}
{{- if not (regexMatch "^U[A-Z2-7]{55}$" .) -}}
{{- fail (printf "nats.auth: a key of %s is not a public user key" $service) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toYaml $keys -}}
{{- end }}

{{/*
What a NATS client needs to authenticate. The seed is a mounted file, never an
environment variable. The public key makes a pod wait for the matching seed,
and changing it rolls the deployment. Usage: (list $ "simulator")
*/}}
{{- define "hp.natsAuthEnv" -}}
{{- $root := index . 0 -}}
{{- if $root.Values.nats.auth.enabled }}
- name: NATS_NKEY_SEED_FILE
  value: /etc/hotline/nats/seed
- name: NATS_NKEY_PUBLIC
  value: {{ index (get (include "hp.natsPublicKeys" $root | fromYaml) (index . 1)) 0 }}
{{- end }}
{{- end }}

{{- define "hp.natsAuthMount" -}}
{{- if .Values.nats.auth.enabled }}
volumeMounts:
  - {name: nats-seed, mountPath: /etc/hotline/nats, readOnly: true}
{{- end }}
{{- end }}

{{- define "hp.natsAuthVolume" -}}
{{- $root := index . 0 -}}
{{- if $root.Values.nats.auth.enabled }}
volumes:
  - name: nats-seed
    secret:
      secretName: {{ $root.Values.nats.auth.secretPrefix }}{{ index . 1 }}
      defaultMode: 0440
      items:
        - {key: seed, path: seed}
{{- end }}
{{- end }}

{{/* Stakater Reloader, where installed, restarts the deployment when the Secret changes. */}}
{{- define "hp.natsAuthAnnotations" -}}
{{- $root := index . 0 -}}
{{- if $root.Values.nats.auth.enabled }}
annotations:
  secret.reloader.stakater.com/reload: {{ $root.Values.nats.auth.secretPrefix }}{{ index . 1 }}
{{- end }}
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
