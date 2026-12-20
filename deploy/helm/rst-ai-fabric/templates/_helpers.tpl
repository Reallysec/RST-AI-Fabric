{{- define "fabric.name" -}}
{{- .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- end -}}

{{- define "fabric.selector" -}}
app.kubernetes.io/name: rst-ai-fabric
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "fabric.labels" -}}
{{ include "fabric.selector" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "fabric.secret" -}}
{{- .Values.existingSecret | default (include "fabric.name" .) -}}
{{- end -}}

{{- define "fabric.registry" -}}
{{- if .Values.image.registry -}}
{{- .Values.image.registry | trimSuffix "/" -}}/
{{- end -}}
{{- end -}}
