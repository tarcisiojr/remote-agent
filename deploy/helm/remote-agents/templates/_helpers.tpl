{{- define "ra.podSecurity" -}}
securityContext:
  runAsNonRoot: true
  seccompProfile: { type: RuntimeDefault }
{{- with .Values.images.pullSecret }}
imagePullSecrets: [{ name: {{ . }} }]
{{- end }}
{{- end }}

{{- define "ra.containerSecurity" -}}
imagePullPolicy: {{ .Values.images.pullPolicy }}
securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities: { drop: [ALL] }
resources: {{- toYaml .Values.resources | nindent 2 }}
{{- end }}

{{- /* Vazio desliga a verificação das imagens, que lê do registry do cluster. */ -}}
{{- define "ra.scan" -}}
{{ if and .Values.registry.enabled .Values.images.scanner }}true{{ end }}
{{- end }}

{{- define "ra.secretEnv" -}}
- name: {{ .name }}
  valueFrom: { secretKeyRef: { name: {{ .secret }}, key: {{ .key | default .name }}{{ if .optional }}, optional: true{{ end }} } }
{{- end }}

{{- define "ra.secret" -}}
{{ required "existingSecret é obrigatório" .Values.existingSecret }}
{{- end }}

{{- /* Registros e métricas. Uso: dict "root" . "prefix" "RELAY". */ -}}
{{- define "ra.observabilityEnv" -}}
- { name: LOG_FORMAT, value: {{ .root.Values.logs.format | quote }} }
- { name: LOG_LEVEL, value: {{ .root.Values.logs.level | quote }} }
{{- if .root.Values.metrics.enabled }}
- name: POD_IP
  valueFrom: { fieldRef: { fieldPath: status.podIP } }
- { name: {{ .prefix }}_METRICS_ADDR, value: "[$(POD_IP)]:{{ .root.Values.metrics.port }}" }
{{- with .root.Values.metrics.tokenKey }}
{{ include "ra.secretEnv" (dict "name" "METRICS_TOKEN" "key" . "secret" (include "ra.secret" $.root)) }}
{{- end }}
{{- end }}
{{- end }}
