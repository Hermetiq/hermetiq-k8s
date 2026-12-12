{{- define "hermetiq-core.barnOwlAlertsEnv" -}}
{{- $root := .root -}}
{{- $a := $root.Values.barnOwlAlerts -}}
{{- if $a.enabled -}}
{{- if not (has .role (list "api" "publisher")) -}}
{{- fail (printf "unsupported barnOwlAlerts role %q" .role) -}}
{{- end -}}
{{- $env := dict
  "ENABLED" "true" "DEPLOYMENT" $a.deployment "SOURCE" $a.source
  "NAMESPACE" $a.namespace "NAMESPACES" (join "," ($a.namespaces | default list)) "PROJECT_ID" $a.projectId
  "NATS_URL" (default $root.Values.nats.url $a.natsUrl) "REPLICAS" (int64 $a.replicas) -}}
{{- if eq .role "api" -}}
{{- $_ := merge $env (dict
  "WORKER_PAUSED" $a.workerPaused "METRIC_SERIES" (int64 $a.metricSeries)
  "SLACK_WORKSPACE_ID" $a.slack.workspaceId "SLACK_APP_ID" $a.slack.appId
  "SLACK_BOT_USER_ID" $a.slack.botUserId "SLACK_CHANNEL_ID" $a.slack.channelId
  "SLACK_GUEST_POLICY" $a.slack.guestPolicy
  "SERVICE_DAILY_MICRO_USD" (int64 $a.serviceDailyMicroUsd) "PROJECT_DAILY_MICRO_USD" (int64 $a.projectDailyMicroUsd)
  "MAX_ATTEMPTS" (int64 $a.maxAttempts) "AUTOMATIC_DAILY_LIMIT" (int64 $a.automaticDailyLimit)
  "REQUESTED_DAILY_LIMIT" (int64 $a.requestedDailyLimit) "COOLDOWN" $a.cooldown
  "MAX_AGE" $a.maxAge "EXECUTION_TIMEOUT" $a.executionTimeout) -}}
{{- end -}}
{{- range $key, $value := $env }}
- name: BARN_OWL_ALERTS_{{ $key }}
  value: {{ $value | toString | quote }}
{{- end }}
{{- if eq .role "publisher" }}
- name: BARN_OWL_ALERTS_RECEIVER_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ $a.receiverToken.existingSecret | quote }}
      key: {{ $a.receiverToken.existingSecretKey | quote }}
{{- else if eq .role "api" }}
{{- $botToken := default (dict) $a.slack.botToken }}
{{- $hasDedicatedBot := ne (default "" $botToken.existingSecret) "" }}
- name: BARN_OWL_ALERTS_SLACK_SIGNING_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ $a.slack.signingSecret.existingSecret | quote }}
      key: {{ $a.slack.signingSecret.existingSecretKey | quote }}
- name: BARN_OWL_ALERTS_SLACK_BOT_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ ternary $botToken.existingSecret (include "hermetiq-core.slackSecretName" $root) $hasDedicatedBot | quote }}
      key: {{ ternary $botToken.existingSecretKey $root.Values.slack.botToken.existingSecretKey $hasDedicatedBot | quote }}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "hermetiq-core.barnOwlAlertsPublisherChecksum" -}}
{{- $a := .Values.barnOwlAlerts -}}
{{- dict
  "deployment" $a.deployment
  "source" $a.source
  "namespace" $a.namespace
  "namespaces" ($a.namespaces | default list)
  "projectId" $a.projectId
  "natsUrl" (default .Values.nats.url $a.natsUrl)
  "replicas" (int64 $a.replicas)
  "receiverToken" $a.receiverToken
  "rolloutChecksum" $a.rolloutChecksum
  | toJson | sha256sum -}}
{{- end -}}

{{- define "hermetiq-core.barnOwlAlertsApiChecksum" -}}
{{- $a := .Values.barnOwlAlerts -}}
{{- $botToken := default (dict) $a.slack.botToken -}}
{{- $hasDedicatedBot := ne (default "" $botToken.existingSecret) "" -}}
{{- dict
  "config" (omit $a "receiverToken" "ingressFrom")
  "natsUrl" (default .Values.nats.url $a.natsUrl)
  "botSecret" (ternary $botToken.existingSecret (include "hermetiq-core.slackSecretName" .) $hasDedicatedBot)
  "botKey" (ternary $botToken.existingSecretKey .Values.slack.botToken.existingSecretKey $hasDedicatedBot)
  | toJson | sha256sum -}}
{{- end -}}
