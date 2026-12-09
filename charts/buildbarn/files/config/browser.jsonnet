local common = {{ include "buildbarn.commonImport" (dict "root" . "component" "browser") }};

{
  // bb-browser is a pre-CDC binary. Dial the frontend for CAS reads so the
  // frontend reassembles multi-chunk blobs across storage shards on the
  // browser's behalf (via ByteStream / BatchReadBlobs).
  blobstore: {
    contentAddressableStorage: {
      grpc: {
        client: {
          {{- $oauth2 := (.Values.browser.backendAuth | default dict).oauth2 | default dict }}
          {{- if $oauth2.enabled }}
          address: {{ required "browser.backendAuth.oauth2.address (the frontend's public TLS host:port) is required" $oauth2.address | quote }},
          // Buildbarn's gRPC client sends no SNI unless serverName is set, and
          // gateways that route TLS by hostname reset such connections.
          {{- $host := regexReplaceAll ":[0-9]+$" $oauth2.address "" | trimPrefix "[" | trimSuffix "]" }}
          tls: { serverName: {{ default $host $oauth2.serverName | quote }} },
          oauth2: {
            clientCredentials: {
              clientId: {{ required "browser.backendAuth.oauth2.clientId is required" $oauth2.clientId | quote }},
              clientSecret: std.extVar('BROWSER_OAUTH2_CLIENT_SECRET'),
              tokenEndpointUrl: {{ required "browser.backendAuth.oauth2.tokenEndpointUrl is required" $oauth2.tokenEndpointUrl | quote }},
            },
            scopes: {{ $oauth2.scopes | default list | toJson }},
          },
          {{- else }}
          address: '{{ if .Values.frontend.internalService.enabled }}{{ .Values.frontend.internalService.name }}{{ else }}frontend-grpc{{ end }}:8980',
          {{- end }}
        },
      },
    },
    actionCache: common.blobstore.actionCache,
  },
  maximumMessageSizeBytes: common.maximumMessageSizeBytes,
  httpServers: [{
    listenAddresses: [':7984'],
    authenticationPolicy: { allow: {} },
  }],
  global: common.global,
  authorizer: { allow: {} },
  requestMetadataLinksJmespathExpression: { expression: '`{}`' },
}
