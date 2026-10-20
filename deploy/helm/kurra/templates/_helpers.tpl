{{/*
Standard chart-name/labels helpers — the usual `helm create` shape,
nothing kurra-specific here.
*/}}

{{- define "kurra.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Full name, used as the base for most resource names. Truncated to 63
chars since some Kubernetes name fields are limited to that (by the
DNS naming spec).
*/}}
{{- define "kurra.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "kurra.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels, applied to every chart-managed resource.
*/}}
{{- define "kurra.labels" -}}
helm.sh/chart: {{ include "kurra.chart" . }}
{{ include "kurra.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/*
Selector labels — kept separate from kurra.labels since these must
never change across an upgrade (Deployment.spec.selector is immutable).
*/}}
{{- define "kurra.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kurra.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
ServiceAccount name — either the explicit override, or the chart's own
fullname when serviceAccount.create is true, or "default" when it's
false and no name is given.
*/}}
{{- define "kurra.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "kurra.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Name of the Secret the Deployment's envFrom references — either the
existing, externally-managed one, or the one templates/secret.yaml
creates from values.
*/}}
{{- define "kurra.secretName" -}}
{{- default (include "kurra.fullname" .) .Values.secrets.existingSecret -}}
{{- end -}}

{{/*
Resolved image reference: repository:tag, where an empty tag falls back
to the chart's own appVersion (see values.yaml's image.tag comment).
A non-empty image.digest is appended (repository:tag@sha256:...).
*/}}
{{- define "kurra.image" -}}
{{- $tag := .Values.image.tag | default .Chart.AppVersion -}}
{{- if .Values.image.digest -}}
{{- printf "%s:%s@%s" .Values.image.repository $tag .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%s" .Values.image.repository $tag -}}
{{- end -}}
{{- end -}}
