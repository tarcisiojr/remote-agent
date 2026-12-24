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

{{- /* A imagem sem a etiqueta e o digest. */ -}}
{{- define "ra.repository" -}}
{{ regexReplaceAll "(:[^:/@]+)?(@.*)?$" . "" }}
{{- end }}

{{- /* O repositório de uma imagem que precisa vir por digest. Uso: dict "name" "image". */ -}}
{{- define "ra.pinnedRepository" -}}
{{- if not (regexMatch "@sha256:[0-9a-f]{64}$" (.image | default "")) }}
{{- fail (printf "imageSignatures exige %s por digest: %q seria recusada pelo cluster" .name (.image | default "")) }}
{{- end }}
{{- include "ra.repository" .image }}
{{- end }}

{{- /* CEL: as imagens de um pod, ou do modelo de pod, na variável indicada. */ -}}
{{- define "ra.podImages" -}}
[{{ . }}.kind == 'Pod' ? {{ . }}.spec : {{ . }}.spec.template.spec].map(s,
        s.containers.map(c, c.?image.orValue('')) + s.?initContainers.orValue([]).map(c, c.?image.orValue(''))
        + s.?ephemeralContainers.orValue([]).map(c, c.?image.orValue(''))
        + s.?volumes.orValue([]).filter(v, has(v.image)).map(v, v.image.?reference.orValue('')))
{{- end }}

{{- /* Onde ficam a ativa e a reserva. Uso: dict "root" . "app" "controlplane". */ -}}
{{- define "ra.spread" -}}
{{- if .root.Values.highAvailability.enabled -}}
topologySpreadConstraints:
  - maxSkew: 1
    topologyKey: kubernetes.io/hostname
    {{- if .root.Values.highAvailability.distinctNodes }}
    whenUnsatisfiable: DoNotSchedule
    minDomains: 2 # sem isto, com um nó só, as duas caberiam nele
    {{- else }}
    whenUnsatisfiable: ScheduleAnyway
    {{- end }}
    labelSelector: { matchLabels: { app: {{ .app }} } }
    matchLabelKeys: [pod-template-hash]
# Num nó que caiu, a réplica é refeita em outro depois de 1 minuto, e não de 5.
tolerations:
  - { key: node.kubernetes.io/not-ready, operator: Exists, effect: NoExecute, tolerationSeconds: 60 }
  - { key: node.kubernetes.io/unreachable, operator: Exists, effect: NoExecute, tolerationSeconds: 60 }
{{- end }}
{{- end }}
