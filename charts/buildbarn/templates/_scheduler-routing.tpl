{{/* Shared routing fields; keep the inline form when hot reload is disabled. */}}
{{- define "buildbarn.schedulerRouting" -}}
  actionRouter: {
    {{- if include "buildbarn.persistentWorkersEnabled" . }}
    {{- /* Bazel adds persistentWorkerKey, a hash of the tool, to the platform
         of exactly those actions that can use a persistent worker. Only these
         go to pool=persistent-workers. As for any other platform, the queue
         with the longest matching instance name prefix then gets the action: a
         tenant's private pool if it has one, the shared pool otherwise.
         persistentWorkerProtocol is what targets that need
         the JSON protocol set with Bazel 9 and earlier. It ends up on all of
         their actions, and no other pool announces it. */}}
    platformPropertyPresence: {
      platformPropertyNames: ['persistentWorkerKey', 'persistentWorkerProtocol'],
      presentActionRouter: {
        simple: {
          platformKeyExtractor: { static: { properties: [{ name: 'pool', value: 'persistent-workers' }] } },
          // Prefer a pod that already runs the tool for this tenant.
          invocationKeyExtractors: [
            { platformPropertyName: 'persistentWorkerKey' },
            { correlatedInvocationsId: {} },
            { toolInvocationId: {} },
          ],
          {{ include "buildbarn.schedulerSizeClassAnalyzer" . | indent 10 | trim }}
        },
      },
      // Every other action: scheduler.actionRouter, unchanged.
      absentActionRouter: {
        {{ include "buildbarn.schedulerActionRouter" . | indent 4 | trim }}
      },
    },
    {{- else }}
    {{- include "buildbarn.schedulerActionRouter" . }}
    {{- end }}
  },
  {{- if or (include "buildbarn.schedulerReloadInterval" .) .Values.scheduler.predeclaredPlatformQueues }}
  predeclaredPlatformQueues: [
    {{- range .Values.scheduler.predeclaredPlatformQueues }}
    {
      {{- if .instanceNamePrefix }}
      instanceNamePrefix: {{ .instanceNamePrefix | quote }},
      {{- end }}
      platform: { properties: {{ .platform | toJson }} },
      sizeClasses: {{ .sizeClasses | toJson }},
      {{- if and (include "buildbarn.persistentWorkersEnabled" $) (eq (toJson .platform) (toJson (list (dict "name" "pool" "value" "persistent-workers")))) }}
      // Let slots keep using the same tool while actions are queued.
      workerInvocationStickinessLimits: ['300s'],
      {{- end }}
    },
    {{- end }}
  ],
  {{- end }}
{{- end -}}

{{/* The router that scheduler.actionRouter describes. */}}
{{- define "buildbarn.schedulerActionRouter" -}}
    {{- if eq .Values.scheduler.actionRouter.mode "simple" }}
    simple: {
      platformKeyExtractor: { action: {} },
      {{ include "buildbarn.schedulerRouterTail" . | indent 6 | trim }}
    },
    {{- else if eq .Values.scheduler.actionRouter.mode "demultiplexing" }}
    {{- /* A catch-all. Platform matching has no fallback of its own — the queue
         key is the marshalled platform compared by exact string equality — so
         the only way to serve an action whose platform matches no pool is to
         route the leftovers to a router that REWRITES their platform onto one
         that does exist. Both halves are required: a defaultActionRouter that
         keeps the `action` extractor matches the leftovers exactly as before
         and still finds no pool. */}}
    demultiplexing: {
      platformKeyExtractor: { action: {} },
      backends: [
        {{- range .Values.scheduler.actionRouter.backends }}
        {
          instanceNamePrefix: {{ .instanceNamePrefix | default "" | quote }},
          platform: {
            {{ include "buildbarn.platformProperties" .platform.properties | indent 12 | trim }}
          },
          actionRouter: {
            simple: {
              platformKeyExtractor: { action: {} },
              {{ include "buildbarn.schedulerRouterTail" $ | indent 14 | trim }}
            },
          },
        },
        {{- end }}
      ],
      defaultActionRouter: {
        simple: {
          platformKeyExtractor: {
            static: {
              {{ include "buildbarn.platformProperties" .Values.scheduler.actionRouter.catchAll.platform.properties | indent 14 | trim }}
            },
          },
          {{ include "buildbarn.schedulerRouterTail" . | indent 10 | trim }}
        },
      },
    },
    {{- else if eq .Values.scheduler.actionRouter.mode "custom" }}
{{ required "scheduler.actionRouter.custom is required when mode=custom" .Values.scheduler.actionRouter.custom | nindent 4 }}
    {{- else }}
    {{- fail "scheduler.actionRouter.mode must be one of simple, demultiplexing, custom" }}
    {{- end }}
{{- end -}}
