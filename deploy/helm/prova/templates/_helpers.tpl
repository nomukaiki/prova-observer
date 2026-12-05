{{- define "prova.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}{{ .Release.Name | trunc 63 | trimSuffix "-" }}{{- else -}}{{ printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" }}{{- end -}}
{{- end -}}

{{- define "prova.labels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- define "prova.selector" -}}
app.kubernetes.io/name: {{ .root.Chart.Name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "prova.image" -}}
{{ .root.Values.image.repository }}/{{ .service }}:{{ .root.Values.image.tag | default .root.Chart.AppVersion }}
{{- end -}}

{{- define "prova.secretName" -}}
{{ .Values.existingSecret | default (printf "%s-secrets" (include "prova.fullname" .)) }}
{{- end -}}

{{- define "prova.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}{{ .Values.serviceAccount.name | default (include "prova.fullname" .) }}{{- else -}}{{ .Values.serviceAccount.name | default "default" }}{{- end -}}
{{- end -}}

{{/* Environment shared by every service. */}}
{{- define "prova.env" -}}
- name: PROVA_PUBLIC_URL
  value: {{ .Values.publicURL | quote }}
- name: PROVA_TEAM_NAME
  value: {{ .Values.teamName | quote }}
- name: PROVA_STORAGE
  value: {{ .Values.storage.type | quote }}
- name: PROVA_STORAGE_DIR
  value: /data/blobs
- name: PROVA_GCS_BUCKET
  value: {{ .Values.storage.gcs.bucket | quote }}
- name: PROVA_GCS_PREFIX
  value: {{ .Values.storage.gcs.prefix | quote }}
- name: PROVA_GCS_ENDPOINT
  value: {{ .Values.storage.gcs.endpoint | quote }}
{{- range $k, $v := .Values.config }}
- name: {{ $k }}
  value: {{ $v | quote }}
{{- end }}
{{- range $k := list "PROVA_POSTGRES_URL" "PROVA_SIGNING_KEY" "PROVA_MCP_CLIENT_SECRET" "PROVA_ADMIN_TOKEN" "PROVA_OIDC_CLIENT_SECRET" "PROVA_GITHUB_PRIVATE_KEY" "PROVA_GITHUB_WEBHOOK_SECRET" "SANCHO_TOKEN" }}
- name: {{ $k }}
  valueFrom:
    secretKeyRef:
      name: {{ include "prova.secretName" $ }}
      key: {{ $k }}
      optional: true
{{- end }}
{{- end -}}
