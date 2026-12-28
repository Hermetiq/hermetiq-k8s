local common = {{ include "buildbarn.commonImport" (dict "root" . "component" "frontend") }};

{{- /* Reads are closed when tokens are mandatory, a service decides who
may connect, or a read authorizer is anything but allow. bb-browser, bb-portal and Remote Asset read storage
directly, past the frontend's authentication and authorizers. */}}
{{- $anonymousOff := eq (toString .Values.frontend.jwks.allowAnonymous) "false" }}
{{- if and $anonymousOff (not .Values.frontend.jwks.enabled) }}
{{- fail "frontend.jwks.allowAnonymous=false needs frontend.jwks.enabled=true; without it the frontend accepts every request" }}
{{- end }}
{{- $closedByJWT := and .Values.frontend.jwks.enabled $anonymousOff }}
{{- $closedReads := or $closedByJWT .Values.frontend.remoteAuthentication.enabled }}
{{- range (list (default dict .Values.frontend.contentAddressableStorage.getAuthorizer) (default dict .Values.frontend.contentAddressableStorage.findMissingAuthorizer) (default dict (default dict .Values.frontend.actionCache).getAuthorizer)) }}
{{- if has (default "allow" .mode) (list "deny" "custom") }}{{- $closedReads = true }}{{- end }}
{{- end }}
{{- if $closedByJWT }}
{{- if not (or .Values.frontend.jwks.claimsValidationExpression (and .Values.frontend.jwks.issuer .Values.frontend.jwks.audience)) }}
{{- fail "frontend.jwks.allowAnonymous=false needs frontend.jwks.claimsValidationExpression, or both issuer and audience; otherwise any token from the identity provider is accepted" }}
{{- end }}
{{- end }}
{{- if $closedReads }}
{{- /* 7984 is bb-browser's own port, so an override to it has no sidecar in front. */}}
{{- $sidecarPort := .Values.browser.service.targetPortOverride }}
{{- if and (include "buildbarn.browserRuns" .) (not .Values.browser.oauth2Proxy.enabled) (or (not $sidecarPort) (eq (int $sidecarPort) 7984)) }}
{{- fail "closed reads (frontend.jwks.allowAnonymous=false, frontend.remoteAuthentication.enabled or a read authorizer other than allow) need browser.oauth2Proxy.enabled, browser.service.targetPortOverride for a sign-in sidecar of your own (not 7984, which is bb-browser itself), or browser.replicas=0: bb-browser reads the Action Cache from storage and would otherwise serve it without sign-in" }}
{{- end }}
{{- /* Remote authentication guards the frontend's client port only, as the
README says, so it does not vouch for what these two read. */}}
{{- if and (not .Values.frontend.remoteAuthentication.enabled) (or (default dict .Values.portal).enabled (default dict .Values.remoteAsset).enabled) }}
{{- fail "closed reads (frontend.jwks.allowAnonymous=false or a read authorizer other than allow) can't be combined with portal.enabled or remoteAsset.enabled: they read storage directly without authentication" }}
{{- end }}
{{- end }}
{{- if $closedByJWT }}
{{- if not ((.Values.browser.backendAuth | default dict).oauth2 | default dict).enabled }}
{{- fail "frontend.jwks.allowAnonymous=false needs browser.backendAuth.oauth2.enabled: bb-browser reads CAS through the frontend and would otherwise be refused every read" }}
{{- end }}
{{- end }}
{{- /* Under remote authentication this server takes calls without a token, so
it exists only while frontend-internal does. */}}
{{- $remote := .Values.frontend.remoteAuthentication }}

