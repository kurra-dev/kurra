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
The Secret holding the secret config file, empty when there is none.
*/}}
{{- define "kurra.secretConfigName" -}}
{{- if .Values.secretConfigFile.existingSecret -}}
{{- .Values.secretConfigFile.existingSecret -}}
{{- else if .Values.secretConfigFile.values -}}
{{- include "kurra.fullname" . }}-config
{{- end -}}
{{- end -}}

{{/*
KURRA_CONFIG_FILE: the config files the pod mounts, the secret one last.
*/}}
{{- define "kurra.configFiles" -}}
{{- $files := list -}}
{{- if .Values.configFile -}}
{{- $files = append $files "/etc/kurra/config/config.yaml" -}}
{{- end -}}
{{- if include "kurra.secretConfigName" . -}}
{{- $files = append $files (printf "/etc/kurra/secret-config/%s" .Values.secretConfigFile.key) -}}
{{- end -}}
{{- join "," $files -}}
{{- end -}}

{{/*
The bundled subcharts' Service names, computed the way each subchart names
its own resources (the parent cannot call another chart's helpers with
that chart's values). The Postgres subchart is aliased `postgresql`.
*/}}
{{- define "kurra.postgresqlHost" -}}
{{- if .Values.postgresql.fullnameOverride -}}
{{- .Values.postgresql.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default "postgresql" .Values.postgresql.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "kurra.rustfsHost" -}}
{{- $base := "" -}}
{{- if .Values.rustfs.fullnameOverride -}}
{{- $base = .Values.rustfs.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default "rustfs" .Values.rustfs.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- $base = .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $base = printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- printf "%s-svc" $base -}}
{{- end -}}

{{/*
Looks up a Secret and reports what the credentials template needs to decide:
whether it exists, whether this release owns it, and its decoded data.
Returns JSON. Call with (dict "root" $ "name" <secret name>).
*/}}
{{- define "kurra.secretState" -}}
{{- $existing := lookup "v1" "Secret" .root.Release.Namespace .name -}}
{{- $data := dict -}}
{{- $owned := false -}}
{{- if $existing -}}
{{- range $k, $v := (get $existing "data" | default dict) -}}
{{- $_ := set $data $k ($v | b64dec) -}}
{{- end -}}
{{- $owned = eq (dig "metadata" "annotations" "meta.helm.sh/release-name" "" $existing) .root.Release.Name -}}
{{- end -}}
{{- dict "found" (ne (len $existing) 0) "owned" $owned "data" $data | toJson -}}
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

{{/*
spool.budgetBytes, refused unless it and spool.serveBudgetBytes together are
below the spool volume's sizeLimit (checked when sizeLimit is a whole number
of Mi or Gi): budgets at or past it let the volume fill, and Kubernetes
evicts the pod.
*/}}
{{- define "kurra.spoolBudgetBytes" -}}
{{- $budget := .Values.spool.budgetBytes | int64 -}}
{{- $serve := .Values.spool.serveBudgetBytes | int64 -}}
{{- $size := toString .Values.spool.sizeLimit -}}
{{- $limit := 0 -}}
{{- if regexMatch "^[0-9]+Gi$" $size -}}
{{- $limit = mul (trimSuffix "Gi" $size | int64) 1073741824 -}}
{{- else if regexMatch "^[0-9]+Mi$" $size -}}
{{- $limit = mul (trimSuffix "Mi" $size | int64) 1048576 -}}
{{- end -}}
{{- if le $budget 0 -}}
{{- fail "spool.budgetBytes must be a byte count greater than zero" -}}
{{- end -}}
{{- if le $serve 0 -}}
{{- fail "spool.serveBudgetBytes must be a byte count greater than zero" -}}
{{- end -}}
{{- if and (gt $limit 0) (ge (add $budget $serve) $limit) -}}
{{- fail (printf "spool.budgetBytes (%d) and spool.serveBudgetBytes (%d) together must be below spool.sizeLimit (%s)" $budget $serve $size) -}}
{{- end -}}
{{- $budget -}}
{{- end -}}

{{/*
The annotations of an ingress: annotations, with the ingress-nginx
annotation that sends every request for one path to one pod when
ingress.hashRouting is on. annotations win where they set it too.
*/}}
{{- define "kurra.ingressAnnotations" -}}
{{- $annotations := .annotations | default dict -}}
{{- if .hashRouting -}}
{{- $annotations = merge (dict) $annotations (dict "nginx.ingress.kubernetes.io/upstream-hash-by" "$request_uri") -}}
{{- end -}}
{{- with $annotations -}}
annotations:
  {{- toYaml . | nindent 2 }}
{{- end -}}
{{- end -}}
