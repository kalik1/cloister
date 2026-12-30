{{- define "cloister.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag | default .Chart.AppVersion }}
{{- end }}

{{- /* cloister.labels (dict "root" $ "component" "gateway") */ -}}
{{- define "cloister.labels" -}}
{{ include "cloister.selector" . }}
app.kubernetes.io/version: {{ .root.Chart.AppVersion | quote }}
app.kubernetes.io/part-of: cloister
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{- define "cloister.selector" -}}
app.kubernetes.io/name: cloister
app.kubernetes.io/component: {{ .component }}
{{- end }}

{{- /* What every Cloister container runs with: nothing it does not need. */ -}}
{{- define "cloister.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities: {drop: [ALL]}
{{- end }}
{{- define "cloister.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
fsGroup: 65532
seccompProfile: {type: RuntimeDefault}
{{- end }}

{{/*
The namespace of Headlamp's list of clusters, or nothing: the list leads through the gateway, so there is none
without it, or without hosted clusters. Read through a guard: an upgrade with --reuse-values has the values of an older
chart, without the key.
*/}}
{{- define "cloister.headlampNamespace" -}}
{{- if and .Values.gateway.enabled (include "cloister.hostedClusters" .) }}{{ (.Values.headlamp | default dict).namespace | default "" }}{{ end -}}
{{- end }}

{{- define "cloister.headlampClusterName" -}}
{{ (.Values.headlamp | default dict).clusterName | default "main" }}
{{- end }}

{{- /* "true" with hosted clusters, or nothing. Without the key (--reuse-values, as above): with them, as ever. */ -}}
{{- define "cloister.hostedClusters" -}}
{{- if ne (toString (dig "enabled" true (.Values.hostedClusters | default dict))) "false" }}true{{ end -}}
{{- end }}

{{- /* "true" with the boot server, or nothing. Cloister without hosted clusters is its boot server. */ -}}
{{- define "cloister.boot" -}}
{{- if or .Values.boot.enabled (not (include "cloister.hostedClusters" .)) }}true{{ end -}}
{{- end }}
