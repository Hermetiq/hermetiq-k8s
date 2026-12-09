// bb_worker config for an external macOS machine.
// Scheduler, CAS, and AC connect through the public gateway with credential
// headers; actions run in an NFSv4 virtual build directory under _bbrunner.
//
// Environment variables (set by run.sh from /var/bb/worker/env):
//   BB_ROOT            /var/bb
//   BB_FRONTEND_HOST   Buildbarn frontend, e.g. bb.example.com
//   BB_SCHEDULER_HOST  worker route from gateway.sh, e.g. workers.example.com
//   BB_BROWSER_URL     Buildbarn Browser, e.g. https://browser.example.com
//   BB_CONCURRENCY     parallel actions, defaults to CPU count
//   BB_WORKER_ID       machine name shown as the worker ID
//   BB_INSTANCE_NAME_PREFIX  the one instance name (tenant) this Mac serves
local root = std.extVar('BB_ROOT');

// Headers from the credential helper ({"Authorization": ["Bearer ..."]}),
// written by install.sh. gRPC metadata names must be lower case.
local headers = std.parseJson(importstr '/var/bb/worker/headers.json');

// TLS with system roots. serverName is required: bb-storage's client sends no
// SNI by default, and gateways that route on SNI reset the handshake.
local client(host) = {
  address: host + ':443',
  tls: { serverName: host },
  addMetadata: [
    { header: std.asciiLower(name), values: headers[name] }
    for name in std.objectFields(headers)
  ],
};

local frontend = { grpc: { client: client(std.extVar('BB_FRONTEND_HOST')) } };

{
  blobstore: {
    contentAddressableStorage: {
      // Same local read cache the in-cluster workers use, so repeat inputs
      // don't cross the internet again.
      chunkStorage: {
        readCaching: {
          slow: frontend,
          fast: {
            'local': {
              keyLocationMap: {
                onBlockDevice: {
                  file: {
                    path: root + '/cas/key_location_map',
                    sizeBytes: 200 * 1024 * 1024,
                  },
                },
                maximumGetAttempts: 8,
                maximumPutAttempts: 32,
              },
              oldBlocks: 2,
              currentBlocks: 12,
              newBlocks: 1,
              blocksOnBlockDevice: {
                source: {
                  file: {
                    path: root + '/cas/blocks',
                    sizeBytes: 16 * 1024 * 1024 * 1024,
                  },
                },
                spareBlocks: 1,
              },
              persistent: {
                stateDirectoryPath: root + '/cas/persistent_state',
                minimumEpochInterval: '300s',
              },
            },
          },
          replicator: { deduplicating: { 'local': {} } },
        },
      },
      chunkMappingStorage: frontend,
      cdcParameterCache: {
        cacheSize: 1000,
        cacheDuration: '3600s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
      chunkMappingCache: {
        cacheSize: 1000,
        cacheDuration: '3600s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
      chunkCache: {
        cacheSize: 4096,
        cacheDuration: '3600s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
    },
    // The frontend already applies completeness checking and expiry to the
    // Action Cache; workers only write to it.
    actionCache: frontend,
  },
  portalUrl: std.extVar('BB_BROWSER_URL'),
  maximumMessageSizeBytes: 838860800,
  scheduler: client(std.extVar('BB_SCHEDULER_HOST')),
  global: {
    diagnosticsHttpServer: {
      httpServers: [{
        listenAddresses: ['127.0.0.1:9980'],
        authenticationPolicy: { allow: {} },
      }],
      enablePrometheus: true,
      // Loopback is reachable from actions; don't serve profiles there.
      enablePprof: false,
    },
    // Files bb_worker creates (file pool, local CAS, sockets) are root-only;
    // the file pool holds every action's output data.
    setUmask: { umask: std.parseOctal('077') },
  },
  // Pages of files that actions write.
  filePool: {
    blockDevice: { file: { path: root + '/filepool', sizeBytes: 16 * 1024 * 1024 * 1024 } },
  },
  buildDirectories: [{
    // NFSv4.0 virtual build directory (minor version 1 fails to mount on macOS VMs);
    // avoids hardlinks that break @executable_path lookups on macOS.
    virtual: {
      mount: {
        mountPath: root + '/build',
        nfsv4: {
          enforcedLeaseTime: '120s',
          announcedLeaseTime: '60s',
          // In root-only sock/, out of actions' reach.
          darwin: { socketPath: root + '/sock/nfsv4' },
        },
      },
      maximumExecutionTimeoutCompensation: '3600s',
      maximumWritableFileUploadDelay: '60s',
      shuffleDirectoryListings: false,
    },
    runners: [{
      endpoint: { address: 'unix://' + root + '/sock/runner' },
      concurrency: std.parseInt(std.extVar('BB_CONCURRENCY')),
      // Every action on this Mac runs as the same _bbrunner account, so the
      // Mac is one trust domain: serve one instance name (tenant) only.
      instanceNamePrefix: std.extVar('BB_INSTANCE_NAME_PREFIX'),
      // Clients select this queue with exec_properties OSFamily=Darwin,
      // Arch=arm64. The scheduler matches the whole set exactly.
      platform: {
        properties: [
          { name: 'Arch', value: 'arm64' },
          { name: 'OSFamily', value: 'Darwin' },
        ],
      },
      environmentVariables: {},
      workerId: {
        machine: std.extVar('BB_WORKER_ID'),
      },
      maximumFilePoolFileCount: 200000,
      maximumFilePoolSizeBytes: 12 * 1024 * 1024 * 1024,
    }],
  }],
  inputDownloadConcurrency: 16,
  outputUploadConcurrency: 16,
  directoryCache: {
    maximumCount: 5000,
    maximumSizeBytes: 10000 * 1024,
    cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
  },
}
