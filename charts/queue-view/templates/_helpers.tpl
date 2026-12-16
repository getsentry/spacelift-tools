{{- define "queue-view.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "queue-view.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "queue-view.selectorLabels" -}}
app.kubernetes.io/name: {{ include "queue-view.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "queue-view.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "queue-view.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "queue-view.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "queue-view.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{/*
Datadog Agent autodiscovery: scrape /metrics with the OpenMetrics check and
rename spacelift_queue_<name> to <namespace>.queue.<name>.
*/}}
{{- define "queue-view.datadogChecks" -}}
{{- $names := list "runs" "oldest_run_age_seconds" "unlisted_runs" "pool_pending_runs" "pool_workers_busy" "pool_workers" "lock_waiting_runs" "lock_oldest_run_age_seconds" "snapshot_age_seconds" "last_refresh_success" -}}
{{- $metrics := list -}}
{{- range $names -}}
{{- $metrics = append $metrics (dict (printf "spacelift_queue_%s" .) (printf "queue.%s" .)) -}}
{{- end -}}
{{- $instance := dict "openmetrics_endpoint" "http://%%host%%:8080/metrics" "namespace" .Values.datadog.namespace "metrics" $metrics -}}
{{- with .Values.datadog.tags }}{{ $_ := set $instance "tags" . }}{{ end -}}
{{- dict "openmetrics" (dict "init_config" (dict) "instances" (list $instance)) | toJson -}}
{{- end }}
