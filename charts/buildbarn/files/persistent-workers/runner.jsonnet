// bb_runner configuration of the persistent worker pool.
{
  buildDirectoryPath: '/worker/build',
  global: {},
  grpcServers: [{
    listenPaths: ['/worker/runner'],
    authenticationPolicy: { allow: {} },
    // Kubernetes signals bb_worker and bb_runner together. Let the running
    // actions finish.
    stopGracefully: true,
  }],
  persistentWorkers: {
    maximumWorkResponseSizeBytes: 64 * 1024 * 1024,
    // Stops the persistent workers of a bb_worker that crashed.
    sessionLeaseDuration: {{ .Values.persistentWorkers.sessionLeaseDuration | quote }},
  },
}
