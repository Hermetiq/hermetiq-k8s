{{- define "hermetiq-core.barnOwlAlertsEnv" -}}
{{- $root := .root -}}
{{- $a := $root.Values.barnOwlAlerts -}}
{{- if $a.enabled -}}
{{- $env := dict
  "ENABLED" "true" "DEPLOYMENT" $a.deployment "SOURCE" $a.source
  "NAMESPACE" $a.namespace "NAMESPACES" (join "," $a.namespaces) "PROJECT_ID" $a.projectId
  "NATS_URL" (default $root.Values.nats.url $a.natsUrl) "REPLICAS" $a.replicas -}}
{{- if eq .role "api" -}}
{{- $_ := merge $env (dict
  "WORKER_PAUSED" $a.workerPaused "METRIC_SERIES" (int64 $a.metricSeries)
  "SLACK_WORKSPACE_ID" $a.slack.workspaceId "SLACK_APP_ID" $a.slack.appId
  "SLACK_BOT_USER_ID" $a.slack.botUserId "SLACK_CHANNEL_ID" $a.slack.channelId
  "SLACK_GUEST_POLICY" $a.slack.guestPolicy
  "SERVICE_DAILY_MICRO_USD" (int64 $a.serviceDailyMicroUsd) "PROJECT_DAILY_MICRO_USD" (int64 $a.projectDailyMicroUsd)
  "MAX_ATTEMPTS" $a.maxAttempts "AUTOMATIC_DAILY_LIMIT" $a.automaticDailyLimit
  "REQUESTED_DAILY_LIMIT" $a.requestedDailyLimit "COOLDOWN" $a.cooldown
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
{{- else }}
- name: BARN_OWL_ALERTS_SLACK_SIGNING_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ $a.slack.signingSecret.existingSecret | quote }}
      key: {{ $a.slack.signingSecret.existingSecretKey | quote }}
- name: BARN_OWL_ALERTS_SLACK_BOT_TOKEN
  valueFrom:
    secretKeyRef:
      name: {{ include "hermetiq-core.slackSecretName" $root | quote }}
      key: {{ $root.Values.slack.botToken.existingSecretKey | quote }}
{{- end -}}
{{- end -}}
{{- end -}}
