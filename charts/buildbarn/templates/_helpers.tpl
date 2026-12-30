{{- define "buildbarn.namespace" -}}
{{- default .Release.Namespace .Values.namespaceOverride -}}
{{- end -}}

{{- define "buildbarn.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "buildbarn.labels" -}}
{{- $commonLabels := omit (default dict .Values.commonLabels) "helm.sh/chart" "app.kubernetes.io/name" "app.kubernetes.io/instance" "app.kubernetes.io/version" "app.kubernetes.io/managed-by" "app.kubernetes.io/part-of" "app.kubernetes.io/component" "hermetiq.com/worker-pool" -}}
{{- $standardLabels := default (dict) .Values.standardLabels -}}
helm.sh/chart: {{ include "buildbarn.chart" . }}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- if $standardLabels.appVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: buildbarn{{ if $commonLabels }}
{{ include "buildbarn.tplvalues.render" (dict "value" $commonLabels "context" .) }}{{ end }}
{{- end -}}

{{- define "buildbarn.componentLabel" -}}
app.kubernetes.io/component: {{ required "component is required" .component | quote }}
{{- end -}}

{{/* Stable identity labels for chart-managed Pods. Deliberately excludes
     helm.sh/chart and app.kubernetes.io/version so a chart-only release does
     not roll every workload. Legacy selector/metrics labels are rendered
     separately and cannot be overridden through podLabels. */}}
{{- define "buildbarn.podLabels" -}}
{{- $root := required "root is required" .root -}}
{{- $component := required "component is required" .component -}}
{{- $podLabels := omit (default dict $root.Values.podLabels) "app" "instance" "kubernetes_service" "helm.sh/chart" "app.kubernetes.io/name" "app.kubernetes.io/instance" "app.kubernetes.io/version" "app.kubernetes.io/component" "app.kubernetes.io/part-of" "app.kubernetes.io/managed-by" "hermetiq.com/worker-pool" -}}
app.kubernetes.io/name: {{ $root.Chart.Name }}
app.kubernetes.io/instance: {{ $root.Release.Name }}
app.kubernetes.io/component: {{ $component | quote }}
app.kubernetes.io/managed-by: {{ $root.Release.Service }}
app.kubernetes.io/part-of: buildbarn{{ if $podLabels }}
{{ include "buildbarn.tplvalues.render" (dict "value" $podLabels "context" $root) }}{{ end }}
{{- end -}}

{{- define "buildbarn.preferredPodAntiAffinity" -}}
{{- $app := required "app is required" .app -}}
affinity:
  podAntiAffinity:
    preferredDuringSchedulingIgnoredDuringExecution:
      - weight: 100
        podAffinityTerm:
          labelSelector:
            matchLabels:
              app: {{ $app }}
          topologyKey: kubernetes.io/hostname
{{- end -}}

{{- define "buildbarn.requiredPodAntiAffinity" -}}
{{- $app := required "app is required" .app -}}
affinity:
  podAntiAffinity:
    requiredDuringSchedulingIgnoredDuringExecution:
      - labelSelector:
          matchLabels:
            app: {{ $app }}
        topologyKey: kubernetes.io/hostname
{{- end -}}

{{- define "buildbarn.tplvalues.render" -}}
{{- $value := .value -}}
{{- $context := .context -}}
{{- if kindIs "string" $value -}}
{{- tpl $value $context -}}
{{- else -}}
{{- tpl (toYaml $value) $context -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.commonAnnotations" -}}
{{- with .Values.commonAnnotations }}
{{- include "buildbarn.tplvalues.render" (dict "value" . "context" $) }}
{{- end -}}
{{- end -}}

{{/*
Pod template annotations for one workload: commonAnnotations, then
podAnnotations, then the workload's own podAnnotations. A later source wins
on a shared key. Renders nothing when all three are empty.
Call with (dict "root" $ "workload" .Values.<workload>).
*/}}
{{- define "buildbarn.podAnnotations" -}}
{{- $root := required "root is required" .root -}}
{{- $workload := required "workload is required" .workload -}}
{{- $annotations := dict -}}
{{- range $source := list $root.Values.commonAnnotations $root.Values.podAnnotations $workload.podAnnotations }}
{{- range $key, $value := $source }}
{{- $_ := set $annotations $key $value }}
{{- end }}
{{- end }}
{{- with $annotations }}
{{- include "buildbarn.tplvalues.render" (dict "value" . "context" $root) }}
{{- end }}
{{- end -}}

{{- define "buildbarn.rewriteImageRepository" -}}
{{- $repo := .repository -}}
{{- $registry := trimSuffix "/" (default "" .registry) -}}
{{- if $registry -}}
{{- $parts := splitList "/" $repo -}}
{{- if gt (len $parts) 1 -}}
{{- printf "%s/%s" $registry (join "/" (rest $parts)) -}}
{{- else -}}
{{- printf "%s/%s" $registry $repo -}}
{{- end -}}
{{- else -}}
{{- $repo -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.image" -}}
{{- $root := required "root is required" .root -}}
{{- $global := default (dict) $root.Values.global -}}
{{- $repo := required (printf "%s.repository is required" .name) .repository -}}
{{- $tag := required (printf "%s.tag is required" .name) .tag -}}
{{- $repo = include "buildbarn.rewriteImageRepository" (dict "repository" $repo "registry" $global.imageRegistry) -}}
{{- $image := printf "%s:%s" $repo $tag -}}
{{- with .digest -}}
{{- printf "%s@%s" $image (trimPrefix "@" .) -}}
{{- else -}}
{{- $image -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.imageString" -}}
{{- $root := required "root is required" .root -}}
{{- $global := default (dict) $root.Values.global -}}
{{- $image := required (printf "%s.image is required" .name) .image -}}
{{- include "buildbarn.rewriteImageRepository" (dict "repository" $image "registry" $global.imageRegistry) -}}
{{- end -}}

{{- define "buildbarn.fullDeployment" -}}
{{- if eq (default "full" .Values.deploymentMode) "full" -}}true{{- end -}}
{{- end -}}

{{- define "buildbarn.storageName" -}}{{ default "storage" .Values.storage.name }}{{- end -}}

{{/* True unless storage.enabled is explicitly false. `helm upgrade
     --reuse-values` replaces this chart's defaults with the previous release's
     values, so a release from before storage.enabled existed arrives without
     the key; reading that as false would delete the storage StatefulSet. */}}
{{- define "buildbarn.manageStorage" -}}
{{- if ne (toString .Values.storage.enabled) "false" -}}true{{- end -}}
{{- end -}}

{{- define "buildbarn.configName" -}}
{{- if include "buildbarn.fullDeployment" . -}}buildbarn-config
{{- else -}}{{ include "buildbarn.storageName" . }}-config{{- end -}}
{{- end -}}
{{- define "buildbarn.workerConfigName" -}}buildbarn-worker-config{{- end -}}

{{/* "true" when the scheduler routes to persistent worker pools. `helm upgrade
     --reuse-values` from a chart without persistentWorkers leaves it unset. */}}
{{- define "buildbarn.persistentWorkersEnabled" -}}
{{- if and (include "buildbarn.fullDeployment" .) (default (dict) .Values.persistentWorkers).enabled -}}true{{- end -}}
{{- end -}}

{{/* persistentWorkers.pools as JSON, "[]" when persistent workers are off.
     `helm upgrade --reuse-values` from a chart without pools leaves it unset. */}}
{{- define "buildbarn.persistentWorkerPools" -}}
{{- $pools := list -}}
{{- if include "buildbarn.persistentWorkersEnabled" . -}}
{{- $pools = default (list) .Values.persistentWorkers.pools -}}
{{- end -}}
{{- toJson $pools -}}
{{- end -}}

{{/* "true" when images.scheduler is Hermetiq's v1.2.0-beta.1. It is the only
     public release that has the persistent worker router but not the
     `stripping` platform key extractor that persistentWorkers.pools needs. */}}
{{- define "buildbarn.schedulerWithoutPlatformStripping" -}}
{{- $image := .Values.images.scheduler -}}
{{- $digest := trimPrefix "@" (default "" $image.digest) -}}
{{- if $digest -}}
{{- if eq $digest "sha256:73189649ed2daccda8a9f9817bbc215b601f5edba4e99b46dde68846b84655bd" -}}true{{- end -}}
{{- else if eq (toString $image.tag) "v1.2.0-beta.1" -}}true{{- end -}}
{{- end -}}

{{/* storage.sharding.extraConfig maps a component (frontend, scheduler,
     worker, browser, remoteAsset, portal) to extra fields merged into that
     component's client sharding blocks, for images built with sharding fields
     stock Buildbarn does not have. A component without an entry, or with an
     empty one, reads the plain common.libsonnet.
     `helm upgrade --reuse-values` can arrive without storage.sharding. */}}
{{- define "buildbarn.shardingExtraFor" -}}
{{- if include "buildbarn.fullDeployment" .root -}}
{{- $extra := default (dict) (index (default (dict) .root.Values.storage.sharding) "extraConfig") -}}
{{- if index $extra .component -}}true{{- end -}}
{{- end -}}
{{- end -}}
{{- define "buildbarn.shardingExtraEnabled" -}}
{{- $root := . -}}
{{- range $component := list "frontend" "scheduler" "worker" "browser" "remoteAsset" "portal" -}}
{{- if include "buildbarn.shardingExtraFor" (dict "root" $root "component" $component) -}}true{{- end -}}
{{- end -}}
{{- end -}}
{{/* storage.replication: two copies of every item on two storage shards.
     `helm upgrade --reuse-values` can arrive without the key. */}}
{{- define "buildbarn.replicationEnabled" -}}
{{- $enabled := (default (dict) .Values.storage.replication).enabled -}}
{{- if ne (toString $enabled) "auto" -}}
{{- if $enabled -}}true{{- end -}}
{{- else if not (include "buildbarn.replicationAutoOff" .) -}}true{{- end -}}
{{- end -}}
{{/* The reason "auto" leaves storage.replication off, or nothing. */}}
{{- define "buildbarn.replicationAutoOff" -}}
{{- if not (include "buildbarn.fullDeployment" .) -}}this release runs only storage: set storage.replication.enabled to match the release that uses it
{{- else if not (include "buildbarn.manageStorage" .) -}}storage runs in a separate release: set storage.replication.enabled=true in both
{{- else if .Values.security.grpcMtls.enabled -}}it has not been tested with security.grpcMtls
{{- else -}}{{- first (splitList "\n" (include "buildbarn.replicationProblems" .)) -}}{{- end -}}
{{- end -}}
{{/* Why storage.replication can't be used with these values, one reason per
     line. "auto" turns it off for any of them; true fails the render. */}}
{{- define "buildbarn.replicationProblems" -}}
{{- $replication := .Values.storage.replication -}}
{{- $components := default (list) $replication.components -}}
{{- $topologyKey := include "buildbarn.failureDomainTopologyKey" . -}}
{{- if and (include "buildbarn.fullDeployment" .) (or (not $components) (not $replication.backendTimeout)) -}}
{{ "storage.replication.enabled=true needs storage.replication.components and backendTimeout, or no client keeps a second copy. helm upgrade --reuse-values does not bring in this chart's defaults for them: use --reset-then-reuse-values, or set them" }}{{ "\n" }}
{{- end -}}
{{- if lt (int .Values.storage.replicas) 2 -}}
{{ "storage.replication.enabled=true needs storage.replicas of at least 2: an item's two copies live on two storage pods" }}{{ "\n" }}
{{- end -}}
{{- if include "buildbarn.shardingExtraEnabled" . -}}
{{ "storage.replication cannot be combined with storage.sharding.extraConfig: both add fields to the clients' sharding configuration. Remove storage.sharding.extraConfig" }}{{ "\n" }}
{{- end -}}
{{- range $name := list "common.libsonnet" "storage.jsonnet" -}}
{{- if index (default (dict) $.Values.configOverrides) $name -}}
{{ printf "storage.replication cannot be combined with configOverrides[%q]: the chart writes the replication settings into that file, which the override replaces" $name }}{{ "\n" }}
{{- end -}}
{{- end -}}
{{- range $component := list "frontend" "scheduler" -}}
{{- $name := printf "%s.jsonnet" $component -}}
{{- if and (include "buildbarn.fullDeployment" $) (has $component $components) (index (default (dict) $.Values.configOverrides) $name) -}}
{{ printf "storage.replication.components includes %s, but configOverrides[%q] replaces its replication configuration. Remove the override to use chart-managed replication, or remove %s from storage.replication.components and configure replication in the override" $component $name $component }}{{ "\n" }}
{{- end -}}
{{- end -}}
{{- $stock := list -}}
{{- if or (include "buildbarn.manageStorage" .) (has "frontend" $components) -}}{{- $stock = append $stock "storage" -}}{{- end -}}
{{- if include "buildbarn.fullDeployment" . -}}
{{- range $component := list "scheduler" "worker" -}}{{- if has $component $components -}}{{- $stock = append $stock $component -}}{{- end -}}{{- end -}}
{{- end -}}
{{- if and (include "buildbarn.fullDeployment" .) (has "worker" $components) (hasSuffix "buildbarn/bb-runner-installer" (toString $.Values.images.runnerInstaller.repository)) (not (hasSuffix "buildbarn/bb-worker" (toString $.Values.images.worker.repository))) -}}
{{ "storage.replication needs a bb-runner-installer image from the same build as images.worker: the stock runner rejects every action that the fork's worker sends it. Set images.runnerInstaller" }}{{ "\n" }}
{{- end -}}
{{- range $image := $stock -}}
{{- if hasSuffix (printf "buildbarn/bb-%s" $image) (toString (index $.Values.images $image).repository) -}}
{{ printf "storage.replication needs a bb-%s image built from Hermetiq's fork: the stock image refuses the replication settings and does not start. Set images.%s" $image $image }}{{ "\n" }}
{{- end -}}
{{- end -}}
{{- if and (eq (include "buildbarn.failureDomainSource" .) "podLabel") (not (has $topologyKey (list "topology.kubernetes.io/zone" "topology.kubernetes.io/region"))) -}}
{{ printf "storage.failureDomain.topologyKey is %q, but Kubernetes copies only topology.kubernetes.io/zone and topology.kubernetes.io/region from a node to its pods" $topologyKey }}{{ "\n" }}
{{- end -}}
{{- end -}}
{{/* The storage server's keepalive policy as JSON, or nothing. Unset, it lets
     the clients' default keepalive below through while replication is on. */}}
{{- define "buildbarn.storageKeepalivePolicy" -}}
{{- $policy := (default (dict) .Values.storage.grpcServers).keepaliveEnforcementPolicy -}}
{{- if $policy -}}
{{- toJson $policy -}}
{{- else if include "buildbarn.replicationEnabled" . -}}
{{- toJson (dict "minTime" "5s" "permitWithoutStream" true) -}}
{{- end -}}
{{- end -}}
{{/* The gRPC keepalive of the storage clients as JSON, or nothing. Unset, it is
     on while replication is, if this release runs the storage pods and their
     policy accepts the pings. false turns it off. */}}
{{- define "buildbarn.storageKeepalive" -}}
{{- $keepalive := (default (dict) .Values.storage.grpcClient).keepalive -}}
{{- if $keepalive -}}
{{- toJson $keepalive -}}
{{- else if and (kindIs "invalid" $keepalive) (include "buildbarn.replicationEnabled" .) (include "buildbarn.manageStorage" .) -}}
{{- $policy := fromJson (include "buildbarn.storageKeepalivePolicy" .) -}}
{{- if and $policy.permitWithoutStream (lt (float64 (trimSuffix "s" (default "300s" $policy.minTime))) 10.0) -}}
{{- toJson (dict "time" "10s" "timeout" "5s" "permitWithoutStream" true) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{/* Whether the scheduler passes its queue on to its replacement. "auto" is on
     unless the images or settings don't support it, or in-cluster mTLS is on:
     that needs scheduler.handover.peerServerName on the certificate. */}}
{{- define "buildbarn.handoverEnabled" -}}
{{- $enabled := .Values.scheduler.handover.enabled -}}
{{- if ne (toString $enabled) "auto" -}}
{{- if $enabled -}}true{{- end -}}
{{- else if not (include "buildbarn.handoverAutoOff" .) -}}true{{- end -}}
{{- end -}}
{{/* The reason "auto" leaves scheduler.handover off, or nothing. */}}
{{- define "buildbarn.handoverAutoOff" -}}
{{- if not (include "buildbarn.fullDeployment" .) -}}this release runs no scheduler
{{- else if not .Values.scheduler.handover.cdcCompatibleFork -}}scheduler.handover.cdcCompatibleFork is false
{{- else if .Values.security.grpcMtls.enabled -}}with security.grpcMtls it needs scheduler.handover.peerServerName on the scheduler's certificate
{{- else if index (default (dict) .Values.configOverrides) "scheduler.jsonnet" -}}configOverrides["scheduler.jsonnet"] replaces the file it is configured in
{{- else -}}{{- first (splitList "\n" (include "buildbarn.handoverProblems" .)) -}}{{- end -}}
{{- end -}}
{{/* As buildbarn.replicationProblems, for scheduler.handover. */}}
{{- define "buildbarn.handoverProblems" -}}
{{- if include "buildbarn.upstreamSchedulerImage" $ -}}
{{ "scheduler.handover.enabled requires a bb-scheduler image built from Hermetiq's fork of bb-remote-execution; the upstream ghcr.io/buildbarn/bb-scheduler image rejects the handover options and will not start. Point images.scheduler.repository (and clear images.scheduler.digest if pinned to upstream) at the fork's image, or disable scheduler.handover." }}{{ "\n" }}
{{- end -}}
{{- $coordImage := $.Values.scheduler.handover.coordinator.image -}}
{{- if or (not $coordImage.repository) (not $coordImage.tag) -}}
{{ "scheduler.handover.enabled requires scheduler.handover.coordinator.image.repository and scheduler.handover.coordinator.image.tag to be set" }}{{ "\n" }}
{{- end -}}
{{- if eq $.Values.scheduler.handover.handoverGrpcServers.authenticationPolicy.mode "deny" -}}
{{ "scheduler.handover.handoverGrpcServers.authenticationPolicy.mode=deny blocks the coordinator sidecar's local Ping health check and prevents the scheduler from acquiring the Lease" }}{{ "\n" }}
{{- end -}}
{{- if and (kindIs "bool" $.Values.scheduler.automountServiceAccountToken) (not $.Values.scheduler.automountServiceAccountToken) -}}
{{ "scheduler.automountServiceAccountToken=false prevents the handover coordinator from accessing the Kubernetes API; set it to true or null when scheduler.handover.enabled=true" }}{{ "\n" }}
{{- end -}}
{{- if has (int $.Values.scheduler.handover.port) (list 7982 8982 8983 8984 9980) -}}
{{ printf "scheduler.handover.port=%d conflicts with an existing scheduler listener; choose a port other than 7982, 8982, 8983, 8984, or 9980" (int $.Values.scheduler.handover.port) }}{{ "\n" }}
{{- end -}}
{{- end -}}
{{/* Unset, two Pods with handover and one without: without it each Pod would
     keep a queue of its own. */}}
{{- define "buildbarn.schedulerReplicas" -}}
{{- if not (kindIs "invalid" .Values.scheduler.replicas) -}}{{ .Values.scheduler.replicas }}
{{- else if include "buildbarn.handoverEnabled" . -}}2
{{- else -}}1{{- end -}}
{{- end -}}
{{/* An "auto" setting that is on when a standby scheduler runs.
     Call with (dict "root" $ "value" <setting>). */}}
{{- define "buildbarn.withSchedulerStandby" -}}
{{- if ne (toString .value) "auto" -}}
{{- if .value -}}true{{- end -}}
{{- else if and (include "buildbarn.handoverEnabled" .root) (gt (int (include "buildbarn.schedulerReplicas" .root)) 1) -}}true{{- end -}}
{{- end -}}
{{/* "auto" is on when a predeclared queue has more than one size class and
     storage keeps the history: without either it can't do anything. */}}
{{- define "buildbarn.sizeClassAnalysisEnabled" -}}
{{- $enabled := .Values.scheduler.sizeClassAnalysis.enabled -}}
{{- if ne (toString $enabled) "auto" -}}
{{- if $enabled -}}true{{- end -}}
{{- else if .Values.storage.persistence.iscc.enabled -}}
{{- $multiple := false -}}
{{- range .Values.scheduler.predeclaredPlatformQueues -}}
{{- if gt (len (default (list) .sizeClasses)) 1 -}}{{- $multiple = true -}}{{- end -}}
{{- end -}}
{{- if $multiple -}}true{{- end -}}
{{- end -}}
{{- end -}}
{{/* Whether one component keeps two copies. The storage config checksum
     renders common.libsonnet with an empty component list, so that client
     settings do not restart storage. */}}
{{- define "buildbarn.replicationFor" -}}
{{- if and (include "buildbarn.fullDeployment" .root) (include "buildbarn.replicationEnabled" .root) -}}
{{- if has .component (default (list) .root.Values.storage.replication.components) -}}true{{- end -}}
{{- end -}}
{{- end -}}
{{- define "buildbarn.replicationClientsEnabled" -}}
{{- $root := . -}}
{{- range $component := list "frontend" "scheduler" "worker" -}}
{{- if include "buildbarn.replicationFor" (dict "root" $root "component" $component) -}}true{{- end -}}
{{- end -}}
{{- end -}}
{{/* Render the selected component's settings in its own config. Changing
     frontend repair limits must not restart the scheduler or worker pools. */}}
{{- define "buildbarn.replicationConfig" -}}
{{- $replication := .root.Values.storage.replication -}}
{{- $block := dict "backendTimeout" $replication.backendTimeout -}}
{{- if and (eq .component "frontend") $replication.repair -}}
{{- $_ := set $block "repair" (dict "maximumQueueSize" (int64 $replication.repair.maximumQueueSize) "concurrency" (int64 $replication.repair.concurrency) "maximumConcurrencyPerShard" (int64 $replication.repair.maximumConcurrencyPerShard)) -}}
{{- end -}}
{{- toJson $block -}}
{{- end -}}
{{- define "buildbarn.failureDomainSource" -}}
{{- default "podLabel" (default (dict) .Values.storage.failureDomain).source -}}
{{- end -}}
{{- define "buildbarn.failureDomainTopologyKey" -}}
{{- default "topology.kubernetes.io/zone" (default (dict) .Values.storage.failureDomain).topologyKey -}}
{{- end -}}
{{/* How often storage syncs to disk. A crashed pod loses its writes since the
     last sync; with two copies those items are down to one, so sync more
     often. */}}
{{- define "buildbarn.storage.epochInterval" -}}
{{- if include "buildbarn.replicationEnabled" . -}}60s{{- else -}}300s{{- end -}}
{{- end -}}
{{/* The Jsonnet expression a component config binds to `common`: the shared
     common.libsonnet, or its withReplication or withShardingExtra view for a
     component in storage.replication.components or with an entry in
     storage.sharding.extraConfig. */}}
{{- define "buildbarn.commonImport" -}}
{{- if include "buildbarn.replicationFor" . -}}
(import 'common.libsonnet').withReplication({{ include "buildbarn.replicationConfig" . }})
{{- else if include "buildbarn.shardingExtraFor" . -}}
(import 'common.libsonnet').withShardingExtra('{{ .component }}')
{{- else -}}
import 'common.libsonnet'
{{- end -}}
{{- end -}}

{{/* Shared source for the standard worker ConfigMap and custom worker wrappers.
     Keep worker-only CAS settings here so custom pools inherit the same defaults.
     A complete common.libsonnet override remains authoritative. */}}
{{- define "buildbarn.workerCommon" -}}
{{- $configOverrides := default dict .Values.configOverrides -}}
{{- $commonOverride := index $configOverrides "common.libsonnet" | default "" -}}
{{- $chunkCache := .Values.config.contentAddressableStorage.chunkCache -}}
{{- if $commonOverride -}}
{{ $commonOverride }}
{{- else -}}
{{- $workerShardingExtra := include "buildbarn.shardingExtraFor" (dict "root" . "component" "worker") -}}
{{- if $workerShardingExtra -}}
// storage.sharding.extraConfig has a worker entry, so workers read the
// sharding blocks with those fields merged in.
(
{{ end -}}
{{- $workerReplication := include "buildbarn.replicationFor" (dict "root" . "component" "worker") -}}
{{- if $workerReplication -}}
// storage.replication lists workers, so they keep two copies of every item.
(
{{ end -}}
{{ tpl (.Files.Get "files/config/common.libsonnet") . }}
{{- if gt (int64 $chunkCache.cacheSize) 0 }}
+ {
  // Workers only: keep decoded chunks in memory, so repeat FUSE reads
  // skip ZSTD decoding and SHA-256 verification.
  blobstore+: {
    contentAddressableStorage+: {
      chunkCache: {
        cacheSize: {{ int64 $chunkCache.cacheSize }},
        cacheDuration: {{ $chunkCache.cacheDuration | quote }},
        cacheReplacementPolicy: {{ $chunkCache.cacheReplacementPolicy | quote }},
      },
    },
  },
}
{{- end -}}
{{- if $workerShardingExtra }}
).withShardingExtra('worker')
{{- end -}}
{{- if $workerReplication }}
).withReplication({{ include "buildbarn.replicationConfig" (dict "root" . "component" "worker") }})
{{- end -}}
{{- end -}}
{{- end -}}
{{/* Hash of the named config files as rendered. `view`, when given, is the
     context to render them with instead of the release's own. */}}
{{- define "buildbarn.configChecksum" -}}
{{- $root := .root -}}
{{- $view := default $root .view -}}
{{- $overrides := default dict $root.Values.configOverrides -}}
{{- $parts := list -}}
{{- range $name := .files -}}
  {{- $override := index $overrides $name | default "" -}}
  {{- if $override -}}
    {{- $parts = append $parts (printf "%s:%s" $name $override) -}}
  {{- else -}}
    {{- $parts = append $parts (printf "%s:%s" $name (tpl ($root.Files.Get (printf "files/config/%s" $name)) $view)) -}}
  {{- end -}}
{{- end -}}
{{- join "\n---\n" $parts | sha256sum -}}
{{- end -}}
{{/* The storage pods' config checksum, given the root context and `shards`,
     the shard count from buildbarn.storageChecksumShards. storage.jsonnet
     reads only maximumMessageSizeBytes and global from common.libsonnet, so
     client-only settings are removed before hashing. Replicated storage also
     dials peers using storage.grpcClient.keepalive, so a change to keepalive
     must roll those pods. The pinned count covers the client shard list and
     storage.jsonnet's peer list. Existing pods learn of an added shard on
     their next restart. Keeping the original render for single-copy storage
     preserves existing releases' checksums. */}}
{{- define "buildbarn.storageConfigChecksum" -}}
{{- $root := .root -}}
{{- $values := deepCopy $root.Values -}}
{{- $storage := default (dict) $values.storage -}}
{{- $_ := set $storage "sharding" (dict) -}}
{{- if include "buildbarn.replicationEnabled" $root -}}
{{- $_ = set $storage "replication" (dict "enabled" true "components" (list)) -}}
{{- else -}}
{{- $_ = set $storage "replication" (dict "enabled" false) -}}
{{- $_ = set $storage "grpcClient" (omit (default (dict) $storage.grpcClient) "keepalive") -}}
{{- end -}}
{{- $_ = set $storage "replicas" (int .shards) -}}
{{- $_ = set $values "storage" $storage -}}
{{- $view := dict "Values" $values "Files" $root.Files "Release" $root.Release "Chart" $root.Chart "Capabilities" $root.Capabilities "Template" $root.Template -}}
{{- include "buildbarn.configChecksum" (dict "root" $root "view" $view "files" (list "common.libsonnet" "storage.jsonnet")) -}}
{{- end -}}
{{/* The shard count the storage config checksum is rendered with. It is
     recorded on the StatefulSet as hermetiq.com/storage-checksum-shards and
     kept from then on, so changing storage.replicas leaves the checksum, and
     the running shards, alone. Hashing with no shard list at all would change
     every existing release's checksum once and restart all of storage on the
     upgrade that brings this in; a pinned count reproduces today's checksum
     instead. The count is, in order:
       - the live StatefulSet's annotation;
       - the live StatefulSet's replicas, on the first upgrade from a chart
         that did not record it: the count its pods' checksum was rendered
         with, even when the same upgrade changes storage.replicas;
       - storage.replicas, when there is no live StatefulSet.
     lookup finds nothing in an offline render (helm template, a client-side
     dry run, a GitOps tool that renders with helm template), so there the
     count is storage.replicas and changing it still restarts storage. */}}
{{- define "buildbarn.storageChecksumShards" -}}
{{- $live := default (dict) (lookup "apps/v1" "StatefulSet" (include "buildbarn.namespace" .) (include "buildbarn.storageName" .)) -}}
{{- $liveMeta := default (dict) (index $live "metadata") -}}
{{- $liveSpec := default (dict) (index $live "spec") -}}
{{- $pinned := index (default (dict) (index $liveMeta "annotations")) "hermetiq.com/storage-checksum-shards" -}}
{{- if $pinned -}}
{{- int $pinned -}}
{{- else if hasKey $liveSpec "replicas" -}}
{{- int (index $liveSpec "replicas") -}}
{{- else -}}
{{- int .Values.storage.replicas -}}
{{- end -}}
{{- end -}}
{{- define "buildbarn.oauth2ProxyConfigName" -}}
{{- if .Values.browser.oauth2Proxy.existingConfigMap -}}
{{- .Values.browser.oauth2Proxy.existingConfigMap -}}
{{- else -}}
oauth2-proxy-config-browser
{{- end -}}
{{- end -}}
{{- define "buildbarn.oauth2ProxyConfigData" -}}
OAUTH2_PROXY_AUTH_LOGGING: "true"
OAUTH2_PROXY_COOKIE_HTTPONLY: "true"
OAUTH2_PROXY_COOKIE_SAMESITE: lax
OAUTH2_PROXY_COOKIE_SECURE: {{ .Values.browser.oauth2Proxy.cookieSecure | quote }}
OAUTH2_PROXY_EMAIL_DOMAINS: "*"
{{- /* "-" removes the footer, which names the oauth2-proxy version on every error page. */}}
OAUTH2_PROXY_FOOTER: "-"
OAUTH2_PROXY_HTTP_ADDRESS: "0.0.0.0:8888"
OAUTH2_PROXY_INSECURE_OIDC_ALLOW_UNVERIFIED_EMAIL: {{ .Values.browser.oauth2Proxy.insecureOidcAllowUnverifiedEmail | quote }}
OAUTH2_PROXY_INSECURE_OIDC_SKIP_ISSUER_VERIFICATION: {{ .Values.browser.oauth2Proxy.insecureOidcSkipIssuerVerification | quote }}
OAUTH2_PROXY_OIDC_GROUPS_CLAIM: {{ .Values.browser.oauth2Proxy.oidcGroupsClaim | quote }}
OAUTH2_PROXY_OIDC_ISSUER_URL: {{ required "browser.oauth2Proxy.oidcIssuerUrl is required when oauth2Proxy is enabled" .Values.browser.oauth2Proxy.oidcIssuerUrl | quote }}
OAUTH2_PROXY_PASS_ACCESS_TOKEN: "true"
OAUTH2_PROXY_PASS_AUTHORIZATION_HEADER: "true"
OAUTH2_PROXY_PASS_USER_HEADERS: {{ .Values.browser.oauth2Proxy.passUserHeaders | quote }}
OAUTH2_PROXY_PROVIDER: {{ .Values.browser.oauth2Proxy.provider | quote }}
OAUTH2_PROXY_REAL_CLIENT_IP_HEADER: X-Forwarded-For
OAUTH2_PROXY_REQUEST_LOGGING: "true"
OAUTH2_PROXY_REVERSE_PROXY: "true"
OAUTH2_PROXY_SCOPE: {{ .Values.browser.oauth2Proxy.scope | quote }}
OAUTH2_PROXY_SET_XAUTHREQUEST: {{ .Values.browser.oauth2Proxy.setXAuthRequest | quote }}
OAUTH2_PROXY_SESSION_COOKIE_MINIMAL: {{ .Values.browser.oauth2Proxy.sessionCookieMinimal | quote }}
OAUTH2_PROXY_SHOW_DEBUG_ON_ERROR: {{ .Values.browser.oauth2Proxy.showDebugOnError | quote }}
OAUTH2_PROXY_SILENCE_PING_LOGGING: "true"
OAUTH2_PROXY_SKIP_AUTH_PREFLIGHT: {{ .Values.browser.oauth2Proxy.skipAuthPreflight | quote }}
OAUTH2_PROXY_SKIP_JWT_BEARER_TOKENS: {{ .Values.browser.oauth2Proxy.skipJwtBearerTokens | quote }}
OAUTH2_PROXY_SKIP_OIDC_DISCOVERY: {{ .Values.browser.oauth2Proxy.skipOidcDiscovery | quote }}
OAUTH2_PROXY_SKIP_PROVIDER_BUTTON: {{ .Values.browser.oauth2Proxy.skipProviderButton | quote }}
OAUTH2_PROXY_SSL_INSECURE_SKIP_VERIFY: {{ .Values.browser.oauth2Proxy.sslInsecureSkipVerify | quote }}
OAUTH2_PROXY_STANDARD_LOGGING: "true"
{{- if .Values.browser.oauth2Proxy.cookieDomains }}
OAUTH2_PROXY_COOKIE_DOMAINS: {{ join "," .Values.browser.oauth2Proxy.cookieDomains | quote }}
{{- end }}
{{- if .Values.browser.oauth2Proxy.backendLogoutUrl }}
OAUTH2_PROXY_BACKEND_LOGOUT_URL: {{ .Values.browser.oauth2Proxy.backendLogoutUrl | quote }}
{{- end }}
{{- if .Values.browser.oauth2Proxy.validateUrl }}
OAUTH2_PROXY_VALIDATE_URL: {{ .Values.browser.oauth2Proxy.validateUrl | quote }}
{{- end }}
{{- if .Values.browser.oauth2Proxy.whitelistDomain }}
OAUTH2_PROXY_WHITELIST_DOMAINS: {{ .Values.browser.oauth2Proxy.whitelistDomain | quote }}
{{- end }}
{{- end -}}
{{- define "buildbarn.oauth2ProxySecretName" -}}
{{- default "oauth2-proxy-client" .Values.browser.oauth2Proxy.client.existingSecret -}}
{{- end -}}

{{- define "buildbarn.browserUrl" -}}
{{- printf "https://%s" (include "buildbarn.browserHost" .) -}}
{{- end -}}

{{- define "buildbarn.browserCorsAllowOrigins" -}}
{{- $origins := .Values.gateway.cors.allowOrigins -}}
{{- if and (not $origins) .Values.ingress.browser.corsAllowOrigin -}}
{{- $origins = splitList "," .Values.ingress.browser.corsAllowOrigin -}}
{{- end -}}
{{- toYaml $origins -}}
{{- end -}}

{{- define "buildbarn.imagePullSecrets" -}}
{{- $global := default (dict) .Values.global -}}
{{- $secrets := list -}}
{{- range (default list $global.imagePullSecrets) -}}
{{- $secrets = append $secrets . -}}
{{- end -}}
{{- range (default list .Values.imagePullSecrets) -}}
{{- $secrets = append $secrets . -}}
{{- end -}}
{{- $seen := dict -}}
{{- $merged := list -}}
{{- range $secret := $secrets -}}
{{- $key := toJson $secret -}}
{{- if not (hasKey $seen $key) -}}
{{- $_ := set $seen $key true -}}
{{- $merged = append $merged $secret -}}
{{- end -}}
{{- end -}}
{{- if $merged }}
imagePullSecrets:
{{- toYaml $merged | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "buildbarn.routingProvider" -}}
{{- if not .Values.routing.enabled -}}
none
{{- else if eq .Values.routing.provider "none" -}}
none
{{- else -}}
{{- .Values.routing.provider -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.gatewayNamespace" -}}
{{- default (include "buildbarn.namespace" .) .Values.gateway.namespace -}}
{{- end -}}

{{- define "buildbarn.parentRefs" -}}
{{- if .Values.gateway.parentRefs }}
{{- tpl (toYaml .Values.gateway.parentRefs) . }}
{{- else }}
- name: {{ required "gateway.name is required when active routing.provider is gateway or gateway-httproute-only" .Values.gateway.name | quote }}
{{- if ne (include "buildbarn.gatewayNamespace" .) (include "buildbarn.namespace" .) }}
  namespace: {{ include "buildbarn.gatewayNamespace" . | quote }}
{{- end }}
{{- end }}
{{- end -}}

{{- define "buildbarn.httpProxyTimeoutPolicy" -}}
response: {{ .Values.httpProxy.responseTimeout | quote }}
{{- with .Values.httpProxy.idleTimeout }}
idle: {{ . | quote }}
{{- end }}
{{- with .Values.httpProxy.idleConnectionTimeout }}
idleConnection: {{ . | quote }}
{{- end }}
{{- end -}}

{{- define "buildbarn.tlsSecretName" -}}
{{- if .Values.tls.secretName -}}
{{- .Values.tls.secretName -}}
{{- else -}}
{{- .Values.certificate.name -}}
{{- end -}}
{{- end -}}

{{/*
Render a BackendTrafficPolicy `circuitBreaker` block from a backendTrafficPolicy
value dict. Call with that dict as the context. Emits nothing unless
.circuitBreaker.enabled, so routes that want Envoy Gateway's defaults are
unaffected.

Every field defaults to 1024 in the Envoy Gateway CRD and applies PER CLUSTER,
not per endpoint — adding frontend replicas does not raise these budgets. A field
left null (or 0) is omitted so Envoy's own default applies.
*/}}
{{/* The Gateway API implementation whose policies render beside the routes:
     envoyGateway, kgateway or none. */}}
{{- define "buildbarn.gatewayPolicies" -}}
{{- default "envoyGateway" .Values.gateway.policies -}}
{{- end -}}

{{/* Whole seconds in a duration such as 10m, 1h30m or 600s; a number is
     taken as seconds. Args: dict "name" <value name> "value" <duration>. */}}
{{- define "buildbarn.durationSeconds" -}}
{{- if not (kindIs "string" .value) -}}
{{- int .value -}}
{{- else if not (regexMatch "^([0-9]+(h|m|s))+$" .value) -}}
{{- fail (printf "%s (%s) must be a duration such as 600s, 10m or 1h" .name .value) -}}
{{- else -}}
{{- $unit := dict "h" 3600 "m" 60 "s" 1 -}}
{{- $total := 0 -}}
{{- range $part := regexFindAll "[0-9]+(h|m|s)" .value -1 -}}
{{- $number := regexFind "^[0-9]+" $part -}}
{{- $total = add $total (mul (atoi $number) (index $unit (trimPrefix $number $part))) -}}
{{- end -}}
{{- $total -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.circuitBreaker" -}}
{{- $cb := .circuitBreaker -}}
{{- if and $cb $cb.enabled }}
  circuitBreaker:
{{- range $field := list "maxConnections" "maxPendingRequests" "maxParallelRequests" "maxParallelRetries" "maxRequestsPerConnection" }}
{{- $value := index $cb $field }}
{{- if $value }}
    {{ $field }}: {{ int64 $value }}
{{- end }}
{{- end }}
{{- end }}
{{- end -}}

{{- define "buildbarn.storageSizeGi" -}}
{{- $name := .name -}}
{{- $value := .value | toString -}}
{{- if hasSuffix "Ti" $value -}}
{{- mul (int (trimSuffix "Ti" $value)) 1024 -}}
{{- else if hasSuffix "Gi" $value -}}
{{- int (trimSuffix "Gi" $value) -}}
{{- else -}}
{{- fail (printf "%s (%s) must be an integer Gi or Ti quantity" $name $value) -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.storageSizeMi" -}}
{{- $name := .name -}}
{{- $value := .value | toString -}}
{{- if hasSuffix "Ti" $value -}}
{{- mul (int (trimSuffix "Ti" $value)) 1048576 -}}
{{- else if hasSuffix "Gi" $value -}}
{{- mul (int (trimSuffix "Gi" $value)) 1024 -}}
{{- else if hasSuffix "Mi" $value -}}
{{- int (trimSuffix "Mi" $value) -}}
{{- else -}}
{{- fail (printf "%s (%s) must be an integer Mi, Gi, or Ti quantity" $name $value) -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.podScheduling" -}}
{{- $root := .root -}}
{{- $workload := default (dict) .workload -}}
{{- $global := default (dict) $root.Values.k8sNodeScheduling -}}
{{- $nodeSelector := default (dict) $global.nodeSelector -}}
{{- if and (hasKey $workload "nodeSelector") (ne $workload.nodeSelector nil) -}}
{{- $nodeSelector = $workload.nodeSelector -}}
{{- end -}}
{{- with $nodeSelector }}
nodeSelector:
{{- toYaml . | nindent 2 }}
{{- end }}
{{- $tolerations := default (list) $global.tolerations -}}
{{- if and (hasKey $workload "tolerations") (ne $workload.tolerations nil) -}}
{{- $tolerations = $workload.tolerations -}}
{{- end -}}
{{- with $tolerations }}
tolerations:
{{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "buildbarn.automountServiceAccountToken" -}}
{{- $root := .root -}}
{{- $workload := default (dict) .workload -}}
{{- $globalServiceAccount := default (dict) $root.Values.serviceAccount -}}
{{- $value := $globalServiceAccount.automountServiceAccountToken -}}
{{- if and (hasKey $workload "automountServiceAccountToken") (ne $workload.automountServiceAccountToken nil) -}}
{{- $value = $workload.automountServiceAccountToken -}}
{{- end -}}
{{- if kindIs "bool" $value }}
automountServiceAccountToken: {{ $value }}
{{- end }}
{{- end -}}

{{/* Pod securityContext for every workload except storage, which renders
     buildbarn.storage.podSecurityContext. Column 0, key included. With the
     container helper below it carries the full CIS Kubernetes Benchmark / PSS
     "restricted" set explicitly. A runAsUser, runAsGroup or fsGroup that is
     null or unset is omitted so the platform can assign it (OpenShift's
     restricted-v2 SCC picks a UID from the namespace range). */}}
{{- define "buildbarn.podSecurityContext" -}}
{{- $pod := .Values.security.pod -}}
securityContext:
  runAsNonRoot: {{ $pod.runAsNonRoot }}
  {{- if not (kindIs "invalid" $pod.runAsUser) }}
  runAsUser: {{ $pod.runAsUser }}
  {{- end }}
  {{- if not (kindIs "invalid" $pod.runAsGroup) }}
  runAsGroup: {{ $pod.runAsGroup }}
  {{- end }}
  {{- if not (kindIs "invalid" $pod.fsGroup) }}
  fsGroup: {{ $pod.fsGroup }}
  {{- end }}
  seccompProfile:
    type: {{ $pod.seccompProfile.type }}
{{- end -}}

{{/* Container securityContext body (no key) for the same workloads. */}}
{{- define "buildbarn.containerSecurityContext" -}}
{{- $pod := .Values.security.pod -}}
{{- $container := .Values.security.container -}}
allowPrivilegeEscalation: {{ $container.allowPrivilegeEscalation }}
privileged: false
readOnlyRootFilesystem: {{ $container.readOnlyRootFilesystem }}
runAsNonRoot: {{ $pod.runAsNonRoot }}
{{- if not (kindIs "invalid" $pod.runAsUser) }}
runAsUser: {{ $pod.runAsUser }}
{{- end }}
{{- if not (kindIs "invalid" $pod.runAsGroup) }}
runAsGroup: {{ $pod.runAsGroup }}
{{- end }}
{{- with $container.dropCapabilities }}
capabilities:
  drop:
    {{- toYaml . | nindent 4 }}
{{- end }}
{{- end -}}

{{- define "buildbarn.host" -}}
{{- $root := .root -}}
{{- $value := default "" .value -}}
{{- if $value -}}
{{- tpl $value $root -}}
{{- else -}}
{{- $base := required "hosts.domainBase is required" $root.Values.hosts.domainBase -}}
{{- $base = tpl $base $root -}}
{{- printf "%s.%s" .subdomain $base -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.browserHost" -}}
{{- include "buildbarn.host" (dict "root" . "value" .Values.hosts.browser "subdomain" "browser") -}}
{{- end -}}

{{- define "buildbarn.frontendGrpcHost" -}}
{{- include "buildbarn.host" (dict "root" . "value" .Values.hosts.frontendGrpc "subdomain" "bb") -}}
{{- end -}}

{{- define "buildbarn.rbeWebHost" -}}
{{- include "buildbarn.host" (dict "root" . "value" .Values.hosts.rbeWeb "subdomain" "rbe-web") -}}
{{- end -}}

{{- define "buildbarn.remoteAssetHost" -}}
{{- include "buildbarn.host" (dict "root" . "value" .Values.hosts.remoteAsset "subdomain" "asset") -}}
{{- end -}}

{{- define "buildbarn.portalHost" -}}
{{- include "buildbarn.host" (dict "root" . "value" .Values.hosts.portal "subdomain" "portal") -}}
{{- end -}}

{{- define "buildbarn.besHost" -}}
{{- include "buildbarn.host" (dict "root" . "value" .Values.hosts.bes "subdomain" "bes") -}}
{{- end -}}

{{- define "buildbarn.browserServicePort" -}}
{{- if .Values.browser.service.targetPortOverride -}}
{{- .Values.browser.service.targetPortOverride -}}
{{- else if .Values.browser.oauth2Proxy.enabled -}}
80
{{- else -}}
7984
{{- end -}}
{{- end -}}

{{- define "buildbarn.browserServicePortName" -}}
{{- if or .Values.browser.service.targetPortOverride .Values.browser.oauth2Proxy.enabled -}}proxy{{- else -}}http{{- end -}}
{{- end -}}

{{- define "buildbarn.browserServiceTargetPort" -}}
{{- if .Values.browser.service.targetPortOverride -}}
{{- .Values.browser.service.targetPortOverride -}}
{{- else if .Values.browser.oauth2Proxy.enabled -}}
proxy
{{- else -}}
7984
{{- end -}}
{{- end -}}

{{/*
"true" unless bb-browser is explicitly scaled to zero. A blank replica count
runs one Pod, because Kubernetes defaults it.
*/}}
{{- define "buildbarn.browserRuns" -}}
{{- if ne (toString .Values.browser.replicas) "0" -}}true{{- end -}}
{{- end -}}

{{/*
"true" when bb-browser reads CAS from the frontend without credentials: the
chart's own browser.jsonnet, without browser.backendAuth.oauth2. Such a browser
needs frontend-internal once frontend-grpc asks for authentication.
*/}}
{{- define "buildbarn.browserReadsWithoutToken" -}}
{{- $oauth2 := (.Values.browser.backendAuth | default dict).oauth2 | default dict -}}
{{- if and (include "buildbarn.browserRuns" .) (not $oauth2.enabled) (not (index (default (dict) .Values.configOverrides) "browser.jsonnet")) -}}true{{- end -}}
{{- end -}}

{{/*
"true" when every client must have a JWT but frontend-internal's callers don't.
The frontend then serves them apart, because Hermetiq dials frontend-internal
without a token.
*/}}
{{- define "buildbarn.frontendJwtClients" -}}
{{- $jwks := .Values.frontend.jwks -}}
{{- if and $jwks.enabled (eq (toString $jwks.allowAnonymous) "false") .Values.frontend.internalService.enabled (not (index (default (dict) .Values.configOverrides) "frontend.jsonnet")) -}}true{{- end -}}
{{- end -}}

{{/* Whether your service authenticates every client, so clients get a port of
their own. Together with frontend.jwks it only covers what the JWT check
refuses, and frontend.jwks decides the ports. */}}
{{- define "buildbarn.frontendRemoteClients" -}}
{{- if and .Values.frontend.remoteAuthentication.enabled (not .Values.frontend.jwks.enabled) -}}true{{- end -}}
{{- end -}}

{{/* Buildbarn's remote authentication policy. */}}
{{- define "buildbarn.frontendRemotePolicy" -}}
{{- $remote := .Values.frontend.remoteAuthentication -}}
remote: {
  headers: {{ $remote.headers | toJson }},
  endpoint: {{ $remote.endpoint | toJson }},
  maximumCacheSize: {{ int64 $remote.maximumCacheSize }},
  cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
},
{{- end -}}

{{/* Authentication policy with frontend.jwks: the token, then your service if it
is on, then anonymous if allowed. The first one that accepts a caller decides
its metadata. */}}
{{- define "buildbarn.frontendJwksPolicy" -}}
{{- $remote := .Values.frontend.remoteAuthentication.enabled -}}
{{- $anonymous := ne (toString .Values.frontend.jwks.allowAnonymous) "false" -}}
{{- if or $remote $anonymous -}}
any: {
  policies: [
    {
      {{ include "buildbarn.frontendJwtPolicy" . | nindent 6 | trim }}
    },
    {{- if $remote }}
    {
      {{ include "buildbarn.frontendRemotePolicy" . | nindent 6 | trim }}
    },
    {{- end }}
    {{- if $anonymous }}
    { allow: {} },
    {{- end }}
  ],
},
{{- else -}}
{{ include "buildbarn.frontendJwtPolicy" . }}
{{- end -}}
{{- end -}}

{{/* Expression for an authorizer in requireCanWriteToCache mode. With both
frontend.jwks and remoteAuthentication, the default expression also accepts the
scopes Hermetiq returns for an API key. An expression of your own is used as it
is. Args: dict "root" $ "expression" <string> "scopes" <list>. */}}
{{- define "buildbarn.frontendWriteExpression" -}}
{{- $default := "authenticationMetadata.private.canWriteToCache == `true`" -}}
{{- $frontend := .root.Values.frontend -}}
{{- if and $frontend.jwks.enabled $frontend.remoteAuthentication.enabled (eq (trim .expression) $default) -}}
{{- $terms := list $default -}}
{{- range .scopes -}}
{{- $terms = append $terms (printf "contains(authenticationMetadata.private.scopes || `[]`, '%s')" .) -}}
{{- end -}}
{{- join " || " $terms | quote -}}
{{- else -}}
{{- .expression | quote -}}
{{- end -}}
{{- end -}}

{{/* Buildbarn's JWT authentication policy. */}}
{{- define "buildbarn.frontendJwtPolicy" -}}
jwt: {
  jwksFile: '/etc/buildbarn/jwks/{{ .Values.frontend.jwks.configMapKey }}',
  maximumCacheSize: 1000,
  cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
  claimsValidationJmespathExpression: { expression:
    {{- $expr := .Values.frontend.jwks.claimsValidationExpression -}}
    {{- $issuer := .Values.frontend.jwks.issuer -}}
    {{- $audience := .Values.frontend.jwks.audience -}}
    {{- if $expr }}
    {{ $expr | quote }}
    {{- else if and $issuer $audience }}
    {{ printf "payload.iss == '%s' && contains(to_array(payload.aud), '%s')" (replace "'" "\\'" $issuer) (replace "'" "\\'" $audience) | quote }}
    {{- else if $issuer }}
    {{ printf "payload.iss == '%s'" (replace "'" "\\'" $issuer) | quote }}
    {{- else if $audience }}
    {{ printf "contains(to_array(payload.aud), '%s')" (replace "'" "\\'" $audience) | quote }}
    {{- else }}
    '`true`'
    {{- end }}
  },
  {{- with .Values.frontend.jwks.metadataExtractionExpression }}
  metadataExtractionJmespathExpression: { expression: {{ . | quote }} },
  {{- else }}
  metadataExtractionJmespathExpression: { expression: '{ "private": { "canWriteToCache": `true` }}' },
  {{- end }}
},
{{- end -}}

{{/*
Container port for in-cluster callers of the frontend. When every client must
authenticate, clients own 8980, so these callers get a port of their own.
*/}}
{{- define "buildbarn.frontendInternalTargetPort" -}}
{{- if or (include "buildbarn.frontendRemoteClients" .) (include "buildbarn.frontendJwtClients" .) }}8979{{ else }}8980{{ end -}}
{{- end -}}

{{- define "buildbarn.frontendGrpcTargetPort" -}}
{{- if include "buildbarn.frontendRemoteClients" . -}}
{{- .Values.frontend.remoteAuthentication.port -}}
{{- else -}}
8980
{{- end -}}
{{- end -}}

{{- define "buildbarn.tracingEnv" -}}
{{- $root := .root -}}
{{- if $root.Values.tracing.enabled }}
- name: SERVICE_NAME
  value: {{ .serviceName | quote }}
{{- if $root.Values.tracing.nodeLocal.enabled }}
- name: K8S_LOCAL_NODE_IP
  valueFrom:
    fieldRef:
      apiVersion: v1
      fieldPath: status.hostIP
{{- end }}
{{- end }}
{{- end -}}

{{- define "buildbarn.tracingVolumeMount" -}}
{{- if and .Values.tracing.enabled .Values.tracing.tls.clientCertificate.enabled }}
- name: tracing-mtls-client-cert
  readOnly: true
  mountPath: {{ .Values.tracing.tls.clientCertificate.mountPath | quote }}
{{- end }}
{{- end -}}

{{- define "buildbarn.tracingVolume" -}}
{{- if and .Values.tracing.enabled .Values.tracing.tls.clientCertificate.enabled }}
- name: tracing-mtls-client-cert
  secret:
    secretName: {{ default .Values.secrets.mtlsClientCert .Values.tracing.tls.clientCertificate.secretName | quote }}
{{- end }}
{{- end -}}

{{/*
Storage-tier persistence helpers. A "store" is one of cas/ac/iscc/fsac. Each has
`.backend` (filesystem|blockDevice). In blockDevice mode the blocks live on a raw
volumeMode:Block volume (claim "<store>-blocks", surfaced at /dev/bb/<store>); when
`.blockDevice.keyLocationMap == "file"` a small Filesystem volume (claim "<store>-meta",
mounted at /storage-<store>-meta) holds the KLM file + persistent_state.
*/}}

{{- define "buildbarn.storage.storeList" -}}
{{- $stores := list "cas" -}}
{{- if ne .Values.storage.persistence.cms.backend "sharedCas" -}}{{- $stores = append $stores "cms" -}}{{- end -}}
{{- $stores = append $stores "ac" -}}
{{- if .Values.storage.persistence.iscc.enabled -}}{{- $stores = append $stores "iscc" -}}{{- end -}}
{{- if .Values.storage.persistence.fsac.enabled -}}{{- $stores = append $stores "fsac" -}}{{- end -}}
{{- join " " $stores -}}
{{- end -}}

{{- define "buildbarn.storage.anyBlock" -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" .) -}}
{{- if eq (index $.Values.storage.persistence $store).backend "blockDevice" -}}true{{- end -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.storage.anyFsPrep" -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" .) -}}
{{- $s := index $.Values.storage.persistence $store -}}
{{- if or (ne $s.backend "blockDevice") (eq $s.blockDevice.keyLocationMap "file") -}}true{{- end -}}
{{- end -}}
{{- end -}}

{{/* Directories that need to exist on a filesystem, one per prepared store. */}}
{{- define "buildbarn.storage.fsDirs" -}}
{{- $dirs := list -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" .) -}}
{{- $s := index $.Values.storage.persistence $store -}}
{{- if ne $s.backend "blockDevice" -}}
{{- $dirs = append $dirs (printf "/storage-%s" $store) -}}
{{- else if eq $s.blockDevice.keyLocationMap "file" -}}
{{- $dirs = append $dirs (printf "/storage-%s-meta" $store) -}}
{{- end -}}
{{- end -}}
{{- join " " $dirs -}}
{{- end -}}

{{/* volumeMounts for the filesystem/metadata volumes (main + volume-init). No leading/trailing newline. */}}
{{- define "buildbarn.storage.fsVolumeMounts" -}}
{{- $root := . -}}
{{- $lines := list -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" $root) -}}
{{- $s := index $root.Values.storage.persistence $store -}}
{{- if ne $s.backend "blockDevice" -}}
{{- $lines = append $lines (printf "- mountPath: /storage-%s\n  name: %s" $store $store) -}}
{{- else if eq $s.blockDevice.keyLocationMap "file" -}}
{{- $lines = append $lines (printf "- mountPath: /storage-%s-meta\n  name: %s-meta" $store $store) -}}
{{- end -}}
{{- end -}}
{{- join "\n" $lines -}}
{{- end -}}

{{/* volumeDevices for raw block PVCs (pvc mode: main + device-chown init). No leading/trailing newline. */}}
{{- define "buildbarn.storage.volumeDevices" -}}
{{- $root := . -}}
{{- $lines := list -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" $root) -}}
{{- $s := index $root.Values.storage.persistence $store -}}
{{- if eq $s.backend "blockDevice" -}}
{{- $lines = append $lines (printf "- devicePath: /dev/bb/%s\n  name: %s-blocks" $store $store) -}}
{{- end -}}
{{- end -}}
{{- join "\n" $lines -}}
{{- end -}}

{{/*
volumeMounts that bind-mount raw block device NODES (hostPath mode only). Kubernetes
`volumeDevices` can only reference a PVC/ephemeral source, never hostPath, so a
node-local device (e.g. an LVM LV from partition_ephemeral_disks) is bind-mounted as a
device-node volumeMount instead. Opening it also needs a privileged container (the
device cgroup only allowlists PVC-attached devices). No leading/trailing newline.
*/}}
{{- define "buildbarn.storage.blockDeviceMounts" -}}
{{- $root := . -}}
{{- $lines := list -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" $root) -}}
{{- $s := index $root.Values.storage.persistence $store -}}
{{- if eq $s.backend "blockDevice" -}}
{{- $lines = append $lines (printf "- mountPath: /dev/bb/%s\n  name: %s-blocks" $store $store) -}}
{{- end -}}
{{- end -}}
{{- join "\n" $lines -}}
{{- end -}}

{{/* Shell script for the volume-init container: prepare each filesystem/metadata dir. Column 0. */}}
{{/*
Prepare the filesystem-backed store directories. In hostPath mode this runs as
root and chowns first: the kubelet creates a DirectoryOrCreate hostPath as
root:root 0755, and fsGroup is not applied to hostPath volumes, so the non-root
storage container (and an unprivileged init container) cannot write into it.
pvc and emptyDir volumes do get fsGroup, so there the mkdir runs unprivileged.
*/}}
{{- define "buildbarn.storage.volumeInitScript" -}}
set -eu
{{- $hostPath := eq .Values.storage.persistence.mode "hostPath" -}}
{{- $pod := .Values.security.pod -}}
{{- $uid := ternary 65534 $pod.runAsUser (kindIs "invalid" $pod.runAsUser) -}}
{{- $gid := ternary 65534 $pod.runAsGroup (kindIs "invalid" $pod.runAsGroup) -}}
{{- $casNoFs := and (eq .Values.storage.persistence.cas.backend "blockDevice") (ne .Values.storage.persistence.cas.blockDevice.keyLocationMap "file") }}
# Pre-CDC CAS stored raw bytes and pre-CDC AC/ISCC/FSAC stored unsuffixed
# protobufs; CDC stores compressed chunks and SHA256-suffixed records. Refuse
# legacy files across all stores before creating any CDC directory.
{{- range $store := splitList " " (include "buildbarn.storage.storeList" .) }}
{{- if ne $store "cms" }}
{{- $s := index $.Values.storage.persistence $store }}
{{- if or (ne $s.backend "blockDevice") (eq $s.blockDevice.keyLocationMap "file") }}
{{- $dir := ternary (printf "/storage-%s-meta" $store) (printf "/storage-%s" $store) (eq $s.backend "blockDevice") }}
if [ -e {{ $dir }}/{{ $store }}-keys.db ] || [ -L {{ $dir }}/{{ $store }}-keys.db ] || [ -e {{ $dir }}/{{ $store }}-blocks.db ] || [ -L {{ $dir }}/{{ $store }}-blocks.db ] || [ -e {{ $dir }}/persistent_state ] || [ -L {{ $dir }}/persistent_state ]; then
  echo 'Pre-CDC {{ upper $store }} files detected in {{ $dir }}. Stop all cache clients and storage, snapshot the old cache if rollback is required, then explicitly retire the legacy {{ upper $store }} files before upgrading. No data has been removed. See docs/buildbarn-storage-model.md#storage-format-cutover-and-rollback' >&2
  exit 1
fi
{{- end }}
{{- end }}
{{- end }}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" .) }}
{{- $s := index $.Values.storage.persistence $store }}
{{- if or (ne $s.backend "blockDevice") (eq $s.blockDevice.keyLocationMap "file") }}
{{- $dir := ternary (printf "/storage-%s-meta" $store) (printf "/storage-%s" $store) (eq $s.backend "blockDevice") }}
{{- if $hostPath }}
chown {{ $uid }}:{{ $gid }} {{ $dir }}
{{- end }}
{{- if ne $store "cms" }}
mkdir -p {{ $dir }}/cdc-v1
chmod 0700 {{ $dir }}/cdc-v1
{{- if $hostPath }}
chown {{ $uid }}:{{ $gid }} {{ $dir }}/cdc-v1
{{- end }}
mkdir -p {{ $dir }}/cdc-v1/persistent_state
chmod 0700 {{ $dir }}/cdc-v1/persistent_state
{{- if $hostPath }}
chown {{ $uid }}:{{ $gid }} {{ $dir }}/cdc-v1/persistent_state
{{- end }}
{{- else }}
mkdir -p {{ $dir }}/persistent_state
chmod 0700 {{ $dir }}/persistent_state
{{- if $hostPath }}
chown {{ $uid }}:{{ $gid }} {{ $dir }}/persistent_state
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- if and (eq .Values.storage.persistence.cms.backend "sharedCas") (not $casNoFs) (eq .Values.storage.persistence.cms.keyLocationMap.type "blockDevice") }}
{{- $sharedCasDir := ternary "/storage-cas-meta" "/storage-cas" (eq .Values.storage.persistence.cas.backend "blockDevice") }}
mkdir -p {{ $sharedCasDir }}/cdc-v1/cms_persistent_state
chmod 0700 {{ $sharedCasDir }}/cdc-v1/cms_persistent_state
{{- if $hostPath }}
chown {{ $uid }}:{{ $gid }} {{ $sharedCasDir }}/cdc-v1/cms_persistent_state
{{- end }}
{{- end }}
{{- end -}}

{{/*
securityContext for the volume-init container. hostPath mode needs root plus
CHOWN/FOWNER to take ownership of the kubelet-created directory; every other
mode runs unprivileged as the storage uid.
*/}}
{{- define "buildbarn.storage.volumeInitSecurityContext" -}}
{{- if eq .Values.storage.persistence.mode "hostPath" }}
allowPrivilegeEscalation: false
privileged: false
readOnlyRootFilesystem: true
runAsNonRoot: false
runAsUser: 0
capabilities:
  drop:
    - ALL
  add:
    - CHOWN
    - FOWNER
    - DAC_OVERRIDE
{{- else }}
{{- include "buildbarn.containerSecurityContext" . }}
{{- end }}
{{- end -}}

{{/* PVC volumeClaimTemplates for mode=pvc. No leading/trailing newline. */}}
{{- define "buildbarn.storage.volumeClaimTemplates" -}}
{{- $root := . -}}
{{- $lines := list -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" $root) -}}
{{- $s := index $root.Values.storage.persistence $store -}}
{{- if ne $s.backend "blockDevice" -}}
{{- $lines = append $lines (printf "- metadata:\n    name: %s\n  spec:\n    accessModes:\n      - ReadWriteOnce\n    storageClassName: %s\n    resources:\n      requests:\n        storage: %s" $store (toString $s.storageClassName) (toString $s.size)) -}}
{{- else -}}
{{- $lines = append $lines (printf "- metadata:\n    name: %s-blocks\n  spec:\n    accessModes:\n      - ReadWriteOnce\n    volumeMode: Block\n    storageClassName: %s\n    resources:\n      requests:\n        storage: %s" $store (toString $s.blockDevice.storageClassName) (toString $s.blockDevice.size)) -}}
{{- if eq $s.blockDevice.keyLocationMap "file" -}}
{{- $lines = append $lines (printf "- metadata:\n    name: %s-meta\n  spec:\n    accessModes:\n      - ReadWriteOnce\n    storageClassName: %s\n    resources:\n      requests:\n        storage: %s" $store (toString $s.blockDevice.metadata.storageClassName) (toString $s.blockDevice.metadata.size)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- join "\n" $lines -}}
{{- end -}}

{{/* Pod-level `volumes:` entries for non-pvc modes (emptyDir/hostPath), incl. hostPath block/meta. No leading/trailing newline. */}}
{{- define "buildbarn.storage.podStoreVolumes" -}}
{{- $root := . -}}
{{- $mode := $root.Values.storage.persistence.mode -}}
{{- $lines := list -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" $root) -}}
{{- $s := index $root.Values.storage.persistence $store -}}
{{- if ne $s.backend "blockDevice" -}}
{{- if eq $mode "emptyDir" -}}
{{- if $s.emptyDir.sizeLimit -}}
{{- $lines = append $lines (printf "- name: %s\n  emptyDir:\n    sizeLimit: %s" $store (quote (toString $s.emptyDir.sizeLimit))) -}}
{{- else -}}
{{- $lines = append $lines (printf "- name: %s\n  emptyDir:\n    {}" $store) -}}
{{- end -}}
{{- else if eq $mode "hostPath" -}}
{{- $lines = append $lines (printf "- name: %s\n  hostPath:\n    path: %s\n    type: %s" $store (quote (toString $s.hostPath.path)) (toString $s.hostPath.type)) -}}
{{- end -}}
{{- else if eq $mode "hostPath" -}}
{{- $dev := required (printf "storage.persistence.%s.blockDevice.hostPath.devicePath is required for backend=blockDevice with mode=hostPath" $store) $s.blockDevice.hostPath.devicePath -}}
{{- $lines = append $lines (printf "- name: %s-blocks\n  hostPath:\n    path: %s\n    type: BlockDevice" $store (quote (toString $dev))) -}}
{{- if eq $s.blockDevice.keyLocationMap "file" -}}
{{- $mp := required (printf "storage.persistence.%s.blockDevice.metadata.hostPath.path is required for keyLocationMap=file with mode=hostPath" $store) $s.blockDevice.metadata.hostPath.path -}}
{{- $lines = append $lines (printf "- name: %s-meta\n  hostPath:\n    path: %s\n    type: %s" $store (quote (toString $mp)) (toString $s.blockDevice.metadata.hostPath.type)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- join "\n" $lines -}}
{{- end -}}

{{/* Pod securityContext for storage volumes and raw device group access. Column 0. */}}
{{- define "buildbarn.storage.podSecurityContext" -}}
{{- $pod := .Values.security.pod -}}
{{- $bd := .Values.storage.persistence.blockDevice }}
securityContext:
  runAsNonRoot: {{ $pod.runAsNonRoot }}
  {{- if not (kindIs "invalid" $pod.runAsUser) }}
  runAsUser: {{ $pod.runAsUser }}
  {{- end }}
  {{- if not (kindIs "invalid" $pod.runAsGroup) }}
  runAsGroup: {{ $pod.runAsGroup }}
  {{- end }}
  {{- if not (kindIs "invalid" $bd.fsGroup) }}
  fsGroup: {{ $bd.fsGroup }}
  fsGroupChangePolicy: OnRootMismatch
  {{- end }}
  {{- if (include "buildbarn.storage.anyBlock" .) }}
  {{- with $bd.supplementalGroups }}
  supplementalGroups:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- end }}
  seccompProfile:
    type: {{ $pod.seccompProfile.type }}
{{- end -}}

{{/* Privileged-lite init container that chowns raw device nodes (deviceAccess=chownInit). Column 0. */}}
{{- define "buildbarn.storage.deviceChownInit" -}}
{{- $bd := .Values.storage.persistence.blockDevice }}
{{- $pod := .Values.security.pod -}}
{{- $uid := ternary 65534 $pod.runAsUser (kindIs "invalid" $pod.runAsUser) -}}
{{- $gid := ternary 65534 $pod.runAsGroup (kindIs "invalid" $pod.runAsGroup) -}}
- name: device-chown
  image: {{ include "buildbarn.imageString" (dict "root" . "name" "images.busybox" "image" .Values.images.busybox.image) | quote }}
  imagePullPolicy: {{ .Values.images.busybox.pullPolicy }}
  command:
    - sh
    - -c
    - |
      set -eu
      for dev in {{ range $store := splitList " " (include "buildbarn.storage.storeList" .) }}{{ $s := index $.Values.storage.persistence $store }}{{ if eq $s.backend "blockDevice" }}/dev/bb/{{ $store }} {{ end }}{{ end }}; do
        if [ -b "$dev" ]; then
          chown {{ $uid }}:{{ $gid }} "$dev"
          chmod 0600 "$dev"
        fi
      done
  resources:
    {{- toYaml .Values.storage.initResources | nindent 4 }}
  {{- if $bd.deviceInit.securityContext }}
  securityContext:
    {{- toYaml $bd.deviceInit.securityContext | nindent 4 }}
  {{- else }}
  securityContext:
    runAsUser: 0
    runAsNonRoot: false
    allowPrivilegeEscalation: {{ $bd.deviceInit.privileged }}
    readOnlyRootFilesystem: true
    capabilities:
      drop:
        - ALL
      add:
        - CHOWN
        - FOWNER
        - DAC_OVERRIDE
    privileged: {{ $bd.deviceInit.privileged }}
  {{- end }}
  {{- if eq .Values.storage.persistence.mode "hostPath" }}
  volumeMounts:
    {{- include "buildbarn.storage.blockDeviceMounts" . | nindent 4 }}
  {{- else }}
  volumeDevices:
    {{- include "buildbarn.storage.volumeDevices" . | nindent 4 }}
  {{- end }}
{{- end -}}

{{/*
buildbarn.frontendReadCachingBackend renders the frontend's read-through CAS
cache as a jsonnet object.

Defined once and included at two indents — with and without the existence
cache wrapping it — because splicing the two conditionals together inline
produced valid but ragged jsonnet, and these files are read and edited by hand
in the config editor.
*/}}
{{/*
The half of a scheduler actionRouter body that is the same whichever
platformKeyExtractor precedes it: how actions are grouped for fairness, and how
their initial size class and timeouts are decided. Factored out because
`demultiplexing` repeats a router body per backend plus once more for the
catch-all, and three copies of the size-class analyzer would drift.
*/}}
{{- define "buildbarn.schedulerRouterTail" -}}
invocationKeyExtractors: [
  { correlatedInvocationsId: {} },
  { toolInvocationId: {} },
],
{{ include "buildbarn.schedulerSizeClassAnalyzer" . }}
{{- end -}}

{{- define "buildbarn.schedulerSizeClassAnalyzer" -}}
initialSizeClassAnalyzer: {
  defaultExecutionTimeout: {{ .Values.scheduler.defaultExecutionTimeout | quote }},
  maximumExecutionTimeout: {{ .Values.scheduler.maximumExecutionTimeout | quote }},
  {{- if include "buildbarn.sizeClassAnalysisEnabled" . }}
  feedbackDriven: {
    failureCacheDuration: {{ .Values.scheduler.sizeClassAnalysis.failureCacheDuration | quote }},
    historySize: {{ .Values.scheduler.sizeClassAnalysis.historySize }},
    pageRank: {
      acceptableExecutionTimeIncreaseExponent: {{ .Values.scheduler.sizeClassAnalysis.pageRank.acceptableExecutionTimeIncreaseExponent }},
      smallerSizeClassExecutionTimeoutMultiplier: {{ .Values.scheduler.sizeClassAnalysis.pageRank.smallerSizeClassExecutionTimeoutMultiplier }},
      minimumExecutionTimeout: {{ .Values.scheduler.sizeClassAnalysis.pageRank.minimumExecutionTimeout | quote }},
      maximumConvergenceError: {{ .Values.scheduler.sizeClassAnalysis.pageRank.maximumConvergenceError }},
    },
  },
  {{- end }}
},
{{- end -}}

{{/*
REv2 platform properties, in the order the scheduler demands. platform.NewKey
REJECTS an unsorted platform with InvalidArgument rather than sorting it, so a
misordered list stops the scheduler starting; validate.yaml fails the install
first, and this renders what it validated.
*/}}
{{- define "buildbarn.platformProperties" -}}
properties: [
  {{- range . }}
  { name: {{ .name | quote }}, value: {{ .value | quote }} },
  {{- end }}
],
{{- end -}}

{{- define "buildbarn.frontendReadCachingBackend" -}}
{
  readCaching: {
    slow: common.blobstore.contentAddressableStorage.chunkStorage,
    fast: {
      'local': {
        keyLocationMap: {
          inMemory: {
            entries: {{ int64 .Values.frontend.readCache.keyLocationMapInMemoryEntries }},
          },
          maximumGetAttempts: 16,
          maximumPutAttempts: 64,
        },
        oldBlocks: {{ .Values.frontend.readCache.oldBlocks }},
        currentBlocks: {{ .Values.frontend.readCache.currentBlocks }},
        newBlocks: {{ .Values.frontend.readCache.newBlocks }},
        blocksOnBlockDevice: {
          source: {
            file: {
              path: '{{ .Values.frontend.readCache.mountPath }}/blocks',
              sizeBytes: {{ .Values.frontend.readCache.blocksSizeGi }} * 1024 * 1024 * 1024,
            },
          },
          spareBlocks: {{ .Values.frontend.readCache.spareBlocks }},
        },
      },
    },
    replicator: { deduplicating: { 'local': {} } },
  },
}
{{- end }}

{{/*
In-cluster mutual TLS (security.grpcMtls). Four settings in two protobuf
messages, rendered from one switch — see the values.yaml block for why.

Every helper here emits jsonnet with no leading indentation and no trailing
newline, so call sites use `{{ include "..." $ | indent N | trim }}` and stay
readable in the rendered file.
*/}}

{{/* The jsonnet expression yielding the CA PEM: an inline string or an importstr. */}}
{{- define "buildbarn.mtlsCaExpression" -}}
{{- $m := .Values.security.grpcMtls -}}
{{- if $m.certificateAuthoritiesFile -}}
importstr {{ $m.certificateAuthoritiesFile | quote }}
{{- else -}}
{{ $m.certificateAuthorities | toJson }}
{{- end -}}
{{- end -}}

{{/*
`tls` for a gRPC CLIENT — the dialling half. Absent when mTLS is off: there is
no enable flag on tls.ClientConfiguration, the presence of the block IS the
switch.
*/}}
{{- define "buildbarn.mtlsClientTls" -}}
{{- $m := .Values.security.grpcMtls -}}
{{- if $m.enabled -}}
tls: {
  {{- with .serverName }}
  serverName: {{ . | quote }},
  {{- end }}
  clientKeyPair: {
    files: {
      certificatePath: '{{ $m.mountPath }}/{{ $m.certificatePath }}',
      privateKeyPath: '{{ $m.mountPath }}/{{ $m.privateKeyPath }}',
      refreshInterval: {{ $m.refreshInterval | quote }},
    },
  },
  serverCertificateAuthorities: {{ include "buildbarn.mtlsCaExpression" . }},
  {{- with $m.cipherSuites }}
  cipherSuites: {{ toJson . }},
  {{- end }}
},
{{- end -}}
{{- end -}}

{{/*
`tls` for a gRPC SERVER — the listening half. This alone is ONE-WAY TLS:
tls.ServerConfiguration carries only serverKeyPair and cipherSuites, so nothing
here checks the caller. The check is the authenticationPolicy below.
*/}}
{{- define "buildbarn.mtlsServerTls" -}}
{{- $m := .Values.security.grpcMtls -}}
{{- if $m.enabled -}}
tls: {
  serverKeyPair: {
    files: {
      certificatePath: '{{ $m.mountPath }}/{{ $m.certificatePath }}',
      privateKeyPath: '{{ $m.mountPath }}/{{ $m.privateKeyPath }}',
      refreshInterval: {{ $m.refreshInterval | quote }},
    },
  },
  {{- with $m.cipherSuites }}
  cipherSuites: {{ toJson . }},
  {{- end }}
},
{{- end -}}
{{- end -}}

{{/*
The whole `authenticationPolicy: { ... },` field for one gRPC server entry —
field name included, so the common `allow` case stays on one line and a
mutual-TLS policy can span several without the call site caring which.

`compact` picks the one-line `{ allow: {} }` spelling. It exists purely so
this helper reproduces each file's EXISTING formatting: adopting it must not
rewrite a ConfigMap, because that would roll every pod on upgrade — and for
the worker ConfigMap, every operator-managed pool with rolloutOnChange.
Takes (dict "root" $ "config" <the value block> "path" "<values path, for errors>").

mode "" follows security.grpcMtls: tlsClientCertificate when it is enabled,
allow when it is not. Naming a mode explicitly overrides that, which is how a
staged rollout keeps one port open while certificates reach its callers.

`deny` is a STRING in grpc.proto (the message returned), not an empty message —
unlike the authorizer `deny` used elsewhere in these files.
*/}}
{{- define "buildbarn.authenticationPolicy" -}}
{{- $root := .root -}}
{{- $cfg := .config -}}
{{- $path := .path -}}
{{- $compact := .compact -}}
{{- $m := $root.Values.security.grpcMtls -}}
{{- $mode := $cfg.mode -}}
{{- if not $mode -}}
{{- $mode = ternary "mtls" "allow" $m.enabled -}}
{{- end -}}
{{- if eq $mode "allow" -}}
{{- if $compact -}}
authenticationPolicy: { allow: {} },
{{- else -}}
authenticationPolicy: {
  allow: {},
},
{{- end -}}
{{- else if eq $mode "deny" -}}
{{- if $compact -}}
authenticationPolicy: { deny: {{ $cfg.denyMessage | default "This endpoint is closed by chart configuration" | quote }} },
{{- else -}}
authenticationPolicy: {
  deny: {{ $cfg.denyMessage | default "This endpoint is closed by chart configuration" | quote }},
},
{{- end -}}
{{- else if eq $mode "mtls" -}}
{{- if not $m.enabled -}}
{{- fail (printf "%s.mode=mtls requires security.grpcMtls.enabled=true" $path) -}}
{{- end -}}
authenticationPolicy: {
  tlsClientCertificate: {
    clientCertificateAuthorities: {{ include "buildbarn.mtlsCaExpression" $root }},
    validationJmespathExpression: { expression: {{ $m.validationExpression | quote }} },
    metadataExtractionJmespathExpression: { expression: {{ $m.metadataExtractionExpression | quote }} },
  },
},
{{- else if eq $mode "custom" -}}
authenticationPolicy: {
{{ required (printf "%s.custom is required when mode=custom" $path) $cfg.custom | indent 2 }}
},
{{- else -}}
{{- fail (printf "%s.mode must be one of allow, deny, mtls, custom (or \"\" to follow security.grpcMtls)" $path) -}}
{{- end -}}
{{- end -}}

{{/*
HTTP variant. http.server.AuthenticationPolicy has no tlsClientCertificate arm
at all, so an admin HTTP port cannot do mutual TLS however the mesh is
configured; mode "" stays `allow` there even when grpcMtls is on.
*/}}
{{- define "buildbarn.httpAuthenticationPolicy" -}}
{{- $cfg := .config -}}
{{- $path := .path -}}
{{- $compact := .compact -}}
{{- $mode := $cfg.mode | default "allow" -}}
{{- if eq $mode "allow" -}}
{{- if $compact -}}
authenticationPolicy: { allow: {} },
{{- else -}}
authenticationPolicy: {
  allow: {},
},
{{- end -}}
{{- else if eq $mode "deny" -}}
{{- if $compact -}}
authenticationPolicy: { deny: {{ $cfg.denyMessage | default "This endpoint is closed by chart configuration" | quote }} },
{{- else -}}
authenticationPolicy: {
  deny: {{ $cfg.denyMessage | default "This endpoint is closed by chart configuration" | quote }},
},
{{- end -}}
{{- else if eq $mode "custom" -}}
authenticationPolicy: {
{{ required (printf "%s.custom is required when mode=custom" $path) $cfg.custom | indent 2 }}
},
{{- else -}}
{{- fail (printf "%s.mode must be one of allow, deny, custom — http.server.AuthenticationPolicy has no tlsClientCertificate arm" $path) -}}
{{- end -}}
{{- end -}}

{{- define "buildbarn.mtlsVolumeMount" -}}
{{- if .Values.security.grpcMtls.enabled }}
- name: buildbarn-mtls
  readOnly: true
  mountPath: {{ .Values.security.grpcMtls.mountPath | quote }}
{{- end }}
{{- end -}}

{{- define "buildbarn.mtlsVolume" -}}
{{- if .Values.security.grpcMtls.enabled }}
- name: buildbarn-mtls
  secret:
    secretName: {{ required "security.grpcMtls.secretName is required when security.grpcMtls.enabled is true" .Values.security.grpcMtls.secretName | quote }}
{{- end }}
{{- end -}}

{{/*
Return a JSON list of capacity diagnostics for enabled stores. This is shared by
validate.yaml (fatal when requested) and NOTES (warnings otherwise). Disk records
occupy 66 bytes; RAM records use the configured entry count. Device sizes for
hostPath are documentary: Helm cannot discover the actual node device capacity.
*/}}
{{- define "buildbarn.storage.indexSizingDiagnostics" -}}
{{- $messages := list -}}
{{- $klm := .Values.storage.keyLocationMapSizing -}}
{{- $ratio := $klm.minimumRatio | float64 -}}
{{- range $store := list "cas" "cms" "ac" "iscc" "fsac" -}}
{{- $s := index $.Values.storage.persistence $store -}}
{{- if or (eq $store "cas") (eq $store "cms") (eq $store "ac") $s.enabled -}}
{{- $isBlock := eq $s.backend "blockDevice" -}}
{{- $casNoFs := and (eq $.Values.storage.persistence.cas.backend "blockDevice") (ne $.Values.storage.persistence.cas.blockDevice.keyLocationMap "file") -}}
{{- $isCmsInMem := and (eq $store "cms") (eq $s.backend "sharedCas") $casNoFs -}}
{{- $data := add (int $s.oldBlocks) (int $s.currentBlocks) (int $s.newBlocks) -}}
{{- $total := ternary $data (add $data (int $s.spareBlocks)) $isCmsInMem -}}
{{- $avg := index $klm.averageObjectSizeBytes $store | float64 -}}
{{- if and $isBlock (not $s.blockDevice.size) -}}
{{- $messages = append $messages (printf "storage.persistence.%s: key-location map capacity cannot be checked without storage.persistence.%s.blockDevice.size; set it to the actual device capacity." $store $store) -}}
{{- else if or (le $avg 0.0) (le $ratio 0.0) (le $data 0) (le $total 0) -}}
{{- $messages = append $messages (printf "storage.persistence.%s: key-location map capacity requires positive averageObjectSizeBytes.%s, minimumRatio, and data/total block counts." $store $store) -}}
{{- else if and $isBlock (not (include "buildbarn.storage.quantityBytes" $s.blockDevice.size)) -}}
{{- /* Report, never fail: this helper also feeds NOTES, and a device size the
       chart accepted before (375G, a byte count) must not start failing an
       upgrade that leaves keyLocationMapSizing.validate off. */ -}}
{{- $messages = append $messages (printf "storage.persistence.%s: key-location map capacity cannot be checked because storage.persistence.%s.blockDevice.size (%v) is not a whole-byte Kubernetes quantity." $store $store $s.blockDevice.size) -}}
{{- else -}}
{{- $deviceMi := 0.0 -}}
{{- if $isBlock -}}
{{- /* Any quantity spelling the API server accepts: 700Gi, 375G, 0.5Ti, bytes. */ -}}
{{- $deviceMi = divf (include "buildbarn.storage.quantityBytes" $s.blockDevice.size | float64) 1048576.0 -}}
{{- else if $isCmsInMem -}}
{{- $deviceMi = divf (mulf ($data | float64) ($s.blocksInMemoryBlockSizeBytes | float64)) 1048576.0 -}}
{{- else -}}
{{- $deviceMi = mul (int $s.blocksSizeGi) 1024 | float64 -}}
{{- end -}}
{{- $usableMi := divf (mulf $deviceMi ($data | float64)) ($total | float64) -}}
{{- $maxObjects := divf (mulf $usableMi 1048576.0) $avg -}}
{{- $entries := 0.0 -}}
{{- $knob := "" -}}
{{- $configured := 0.0 -}}
{{- $disk := false -}}
{{- if $isBlock -}}
{{- if eq $s.blockDevice.keyLocationMap "file" -}}
{{- $configured = $s.blockDevice.metadata.keyLocationMapSizeMi | float64 -}}
{{- $knob = "blockDevice.metadata.keyLocationMapSizeMi" -}}
{{- $disk = true -}}
{{- else -}}
{{- $configured = $s.blockDevice.keyLocationMapInMemoryEntries | float64 -}}
{{- $knob = "blockDevice.keyLocationMapInMemoryEntries" -}}
{{- end -}}
{{- else if eq $store "cas" -}}
{{- $configured = $s.keyLocationMapSizeMi | float64 -}}
{{- $knob = "keyLocationMapSizeMi" -}}
{{- $disk = true -}}
{{- else if and (eq $s.keyLocationMap.type "blockDevice") (not $isCmsInMem) -}}
{{- $configured = $s.keyLocationMap.sizeMi | float64 -}}
{{- $knob = "keyLocationMap.sizeMi" -}}
{{- $disk = true -}}
{{- else -}}
{{- $configured = $s.keyLocationMap.entries | float64 -}}
{{- $knob = "keyLocationMap.entries" -}}
{{- end -}}
{{- $entries = $configured -}}
{{- if $disk -}}
{{- $entries = divf (mulf $configured 1048576.0) 66.0 -}}
{{- end -}}
{{- $required := mulf $ratio $maxObjects -}}
{{- if lt $entries $required -}}
{{- $remedy := printf "Set storage.persistence.%s.%s to at least %.0f entries, or reduce the blocks capacity." $store $knob (ceil $required) -}}
{{- if $disk -}}
{{- $requiredMi := ceil (divf (mulf $required 66.0) 1048576.0) -}}
{{- $remedy = printf "Set storage.persistence.%s.%s to at least %.0f MiB (66 bytes per disk record), or reduce the blocks capacity. RAM entry settings do not size this file index." $store $knob $requiredMi -}}
{{- end -}}
{{- $messages = append $messages (printf "storage.persistence.%s: key-location map is too small for its blocks device. %s=%.0f indexes %.0f objects, but %.0f MiB usable (%d of %d blocks) at storage.keyLocationMapSizing.averageObjectSizeBytes.%s=%.0f can hold %.0f objects — that is %.2fx, below the required %vx. Once the table saturates, blobs may become unreachable. %s" $store $knob $configured $entries $usableMi $data $total $store $avg $maxObjects (divf $entries $maxObjects) $klm.minimumRatio $remedy) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toJson $messages -}}
{{- end -}}

{{/* Names of enabled chart-generated stores without a persistent index/state.
     A raw CAS without a filesystem forces its shared CMS into memory too. */}}
{{- define "buildbarn.storage.volatileStores" -}}
{{- $stores := list -}}
{{- $cas := .Values.storage.persistence.cas -}}
{{- $casNoFs := and (eq $cas.backend "blockDevice") (ne $cas.blockDevice.keyLocationMap "file") -}}
{{- range $name := list "cas" "cms" "ac" "iscc" "fsac" -}}
{{- $s := index $.Values.storage.persistence $name -}}
{{- if or (has $name (list "cas" "cms" "ac")) $s.enabled -}}
{{- $volatile := false -}}
{{- if eq $s.backend "blockDevice" -}}
{{- $volatile = ne $s.blockDevice.keyLocationMap "file" -}}
{{- else if ne $name "cas" -}}
{{- $volatile = or (ne $s.keyLocationMap.type "blockDevice") (and (eq $name "cms") (eq $s.backend "sharedCas") $casNoFs) -}}
{{- end -}}
{{- if $volatile -}}
{{- $stores = append $stores (upper $name) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toJson $stores -}}
{{- end -}}

{{/*
Chart-default hostPath directory of a filesystem store. It must stay equal to
storage.persistence.<store>.hostPath.path in values.yaml: the hostPath guard in
validate.yaml uses it to tell an untouched default from a chosen path.
*/}}
{{- define "buildbarn.storage.defaultHostPath" -}}
/mnt/stateful_partition/kube-ephemeral-ssd/buildbarn-storage/{{ . }}
{{- end -}}

{{/*
JSON list of StorageClass mismatches between the claim templates rendered in
mode=pvc. NOTES prints them as warnings. A raw block store's blocks and its
companion metadata claim must share a lifecycle, and every filesystem store has
its own storageClassName that does not follow the CAS setting.
*/}}
{{- define "buildbarn.storage.storageClassDiagnostics" -}}
{{- $messages := list -}}
{{- $p := .Values.storage.persistence -}}
{{- if eq $p.mode "pvc" -}}
{{- $casRaw := eq $p.cas.backend "blockDevice" -}}
{{- $casClass := toString (default "" (ternary $p.cas.blockDevice.storageClassName $p.cas.storageClassName $casRaw)) -}}
{{- $casKnob := ternary "storage.persistence.cas.blockDevice.storageClassName" "storage.persistence.cas.storageClassName" $casRaw -}}
{{- range $store := splitList " " (include "buildbarn.storage.storeList" .) -}}
{{- $s := index $p $store -}}
{{- if eq $s.backend "blockDevice" -}}
{{- $blocksClass := toString (default "" $s.blockDevice.storageClassName) -}}
{{- $metaClass := toString (default "" $s.blockDevice.metadata.storageClassName) -}}
{{- if and (eq $s.blockDevice.keyLocationMap "file") (ne $blocksClass $metaClass) -}}
{{- $messages = append $messages (printf "storage.persistence.%s.blockDevice.storageClassName is %s but storage.persistence.%s.blockDevice.metadata.storageClassName is %s. The metadata claim holds this store's index and checkpoint state. If the two classes do not lose their volumes together, an index that outlives its blocks reports blobs that no longer exist. Set both to one class unless their volumes share one lifecycle." $store (ternary "empty (the cluster default)" (quote $blocksClass) (eq $blocksClass "")) $store (ternary "empty (the cluster default)" (quote $metaClass) (eq $metaClass ""))) -}}
{{- end -}}
{{- else if ne $store "cas" -}}
{{- $class := toString (default "" $s.storageClassName) -}}
{{- if ne $class $casClass -}}
{{- $messages = append $messages (printf "storage.persistence.%s.storageClassName is %s but %s is %s. Each store has its own storageClassName; setting it for CAS does not change AC, ISCC, FSAC or a dedicated CMS. A claim keeps the class it was created with, and a class that does not exist in the cluster leaves the claim and its storage pod Pending." $store (ternary "empty (the cluster default)" (quote $class) (eq $class "")) $casKnob (ternary "empty (the cluster default)" (quote $casClass) (eq $casClass ""))) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- toJson $messages -}}
{{- end -}}

{{/*
Normalise a Kubernetes quantity to whole bytes so that two spellings of one
size compare equal (the API server stores 1024Mi as 1Gi and 1.5Gi as 1536Mi).
Accepts an integer or decimal mantissa followed by a binary suffix (Ki..Ei), a
decimal suffix (k..E), a non-negative decimal exponent (e9), or nothing.
Returns "" for anything else (milli-units, negative exponents, a fraction of a
byte, a value beyond int64); callers then fall back to comparing the strings.
*/}}
{{- define "buildbarn.storage.quantityBytes" -}}
{{- $q := toString . -}}
{{- $suffixPattern := "(Ki|Mi|Gi|Ti|Pi|Ei|k|M|G|T|P|E|[eE][0-9]{1,2})" -}}
{{- if regexMatch (printf "^(0|[1-9][0-9]*)(\\.[0-9]+)?%s?$" $suffixPattern) $q -}}
{{- $suffix := regexFind (printf "%s$" $suffixPattern) $q -}}
{{- $parts := splitList "." (trimSuffix $suffix $q) -}}
{{- $fraction := "" -}}
{{- if gt (len $parts) 1 -}}
{{- $fraction = index $parts 1 -}}
{{- end -}}
{{- /* value = digits x binary x 10^shift */ -}}
{{- $digits := regexReplaceAll "^0+" (printf "%s%s" (first $parts) $fraction) "" -}}
{{- $binary := index (dict "Ki" 1024 "Mi" 1048576 "Gi" 1073741824 "Ti" 1099511627776 "Pi" 1125899906842624 "Ei" 1152921504606846976) $suffix | default 1 | int64 -}}
{{- $exponent := index (dict "k" 3 "M" 6 "G" 9 "T" 12 "P" 15 "E" 18) $suffix | default 0 | int64 -}}
{{- if regexMatch "^[eE][0-9]+$" $suffix -}}
{{- $exponent = int64 (default "0" (regexReplaceAll "^[eE]0*" $suffix "")) -}}
{{- end -}}
{{- $shift := sub $exponent (len $fraction) -}}
{{- $max := 9223372036854775807 -}}
{{- $pow10 := list 1 10 100 1000 10000 100000 1000000 10000000 100000000 1000000000 10000000000 100000000000 1000000000000 10000000000000 100000000000000 1000000000000000 10000000000000000 100000000000000000 1000000000000000000 -}}
{{- if le (len $digits) 18 -}}
{{- $n := int64 (default "0" $digits) -}}
{{- if le $n (div $max $binary) -}}
{{- $value := mul $n $binary -}}
{{- if and (ge $shift 0) (le $shift 18) -}}
{{- if le $value (div $max (index $pow10 $shift)) -}}
{{- mul $value (index $pow10 $shift) -}}
{{- end -}}
{{- else if and (lt $shift 0) (ge $shift -18) -}}
{{- if eq (mod $value (index $pow10 (sub 0 $shift))) 0 -}}
{{- div $value (index $pow10 (sub 0 $shift)) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
JSON list of the differences between a live StatefulSet's volumeClaimTemplates
(.live) and the rendered ones (.rendered) that Kubernetes refuses to patch in
place: a claim name added or removed, the order changed, or storageClassName,
volumeMode or requested size changed for an existing name. Values are
normalised the way the API server stores them: an absent storageClassName is
empty, an absent volumeMode is Filesystem, and sizes compare as quantities.
*/}}
{{- define "buildbarn.storage.claimTemplateDifferences" -}}
{{- $sides := dict -}}
{{- $order := dict -}}
{{- range $side := list "live" "rendered" -}}
{{- $byName := dict -}}
{{- $names := list -}}
{{- range $claim := default (list) (index $ $side) -}}
{{- $meta := default (dict) (index $claim "metadata") -}}
{{- $spec := default (dict) (index $claim "spec") -}}
{{- $requests := default (dict) (index (default (dict) (index $spec "resources")) "requests") -}}
{{- $name := toString (default "" (index $meta "name")) -}}
{{- $names = append $names $name -}}
{{- /* The API server returns a quantity as a string. A rendered byte count
       written as a bare number parses as a float; print it without exponent. */ -}}
{{- $size := default "" (index $requests "storage") -}}
{{- if kindIs "float64" $size -}}
{{- if eq (floor $size) $size -}}
{{- $size = printf "%.0f" $size -}}
{{- end -}}
{{- end -}}
{{- $_ := set $byName $name (dict
      "storageClassName" (toString (default "" (index $spec "storageClassName")))
      "volumeMode" (toString (default "Filesystem" (index $spec "volumeMode")))
      "size" (toString $size)) -}}
{{- end -}}
{{- $_ := set $sides $side $byName -}}
{{- $_ := set $order $side (join "," $names) -}}
{{- end -}}
{{- $live := index $sides "live" -}}
{{- $rendered := index $sides "rendered" -}}
{{- $differences := list -}}
{{- range $name := sortAlpha (keys $rendered) -}}
{{- if not (hasKey $live $name) -}}
{{- $differences = append $differences (printf "claim template %q is added" $name) -}}
{{- end -}}
{{- end -}}
{{- range $name := sortAlpha (keys $live) -}}
{{- if not (hasKey $rendered $name) -}}
{{- $differences = append $differences (printf "claim template %q is removed" $name) -}}
{{- else -}}
{{- $l := index $live $name -}}
{{- $r := index $rendered $name -}}
{{- if ne $l.storageClassName $r.storageClassName -}}
{{- $differences = append $differences (printf "claim template %q storageClassName changes from %q to %q" $name $l.storageClassName $r.storageClassName) -}}
{{- end -}}
{{- if ne $l.volumeMode $r.volumeMode -}}
{{- $differences = append $differences (printf "claim template %q volumeMode changes from %q to %q" $name $l.volumeMode $r.volumeMode) -}}
{{- end -}}
{{- if ne $l.size $r.size -}}
{{- $liveBytes := include "buildbarn.storage.quantityBytes" $l.size -}}
{{- $renderedBytes := include "buildbarn.storage.quantityBytes" $r.size -}}
{{- if or (not $liveBytes) (not $renderedBytes) (ne $liveBytes $renderedBytes) -}}
{{- $differences = append $differences (printf "claim template %q requested size changes from %q to %q" $name $l.size $r.size) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- if and (not $differences) (ne (index $order "live") (index $order "rendered")) -}}
{{- $differences = append $differences (printf "claim templates are reordered from %q to %q" (index $order "live") (index $order "rendered")) -}}
{{- end -}}
{{- toJson $differences -}}
{{- end -}}

{{/*
"true" when an image reference carries an upstream Buildbarn date stamp from
before the CDC storage format. Upstream tags are <YYYYMMDD>T<hhmmss>Z-<commit>
and the first CDC builds are stamped 20261102. A tag without that stamp and a
digest-only reference cannot be classified and return "". This is the only
place the date rule lives; validate.yaml applies it to the release's own
images and to RbeWorker pins.
*/}}
{{- define "buildbarn.cdc.preCdcImage" -}}
{{- if regexMatch ":(20[01][0-9]{5}|202[0-5][0-9]{4}|2026(0[1-9]|10)[0-9]{2}|20261101)T" (toString .) -}}true{{- end -}}
{{- end -}}

{{/*
Regular expression matching a jsonnet or JSON object field named `.`: bare or
quoted, followed by `:`, `::`, `:::` or the merge forms `+:`, `+::`, `+:::`.
*/}}
{{- define "buildbarn.cdc.keyPattern" -}}
(^|[^a-zA-Z0-9_])["']?{{ . }}["']?[[:space:]]*\+?:
{{- end -}}

{{/*
Configuration text with comments removed, so a field name in a comment is not
read as configuration: block comments, // to end of line, and lines whose first
non-blank character is #.
*/}}
{{- define "buildbarn.cdc.stripComments" -}}
{{- regexReplaceAll "(?m)^[ \\t]*#.*$" (regexReplaceAll "(?m)//.*$" (regexReplaceAll "(?s)/\\*.*?\\*/" (toString .) "") "") "" -}}
{{- end -}}

{{/*
"true" when images.scheduler is upstream Buildbarn's bb-scheduler rather than
Hermetiq's fork. Upstream's parses its configuration strictly, so it rejects
the fork-only options: configuration reload, handover and the persistent
worker router.
*/}}
{{- define "buildbarn.upstreamSchedulerImage" -}}
{{- $repo := include "buildbarn.rewriteImageRepository" (dict "repository" .Values.images.scheduler.repository "registry" (default (dict) .Values.global).imageRegistry) -}}
{{- $digest := trimPrefix "@" (default "" .Values.images.scheduler.digest) -}}
{{- if or (eq .Values.images.scheduler.repository "ghcr.io/buildbarn/bb-scheduler") (hasSuffix "/buildbarn/bb-scheduler" $repo) (eq $digest "sha256:f8ff583267708354d2550e43c3b89c358d6e0c28fa5f4216521275b431db9fa8") -}}true{{- end -}}
{{- end -}}

{{/*
The scheduler's configuration reload interval, or "" when reload is off.
scheduler.configurationReloadInterval "auto" (the default) is 30s with
Hermetiq's scheduler image, which supports reload, and off with upstream's
or with a fork image built without CDC support (handover.cdcCompatibleFork
false). Any other value is used as given; "" turns reload off.
*/}}
{{- define "buildbarn.schedulerReloadInterval" -}}
{{- $interval := toString (default "" .Values.scheduler.configurationReloadInterval) -}}
{{- if eq $interval "auto" -}}
{{- if and (not (include "buildbarn.upstreamSchedulerImage" .)) .Values.scheduler.handover.cdcCompatibleFork -}}30s{{- end -}}
{{- else -}}
{{- $interval -}}
{{- end -}}
{{- end -}}

{{/*
A Kubernetes memory quantity ("3Gi", "512Mi", "2G", "1073741824") in bytes,
or "" when it isn't one.
*/}}
{{- define "buildbarn.quantityBytes" -}}
{{- $q := toString . -}}
{{- $match := regexFind "^[0-9]+(\\.[0-9]+)?(Ki|Mi|Gi|Ti|Pi|k|K|M|G|T|P)?$" $q -}}
{{- if $match -}}
{{- $number := regexFind "^[0-9]+(\\.[0-9]+)?" $q -}}
{{- $unit := trimPrefix $number $q -}}
{{- $scale := dict "" 1.0 "Ki" 1024.0 "Mi" 1048576.0 "Gi" 1073741824.0 "Ti" 1099511627776.0 "Pi" 1125899906842624.0 "k" 1000.0 "K" 1000.0 "M" 1000000.0 "G" 1000000000.0 "T" 1000000000000.0 "P" 1000000000000000.0 -}}
{{- printf "%.0f" (mulf (float64 $number) (index $scale $unit)) -}}
{{- end -}}
{{- end -}}

{{/*
A GOMEMLIMIT env entry for a Go container: goMemLimitPercent of the
container's resources.limits.memory, in MiB. Go reads its CPU limit from the
container's cgroup but not its memory limit, so without this the garbage
collector doesn't hold the heap under the limit and the container is
OOMKilled first. Empty when goMemLimitPercent is 0, the container has no
memory limit, or its env already sets GOMEMLIMIT (a map or a list of
name/value entries). Call with (dict "root" $ "resources" ... "env" ...).
*/}}
{{- define "buildbarn.goMemLimitEnv" -}}
{{- $percent := int (default 0 .root.Values.goMemLimitPercent) -}}
{{- $limit := ((.resources | default dict).limits | default dict).memory -}}
{{- $explicit := false -}}
{{- if kindIs "map" .env -}}
{{- $explicit = hasKey .env "GOMEMLIMIT" -}}
{{- else if kindIs "slice" .env -}}
{{- range .env -}}{{- if eq (toString .name) "GOMEMLIMIT" -}}{{- $explicit = true -}}{{- end -}}{{- end -}}
{{- end -}}
{{- if and (gt $percent 0) $limit (not $explicit) -}}
{{- $bytes := include "buildbarn.quantityBytes" $limit -}}
{{- if $bytes -}}
{{- $mib := div (mul (int64 $bytes) $percent) (mul 100 1048576) -}}
- name: GOMEMLIMIT
  value: {{ printf "%dMiB" $mib | quote }}
{{- end -}}
{{- end -}}
{{- end -}}
