{{- $namespace := include "buildbarn.namespace" . }}
{{- $are := .Values.config.actionCache.actionResultExpiring }}
{{- $deadlineTimeout := .Values.config.blobstore.deadlineEnforcing.timeout }}
{{- $cdc := .Values.config.contentAddressableStorage.cdcParameterCache }}
{{- $storageKeepalive := (default (dict) .Values.storage.grpcClient).keepalive }}
{{- $shardingExtra := include "buildbarn.shardingExtraEnabled" . }}
{{- $replication := include "buildbarn.replicationClientsEnabled" . }}
{{- if include "buildbarn.fullDeployment" . }}
{{- if .Values.security.grpcMtls.enabled }}
// Dialling half of the in-cluster mTLS hop to storage, shared by every shard
// client below. The listening half is storage.jsonnet's grpcServers `tls` plus
// its tlsClientCertificate authentication policy — a client key pair alone
// encrypts nothing the server is willing to accept, and a server `tls` alone
// checks nobody.
local storageClientTls = {
  {{ include "buildbarn.mtlsClientTls" . | indent 2 | trim }}
};

{{- end }}
local shardedStorage = {
  sharding: {
    shards: {
{{- range $i, $_ := until (int .Values.storage.replicas) }}
      "{{ $i }}": {
        backend: { grpc: { client: { address: '{{ include "buildbarn.storageName" $ }}-{{ $i }}.{{ include "buildbarn.storageName" $ }}.{{ $namespace }}:8981'{{ with $storageKeepalive }}, keepalive: {{ toJson . }}{{ end }} }{{ if $.Values.security.grpcMtls.enabled }} + storageClientTls{{ end }} } },
        weight: 1,
      },
{{- end }}
    },
  },
};

{{- if $shardingExtra }}

// storage.sharding.extraConfig: per component, extra fields merged into every
// sharding block. A component with an entry reads this file's
// withShardingExtra('<component>') instead of the file itself, so a component
// on a stock image never sees fields it does not know.
local shardingExtra = {{ toJson (default (dict) .Values.storage.sharding).extraConfig }};
local addShardingExtra(v, extra) =
  if std.isObject(v) then
    if std.objectHas(v, 'sharding') then v + { sharding+: extra }
    else { [k]: addShardingExtra(v[k], extra) for k in std.objectFields(v) }
  else if std.isArray(v) then [addShardingExtra(x, extra) for x in v]
  else v;
{{- end }}
{{- if $replication }}

// storage.replication: the components it lists keep every item on two shards.
// They read this file's withReplication('<component>') instead of the file
// itself, so a component on a stock image never sees fields it does not know.
local addReplication(v, component) =
  if std.isObject(v) then
    if std.objectHas(v, 'sharding') then v {
      sharding+: {
        replication: {{ include "buildbarn.replicationConfig" . }}[component],
        shards: {
          [key]: v.sharding.shards[key]{{ if ne (include "buildbarn.failureDomainSource" .) "none" }} {
            // Ask the shard for its failure domain on the connection that
            // already carries its storage traffic.
            failureDomain: { grpc: v.sharding.shards[key].backend.grpc.client },
          }{{ end }}
          for key in std.objectFields(v.sharding.shards)
        },
      },
    }
    else { [k]: addReplication(v[k], component) for k in std.objectFields(v) }
  else if std.isArray(v) then [addReplication(x, component) for x in v]
  else v;
{{- end }}

// Only return ActionResult messages for which all output files are still present
// in the Content Addressable Storage (CAS). Bazel requires this decorator, and it
// is what keeps an Action Cache hit from ever pointing at evicted CAS blobs.
local completenessCheckedActionCache = {
  completenessChecking: {
    backend: shardedStorage,
    maximumTotalTreeSizeBytes: 256 * 1024 * 1024,
  },
};
{{- end }}

