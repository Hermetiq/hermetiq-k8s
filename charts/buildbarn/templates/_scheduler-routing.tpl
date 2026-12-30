{{/* Shared routing fields; keep the inline form when hot reload is disabled. */}}
{{- define "buildbarn.schedulerRouting" -}}
  actionRouter: {
    {{- if include "buildbarn.persistentWorkersEnabled" . }}
    {{- $pools := include "buildbarn.persistentWorkerPools" . | fromJsonArray }}
    {{- /* Bazel adds persistentWorkerKey, a hash of the tool, to the platform
         of exactly those actions that can use a persistent worker. Only these
         go to a persistent worker pool: the one persistentWorkers.pools lists
         for the rest of their platform, else pool=persistent-workers. As for
         any other platform, the queue with the longest matching instance name
         prefix then gets the action: a tenant's private pool if it has one,
         the shared pool otherwise.
         persistentWorkerProtocol is what targets that need
         the JSON protocol set with Bazel 9 and earlier. It ends up on all of
         their actions, and no other pool announces it. */}}
    platformPropertyPresence: {
      platformPropertyNames: ['persistentWorkerKey', 'persistentWorkerProtocol'],
      {{- if $pools }}
      presentActionRouter: {
        demultiplexing: {
          // No pool can announce these two, so compare the other properties.
          platformKeyExtractor: {
            stripping: {
              propertyNames: ['persistentWorkerKey', 'persistentWorkerProtocol'],
              base: { action: {} },
            },
          },
          backends: [
            {{- range $pools }}
            {
              instanceNamePrefix: {{ .instanceNamePrefix | default "" | quote }},
              platform: {
                {{ include "buildbarn.platformProperties" .platform | indent 16 | trim }}
              },
              actionRouter: {
                {{ include "buildbarn.persistentWorkerPoolRouter" (dict "root" $ "pool" .pool) | indent 16 | trim }}
              },
            },
            {{- end }}
          ],
          defaultActionRouter: {
            {{ include "buildbarn.persistentWorkerPoolRouter" (dict "root" . "pool" "persistent-workers") | indent 12 | trim }}
          },
        },
      },
      {{- else }}
      presentActionRouter: {
        {{ include "buildbarn.persistentWorkerPoolRouter" (dict "root" . "pool" "persistent-workers") | indent 8 | trim }}
      },
      {{- end }}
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
      {{- if and (include "buildbarn.sizeClassAnalysisEnabled" $) (gt (len (default (list) .sizeClasses)) 1) }}
      {{- $maximum := include "buildbarn.schedulerBackgroundLearningSetting" (dict "root" $ "queue" . "name" "maximumQueuedBackgroundLearningOperations" "default" 0) | int64 }}
      {{- if gt $maximum 0 }}
      // After an action succeeds on the largest size class, the analyzer may run
      // it again on a smaller one to learn whether it fits there.
      maximumQueuedBackgroundLearningOperations: {{ $maximum }},
      backgroundLearningOperationPriority: {{ include "buildbarn.schedulerBackgroundLearningSetting" (dict "root" $ "queue" . "name" "backgroundLearningOperationPriority" "default" 0) }},
      {{- end }}
      {{- end }}
      {{- if include "buildbarn.isPersistentWorkerQueue" (dict "root" $ "platform" .platform) }}
      // Let slots keep using the same tool while actions are queued.
      workerInvocationStickinessLimits: ['300s'],
      {{- end }}
    },
    {{- end }}
  ],
  {{- end }}
{{- end -}}

{{/* Send actions to one persistent worker pool.
     Call with (dict "root" $ "pool" <value of the pool property>). */}}
{{- define "buildbarn.persistentWorkerPoolRouter" -}}
simple: {
  platformKeyExtractor: { static: { properties: [{ name: 'pool', value: '{{ .pool }}' }] } },
  // Prefer a pod that already runs the tool for this tenant.
  invocationKeyExtractors: [
    { platformPropertyName: 'persistentWorkerKey' },
    { correlatedInvocationsId: {} },
    { toolInvocationId: {} },
  ],
  {{ include "buildbarn.schedulerSizeClassAnalyzer" .root | indent 2 | trim }}
},
{{- end -}}

{{/* "true" when a predeclared queue's platform is that of a persistent worker
     pool: the shared one, or one of persistentWorkers.pools. */}}
{{- define "buildbarn.isPersistentWorkerQueue" -}}
{{- if include "buildbarn.persistentWorkersEnabled" .root -}}
{{- $names := list "persistent-workers" -}}
{{- range include "buildbarn.persistentWorkerPools" .root | fromJsonArray -}}
{{- $names = append $names .pool -}}
{{- end -}}
{{- $platform := default (list) .platform -}}
{{- if eq (len $platform) 1 -}}
{{- with first $platform -}}
{{- if and (eq .name "pool") (has .value $names) -}}true{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
One background learning setting of a predeclared queue: the queue's own value,
else scheduler.sizeClassAnalysis's, else the chart default. The last step is
for `helm upgrade --reuse-values` from a chart that did not have the setting:
that keeps the previous chart's defaults, so there is no value at all, and
background learning stays off as it was before the upgrade.
Call with (dict "root" $ "queue" <entry> "name" <setting> "default" <number>).
*/}}
{{- define "buildbarn.schedulerBackgroundLearningSetting" -}}
{{- $value := index .root.Values.scheduler.sizeClassAnalysis .name -}}
{{- if kindIs "invalid" $value -}}{{- $value = .default -}}{{- end -}}
{{- $own := index .queue .name -}}
{{- if not (kindIs "invalid" $own) -}}{{- $value = $own -}}{{- end -}}
{{- int64 $value -}}
{{- end -}}

{{/*
Fail unless the value is a whole number that an int32 scheduler field accepts.
A string or a fraction would otherwise be turned into a number silently.
Call with (dict "name" <values path> "value" <value> "minimum" <lowest allowed>).
*/}}
{{- define "buildbarn.validateInt32" -}}
{{- if not (or (kindIs "float64" .value) (kindIs "int64" .value) (kindIs "int" .value)) -}}
{{- fail (printf "%s must be a whole number, but is %s" .name (toJson .value)) -}}
{{- end -}}
{{- if or (ne (float64 (int64 .value)) (float64 .value)) (lt (int64 .value) (int64 .minimum)) (gt (int64 .value) 2147483647) -}}
{{- fail (printf "%s must be a whole number from %d to 2147483647, but is %s" .name (int64 .minimum) (toJson .value)) -}}
{{- end -}}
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