{
  grpcServers: [{{ if or (not $remote.enabled) .Values.frontend.internalService.enabled }}{
    listenAddresses: [':{{ include "buildbarn.frontendInternalTargetPort" . }}'],
    stopGracefully: true,
    {{- if .Values.frontend.jwks.enabled }}
    {{- $anonymous := ne (toString .Values.frontend.jwks.allowAnonymous) "false" }}
    authenticationPolicy: {
      {{- if $anonymous }}
      any: {
        policies: [
          {
      {{- end }}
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
      {{- if $anonymous }}
          },
          { allow: {} },
        ],
      },
      {{- end }}
    },
    {{- else if .Values.frontend.remoteAuthentication.enabled }}
    // In-cluster callers need no token. Authorizers tell them apart by this.
    authenticationPolicy: { allow: { private: { internal: true } } },
    {{- else }}
    authenticationPolicy: { allow: {} },
    {{- end }}
    {{- if .Values.frontend.tracingAttributes.actionCacheDigests.enabled }}
    tracing: {
      '/build.bazel.remote.execution.v2.ActionCache/GetActionResult': {
        attributesFromFirstRequestMessage: ['action_digest.hash'],
      },
      '/build.bazel.remote.execution.v2.ActionCache/UpdateActionResult': {
        attributesFromFirstRequestMessage: ['action_digest.hash'],
      },
    },
    {{- end }}
  }{{ if $remote.enabled }}, {{ end }}{{ end }}{{ if $remote.enabled }}{
    // Clients, through the frontend-grpc Service. 8980 is always one of the
    // ports: without this option frontend-grpc targets it, so a rollout that
    // turns the option off never sends clients to a port that needs no token.
    listenAddresses: [':8980'{{ if ne (int $remote.port) 8980 }}, ':{{ int $remote.port }}'{{ end }}],
    stopGracefully: true,
    // gRPC's default closes connections that send keepalive pings more often
    // than every 5 minutes, which clients and gateways commonly do.
    keepaliveEnforcementPolicy: { minTime: '5s' },
    authenticationPolicy: {
      remote: {
        headers: {{ $remote.headers | toJson }},
        endpoint: {{ $remote.endpoint | toJson }},
        maximumCacheSize: {{ int64 $remote.maximumCacheSize }},
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
    },
    {{- if .Values.frontend.tracingAttributes.actionCacheDigests.enabled }}
    tracing: {
      '/build.bazel.remote.execution.v2.ActionCache/GetActionResult': {
        attributesFromFirstRequestMessage: ['action_digest.hash'],
      },
      '/build.bazel.remote.execution.v2.ActionCache/UpdateActionResult': {
        attributesFromFirstRequestMessage: ['action_digest.hash'],
      },
    },
    {{- end }}
  }{{ end }}],
  schedulers: {
    '': {
      endpoint: {
        address: 'scheduler:8982',
        {{- if .Values.security.grpcMtls.enabled }}
        {{ include "buildbarn.mtlsClientTls" . | indent 8 | trim }}
        {{- end }}
        addMetadataJmespathExpression: {
          expression: |||
            {
              "build.bazel.remote.execution.v2.requestmetadata-bin": incomingGRPCMetadata."build.bazel.remote.execution.v2.requestmetadata-bin"
            }
          |||,
        },
      },
    },
  },
  maximumMessageSizeBytes: common.maximumMessageSizeBytes,

  global: common.global,

  contentAddressableStorageServer: {
    {{- /* The read cache nests INSIDE the existence cache when both are on.
         ReadCachingBlobAccess overrides only Get and GetFromComposite and
         embeds the slow backend for everything else, so FindMissingBlobs —
         the most frequent CAS call a Bazel client makes, before every upload —
         still crosses to the shards. existenceCaching has to sit above it to
         keep those local.

         The fast tier itself is rendered by buildbarn.frontendReadCachingBackend
         in _helpers.tpl. Its sizing is coupled in two directions that nothing
         validates: blocksSizeGi divided by the block counts must exceed the
         largest blob the frontend moves (a bigger blob fails the build, it does
         not just miss), and keyLocationMapInMemoryEntries must scale with
         blocksSizeGi or the map caps the cache below its disk. See the README's
         "Frontend Read Cache" section.  */}}
    {{- $readCache := .Values.frontend.readCache.enabled }}
    {{- $existenceCache := .Values.frontend.contentAddressableStorage.existenceCaching.enabled }}
    {{- if and $readCache $existenceCache }}
    contentAddressableStorage: {
      chunkStorage: {
        existenceCaching: {
          existenceCache: {
            cacheSize: {{ int64 .Values.frontend.contentAddressableStorage.existenceCaching.cacheSize }},
            cacheDuration: {{ .Values.frontend.contentAddressableStorage.existenceCaching.cacheDuration | quote }},
            cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
          },
          backend: {{ include "buildbarn.frontendReadCachingBackend" . | indent 10 | trim }},
        },
      },
      chunkMappingStorage: {
        existenceCaching: {
          backend: common.blobstore.contentAddressableStorage.chunkMappingStorage,
          existenceCache: {
            cacheSize: {{ int64 .Values.frontend.contentAddressableStorage.existenceCaching.cacheSize }},
            cacheDuration: {{ .Values.frontend.contentAddressableStorage.existenceCaching.cacheDuration | quote }},
            cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
          },
        },
      },
      cdcParameterCache: common.blobstore.contentAddressableStorage.cdcParameterCache,
    },
    {{- else if $readCache }}
    contentAddressableStorage: {
      chunkStorage: {{ include "buildbarn.frontendReadCachingBackend" . | indent 6 | trim }},
      chunkMappingStorage: common.blobstore.contentAddressableStorage.chunkMappingStorage,
      cdcParameterCache: common.blobstore.contentAddressableStorage.cdcParameterCache,
    },
    {{- else if $existenceCache }}
    contentAddressableStorage: {
      chunkStorage: {
        existenceCaching: {
          backend: common.blobstore.contentAddressableStorage.chunkStorage,
          existenceCache: {
            cacheSize: {{ int64 .Values.frontend.contentAddressableStorage.existenceCaching.cacheSize }},
            cacheDuration: {{ .Values.frontend.contentAddressableStorage.existenceCaching.cacheDuration | quote }},
            cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
          },
        },
      },
      chunkMappingStorage: {
        existenceCaching: {
          backend: common.blobstore.contentAddressableStorage.chunkMappingStorage,
          existenceCache: {
            cacheSize: {{ int64 .Values.frontend.contentAddressableStorage.existenceCaching.cacheSize }},
            cacheDuration: {{ .Values.frontend.contentAddressableStorage.existenceCaching.cacheDuration | quote }},
            cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
          },
        },
      },
      cdcParameterCache: common.blobstore.contentAddressableStorage.cdcParameterCache,
    },
    {{- else }}
    {{- /* No FindMissingBlobs caching: every lookup goes straight to the shards.
         Correct (never stale) but higher storage read load. */}}
    contentAddressableStorage: common.blobstore.contentAddressableStorage,
    {{- end }}
    {{- $a := default (dict "mode" "allow") .Values.frontend.contentAddressableStorage.getAuthorizer }}
    {{- if eq (default "allow" $a.mode) "allow" }}
    getAuthorizer: { allow: {} },
    {{- else if eq $a.mode "deny" }}
    getAuthorizer: { deny: {} },
    {{- else if eq $a.mode "custom" }}
    getAuthorizer: {
{{ required "frontend.contentAddressableStorage.getAuthorizer.custom is required when mode=custom" $a.custom | nindent 6 }}
    },
    {{- else }}
    {{- fail "frontend.contentAddressableStorage.getAuthorizer.mode must be one of allow, deny, custom" }}
    {{- end }}
    putAuthorizer: {
      {{- if eq .Values.frontend.contentAddressableStorage.putAuthorizer.mode "allow" }}
      allow: {},
      {{- else if eq .Values.frontend.contentAddressableStorage.putAuthorizer.mode "deny" }}
      deny: {},
      {{- else if eq .Values.frontend.contentAddressableStorage.putAuthorizer.mode "requireCanWriteToCache" }}
      jmespathExpression: {
        expression: {{ .Values.frontend.contentAddressableStorage.putAuthorizer.requireCanWriteToCacheExpression | quote }},
      },
      {{- else if eq .Values.frontend.contentAddressableStorage.putAuthorizer.mode "custom" }}
{{ required "frontend.contentAddressableStorage.putAuthorizer.custom is required when mode=custom" .Values.frontend.contentAddressableStorage.putAuthorizer.custom | nindent 6 }}
      {{- else }}
      {{- fail "frontend.contentAddressableStorage.putAuthorizer.mode must be one of allow, deny, requireCanWriteToCache, custom" }}
      {{- end }}
    },
    {{- $a := default (dict "mode" "allow") .Values.frontend.contentAddressableStorage.findMissingAuthorizer }}
    {{- if eq (default "allow" $a.mode) "allow" }}
    findMissingAuthorizer: { allow: {} },
    {{- else if eq $a.mode "deny" }}
    findMissingAuthorizer: { deny: {} },
    {{- else if eq $a.mode "custom" }}
    findMissingAuthorizer: {
{{ required "frontend.contentAddressableStorage.findMissingAuthorizer.custom is required when mode=custom" $a.custom | nindent 6 }}
    },
    {{- else }}
    {{- fail "frontend.contentAddressableStorage.findMissingAuthorizer.mode must be one of allow, deny, custom" }}
    {{- end }}
    maximumChunkCount: {{ int64 .Values.config.contentAddressableStorage.maximumChunkCount }},
  },
  actionCache: {
    backend: common.blobstore.actionCache,
    {{- $a := default (dict "mode" "allow") .Values.frontend.actionCache.getAuthorizer }}
    {{- if eq (default "allow" $a.mode) "allow" }}
    getAuthorizer: { allow: {} },
    {{- else if eq $a.mode "deny" }}
    getAuthorizer: { deny: {} },
    {{- else if eq $a.mode "custom" }}
    getAuthorizer: {
{{ required "frontend.actionCache.getAuthorizer.custom is required when mode=custom" $a.custom | nindent 6 }}
    },
    {{- else }}
    {{- fail "frontend.actionCache.getAuthorizer.mode must be one of allow, deny, custom" }}
    {{- end }}
    putAuthorizer: {
      {{- if eq .Values.frontend.actionCache.putAuthorizer.mode "allow" }}
      allow: {},
      {{- else if eq .Values.frontend.actionCache.putAuthorizer.mode "deny" }}
      deny: {},
      {{- else if eq .Values.frontend.actionCache.putAuthorizer.mode "requireCanWriteToCache" }}
      jmespathExpression: {
        expression: {{ .Values.frontend.actionCache.putAuthorizer.requireCanWriteToCacheExpression | quote }},
      },
      {{- else if eq .Values.frontend.actionCache.putAuthorizer.mode "custom" }}
{{ required "frontend.actionCache.putAuthorizer.custom is required when mode=custom" .Values.frontend.actionCache.putAuthorizer.custom | nindent 6 }}
      {{- else }}
      {{- fail "frontend.actionCache.putAuthorizer.mode must be one of allow, deny, requireCanWriteToCache, custom" }}
      {{- end }}
    },
  },
  executeAuthorizer: {
    {{- if eq .Values.frontend.executeAuthorizer.mode "allow" }}
    allow: {},
    {{- else if eq .Values.frontend.executeAuthorizer.mode "deny" }}
    deny: {},
    {{- else if eq .Values.frontend.executeAuthorizer.mode "requireCanWriteToCache" }}
    jmespathExpression: {
      expression: {{ .Values.frontend.executeAuthorizer.requireCanWriteToCacheExpression | quote }},
    },
    {{- else if eq .Values.frontend.executeAuthorizer.mode "custom" }}
{{ required "frontend.executeAuthorizer.custom is required when mode=custom" .Values.frontend.executeAuthorizer.custom | nindent 4 }}
    {{- else }}
    {{- fail "frontend.executeAuthorizer.mode must be one of allow, deny, requireCanWriteToCache, custom" }}
    {{- end }}
  },
  supportedCompressors: ['ZSTD'],
}
