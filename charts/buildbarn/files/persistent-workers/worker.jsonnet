// bb_worker configuration of the persistent worker pool. Apart from the
// persistent worker settings, it matches what bb-worker-operator generates for
// the starter pools, because the operator has no setting for them yet.
local common = import 'common.libsonnet';
local cas = common.blobstore.contentAddressableStorage;

{
  blobstore: {
    actionCache: common.blobstore.actionCache,
    contentAddressableStorage: cas {
      chunkStorage: {
        readCaching: {
          slow: cas.chunkStorage,
          fast: { 'local': {
            keyLocationMap: {
              onBlockDevice: { file: {
                path: '/storage-worker-cas/key_location_map',
                sizeBytes: 200 * 1024 * 1024,
              } },
              maximumGetAttempts: 8,
              maximumPutAttempts: 32,
            },
            oldBlocks: 2,
            currentBlocks: 12,
            newBlocks: 1,
            blocksOnBlockDevice: {
              source: { file: {
                path: '/storage-worker-cas/blocks',
                sizeBytes: 16 * 1024 * 1024 * 1024,
              } },
              spareBlocks: 1,
            },
            persistent: {
              stateDirectoryPath: '/storage-worker-cas/persistent_state',
              minimumEpochInterval: '300s',
            },
          } },
          replicator: { deduplicating: { 'local': {} } },
        },
      },
      chunkMappingCache: {
        cacheSize: 1000,
        cacheDuration: '3600s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
    },
  },
  portalUrl: common.portalUrl,
  maximumMessageSizeBytes: common.maximumMessageSizeBytes,
  scheduler: {
    address: 'scheduler:8983',
    {{- if .Values.security.grpcMtls.enabled }}
    {{ include "buildbarn.mtlsClientTls" . | indent 4 | trim }}
    {{- end }}
  },
  global: common.global { setUmask: { umask: 0 } },
  filePool: { blockDevice: { file: {
    path: '/storage-worker-cas/file_pool',
    sizeBytes: 32 * 1024 * 1024 * 1024,
  } } },
  buildDirectories: [{
    virtual: {
      mount: {
        mountPath: '/worker/build',
        fuse: {
          directoryEntryValidity: '300s',
          inodeAttributeValidity: '300s',
          allowOther: true,
          mountMethod: 'DIRECT',
          maximumBackgroundTasks: 1664,
          {{- with .Values.persistentWorkers.linuxBackingDevInfoTunables }}
          linuxBackingDevInfoTunables: {{ toJson . }},
          {{- end }}
        },
      },
      maximumExecutionTimeoutCompensation: '3600s',
      maximumWritableFileUploadDelay: '60s',
    },
    runners: [{
      endpoint: { address: 'unix:///worker/runner' },
      concurrency: {{ int .Values.persistentWorkers.concurrency }},
      instanceNamePrefix: {{ .Values.persistentWorkers.instanceNamePrefix | quote }},
      platform: { properties: [{ name: 'pool', value: 'persistent-workers' }] },
      workerId: {
        pod: std.extVar('POD_NAME'),
        node: std.extVar('NODE_NAME'),
      },
      maximumFilePoolFileCount: 200000,
      maximumFilePoolSizeBytes: 24 * 1024 * 1024 * 1024,
      enablePersistentWorkers: true,
      maximumPersistentWorkers: {{ int .Values.persistentWorkers.maximumPersistentWorkers }},
    }],
  }],
  inputDownloadConcurrency: 9,
  outputUploadConcurrency: 11,
  directoryCache: {
    maximumCount: 5000,
    maximumSizeBytes: 10000 * 1024,
    cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
  },
  {{- with .Values.bbcal.address }}
  completedActionLoggers: [{
    client: { address: {{ . | quote }} },
    maximumSendQueueSize: 1000,
  }],
  {{- end }}
  {{- if .Values.storage.persistence.fsac.enabled }}
  prefetching: {
    fileSystemAccessCache: common.fileSystemAccessCache,
    bloomFilterBitsPerPath: 14,
    bloomFilterMaximumSizeBytes: 65536,
  },
  {{- end }}
}
