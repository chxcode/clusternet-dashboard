{{- define "clusternet-dashboard.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "clusternet-dashboard.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := include "clusternet-dashboard.name" . -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "clusternet-dashboard.labels" -}}
app.kubernetes.io/name: {{ include "clusternet-dashboard.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "clusternet-dashboard.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "clusternet-dashboard.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- required "serviceAccount.name is required when serviceAccount.create=false" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "clusternet-dashboard.basePath" -}}
{{- $path := default .Values.ingress.path .Values.env.basePath -}}
{{- if or (not $path) (eq $path "/") -}}
{{- "/" -}}
{{- else -}}
{{- printf "/%s" (trimAll "/" $path) -}}
{{- end -}}
{{- end -}}

{{/* The Secret that holds the login account, or nothing without a login. */}}
{{- define "clusternet-dashboard.loginSecret" -}}
{{- $username := toString .Values.auth.username -}}
{{- $password := toString .Values.auth.password -}}
{{- if .Values.auth.existingSecret -}}
{{- if or $username $password -}}
{{- fail "set either auth.existingSecret, or auth.username and auth.password" -}}
{{- end -}}
{{- .Values.auth.existingSecret -}}
{{- else if or $username $password -}}
{{- if not (and $username $password) -}}
{{- fail "auth.username and auth.password must be set together" -}}
{{- end -}}
{{- if lt (len (regexFindAll "(?s)." $password -1)) 8 -}}
{{- fail "auth.password must have at least 8 characters" -}}
{{- end -}}
{{- printf "%s-login" (include "clusternet-dashboard.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
The Service type. Auto opens a NodePort where no Ingress leads to the
dashboard. Helm sees the IngressClasses of the cluster on install and upgrade
only: an offline rendering of an enabled Ingress keeps ClusterIP.
*/}}
{{- define "clusternet-dashboard.serviceType" -}}
{{- $type := toString .Values.service.type -}}
{{- if ne (lower $type) "auto" -}}
{{- $type -}}
{{- else -}}
{{- $routed := .Values.ingress.enabled -}}
{{- if $routed -}}
{{- $classes := lookup "networking.k8s.io/v1" "IngressClass" "" "" -}}
{{- if hasKey $classes "items" -}}
{{- $wanted := .Values.ingress.ingressClassName -}}
{{- $routed = false -}}
{{- range $classes.items -}}
{{- if or (not $wanted) (eq .metadata.name $wanted) -}}
{{- $routed = true -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if $routed -}}
{{- "ClusterIP" -}}
{{- else -}}
{{- if not (include "clusternet-dashboard.loginSecret" .) -}}
{{- fail "service.type=Auto opens the dashboard on a port of every node: set auth.username and auth.password, or choose service.type yourself" -}}
{{- end -}}
{{- "NodePort" -}}
{{- end -}}
{{- end -}}
{{- end -}}
