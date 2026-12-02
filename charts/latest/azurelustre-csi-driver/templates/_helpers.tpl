{{/* vim: set filetype=mustache: */}}

{{/* Expand the name of the chart.*/}}
{{- define "azurelustre.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "azurelustre.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* The chart major, not appVersion or an overridden image tag, controls extension upgrades. */}}
{{- define "azurelustre.checkPostV0Upgrade" -}}
{{- $oldChart := dig "metadata" "labels" "helm.sh/chart" "" .installed -}}
{{- $version := trimPrefix (printf "%s-" .chart.Name) $oldChart -}}
{{- if not (and (ne $oldChart $version) (regexMatch "^[1-9][0-9]*\\.[0-9]+\\.[0-9]+([-_+][0-9A-Za-z._+-]+)?$" $version)) -}}
{{- fail (printf "Cannot upgrade Azure Lustre CSI from %s to chart %s in place. Keep the old driver running, finish unmounting and follow the clean driver migration in docs/upgrade-csi-driver.md." ($oldChart | default "an unknown or legacy installation") .chart.Version) -}}
{{- end -}}
{{- end -}}

{{/*
Common selectors.
*/}}
{{- define "azurelustre.selectorLabels" -}}
app.kubernetes.io/name: {{ template "azurelustre.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
Common labels.
*/}}
{{- define "azurelustre.labels" -}}
{{- include "azurelustre.selectorLabels" . }}
app.kubernetes.io/part-of: {{ template "azurelustre.name" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
helm.sh/chart: {{ template "azurelustre.chart" . }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Full entity names.
*/}}
{{- define "azurelustre.fullname" -}}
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

{{/*
Create the pre-delete guard resource name after adding its suffix.
*/}}
{{- define "azurelustre.preDeleteGuardName" -}}
{{- printf "%s-predelete-guard" (include "azurelustre.fullname" . | trunc 47 | trimSuffix "-") -}}
{{- end -}}

{{- define "azurelustre.serviceAccountNameController" -}}
csi-azurelustre-controller-sa
{{- end -}}

{{- define "azurelustre.serviceAccountNameNode" -}}
csi-azurelustre-node-sa
{{- end -}}

{{/*
Keep the configured identity authoritative while accepting matching legacy flags.
*/}}
{{- define "azurelustre.driverArgs" -}}
{{- $name := required "csidriver.name must be set" .name -}}
{{- $message := printf "drivername in %s must match csidriver.name; configure identity through csidriver.name" .source -}}
{{- $needsValue := false -}}
{{- range .args -}}
  {{- $arg := toString . -}}
  {{- if $needsValue -}}
    {{- if ne $arg $name -}}{{ fail $message }}{{- end -}}
    {{- $needsValue = false -}}
  {{- else if or (eq $arg "--drivername") (eq $arg "-drivername") -}}
    {{- $needsValue = true -}}
  {{- else if or (hasPrefix "--drivername=" $arg) (hasPrefix "-drivername=" $arg) -}}
    {{- if ne (regexReplaceAll "^--?drivername=" $arg "") $name -}}{{ fail $message }}{{- end -}}
  {{- end -}}
{{- end -}}
{{- if $needsValue -}}{{ fail $message }}{{- end }}
- {{ printf "--drivername=%s" $name | quote }}
{{- range .args }}
- {{ . | quote }}
{{- end }}
{{- end -}}

{{/*
Image pull secrets.
*/}}
{{- define "azurelustre.imagePullSecrets" -}}
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
  {{- range . }}
  - name: {{ . }}
  {{- end }}
{{- end }}
{{- end -}}