{
{{- if include "buildbarn.fullDeployment" . }}
  blobstore: {
    contentAddressableStorage: {
{{- if $deadlineTimeout }}
      chunkStorage: {
        deadlineEnforcing: {
          timeout: {{ $deadlineTimeout | quote }},
          backend: shardedStorage,
        },
      },
      chunkMappingStorage: {
        chunkMappingValidating: {
          backend: {
            deadlineEnforcing: {
              timeout: {{ $deadlineTimeout | quote }},
              backend: shardedStorage,
            },
          },
        },
      },
{{- else }}
      chunkStorage: shardedStorage,
      chunkMappingStorage: {
        chunkMappingValidating: {
          backend: shardedStorage,
        },
      },
{{- end }}
      cdcParameterCache: {
        cacheSize: {{ int64 $cdc.cacheSize }},
        cacheDuration: {{ $cdc.cacheDuration | quote }},
        cacheReplacementPolicy: {{ $cdc.cacheReplacementPolicy | quote }},
      },
    },
{{- if $are.enabled }}
    // Hide ActionResults whose worker_completed_timestamp is older than
    // minimumValidity plus a jitter derived from that same timestamp, so every
    // target is rebuilt periodically. This is a FRESHNESS knob: correctness still comes
    // from completenessChecking underneath.
    actionCache: {
      actionResultExpiring: {
        minimumValidity: {{ $are.minimumValidity | quote }},
        maximumValidityJitter: {{ $are.maximumValidityJitter | quote }},
        // ALWAYS emitted. bb-storage calls CheckValid() on this field
        // unconditionally, so omitting it fails startup with
        // "Invalid minimum timestamp: proto: invalid nil Timestamp" — it is a
        // required field despite reading as optional in the proto.
        // The Unix epoch is the identity value: every ActionResult carrying a
        // real worker_completed_timestamp clears it, leaving minimumValidity as
        // the only constraint. Set config.actionCache.actionResultExpiring
        // .minimumTimestamp to flush the Action Cache.
        minimumTimestamp: {{ default "1970-01-01T00:00:00Z" $are.minimumTimestamp | quote }},
        backend: completenessCheckedActionCache,
      },
    },
{{- else }}
    actionCache: completenessCheckedActionCache,
{{- end }}
  },

  // ISCC and FSAC are NOT part of blobstore.BlobstoreConfiguration (which only
  // has CAS + AC). They are separate top-level stores consumed by bb-scheduler
  // (ISCC) and bb-worker (FSAC), so they live as their own common keys rather
  // than inside `blobstore` — otherwise configs that splat the whole
  // `common.blobstore` (e.g. browser.jsonnet) fail with "unknown field".
{{- if .Values.storage.persistence.iscc.enabled }}
  initialSizeClassCache: shardedStorage,
{{- end }}
{{- if .Values.storage.persistence.fsac.enabled }}
  fileSystemAccessCache: shardedStorage,
{{- end }}

  portalUrl: 'https://{{ include "buildbarn.browserHost" . }}',
{{- end }}
  maximumMessageSizeBytes: {{ int64 .Values.config.maximumMessageSizeBytes }},
  global: {
    {{- if .Values.tracing.enabled }}
    tracing: {
      backends: [{
        otlpSpanExporter: {
          {{- if .Values.tracing.nodeLocal.enabled }}
          address: std.format('%s:{{ .Values.tracing.nodeLocal.port }}', std.extVar('K8S_LOCAL_NODE_IP')),
          {{- else }}
          address: {{ required "tracing.endpoint is required when tracing.enabled=true and tracing.nodeLocal.enabled=false" .Values.tracing.endpoint | quote }},
          {{- end }}
          {{- if .Values.tracing.tls.enabled }}
          tls: {
            serverName: {{ default .Values.hosts.otel .Values.tracing.tls.serverName | quote }},
            {{- if .Values.tracing.tls.clientCertificate.enabled }}
            clientKeyPair: {
              files: {
                certificatePath: '{{ .Values.tracing.tls.clientCertificate.mountPath }}/{{ .Values.tracing.tls.clientCertificate.certificatePath }}',
                privateKeyPath: '{{ .Values.tracing.tls.clientCertificate.mountPath }}/{{ .Values.tracing.tls.clientCertificate.privateKeyPath }}',
                refreshInterval: {{ .Values.tracing.tls.clientCertificate.refreshInterval | quote }},
              },
            },
            {{- end }}
          },
          {{- end }}
        },
        batchSpanProcessor: {
          batchTimeout: {{ .Values.tracing.batchSpanProcessor.batchTimeout | quote }},
          exportTimeout: {{ .Values.tracing.batchSpanProcessor.exportTimeout | quote }},
          maxExportBatchSize: {{ .Values.tracing.batchSpanProcessor.maxExportBatchSize }},
          maxQueueSize: {{ .Values.tracing.batchSpanProcessor.maxQueueSize }},
        },
      }],
      resourceAttributes: [
        { key: 'service.namespace', value: { stringValue: '{{ include "buildbarn.namespace" . }}' } },
        { key: 'service.name', value: { stringValue: std.extVar('SERVICE_NAME') } },
      ],
      sampler: {
        parentBased: {
          noParent: {
            maximumRate: {
              samplesPerEpoch: {{ .Values.tracing.sampler.parentBasedMaximumRate.samplesPerEpoch }},
              epochDuration: {{ .Values.tracing.sampler.parentBasedMaximumRate.epochDuration | quote }},
            },
          },
          localParentSampled: { always: {} },
          remoteParentSampled: { always: {} },
          localParentNotSampled: { never: {} },
          remoteParentNotSampled: { never: {} },
        },
      },
    },
    {{- end }}
    diagnosticsHttpServer: {
      httpServers: [{
        listenAddresses: [':9980'],
        authenticationPolicy: { allow: {} },
      }],
      enablePrometheus: true,
      enablePprof: {{ .Values.config.diagnostics.enablePprof }},
      enableActiveSpans: {{ .Values.config.diagnostics.enableActiveSpans }},
    },
  },
{{- if $shardingExtra }}
  withShardingExtra(component):: addShardingExtra(self, shardingExtra[component]),
{{- end }}
{{- if $replication }}
  withReplication(component):: addReplication(self, component),
{{- end }}
}
