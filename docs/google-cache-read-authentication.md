# Google service-account ID tokens for cache reads

This integration lets Hermetiq authenticate CAS and ByteStream reads directly
to a cache that accepts Google service-account ID tokens. It covers profile
reads that use those clients as well as other cache reads. Each RPC obtains a
valid bearer credential; cached tokens are refreshed before they expire.

**Release requirement:** application 1.0.4 does not support this feature.
Use a future release containing both `googleIdTokenAudience` client settings
and `RPC_GOOGLE_ID_TOKEN_TARGETS` enforcement, with matching API, publisher,
subscriber, bootstrap and dashboard images. This guide and chart wiring do
not release those images. Keep an existing token-injecting Envoy until the
new application is deployed and direct reads have been verified.

## Configure the workload identity

Use a GKE cluster and node pool with Workload Identity Federation enabled,
and link Hermetiq's Kubernetes ServiceAccount to the Google service account
the cache authorizes. The chart uses `bep-nats` in the release namespace by
default. Both the IAM binding with `roles/iam.workloadIdentityUser` and the
ServiceAccount annotation are required. Follow Google's
[GKE service-account linking instructions](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/workload-identity#kubernetes-sa-to-iam).

```yaml
gcpWorkloadIdentity:
  enabled: true
  serviceAccount: hermetiq-cache-reader@acme.iam.gserviceaccount.com

api:
  rpcGoogleIdTokenTargets:
    "cache.example.com:443": "https://cache.example.com"
```

The map is an operator allowlist of exact RPC address to accepted audience.
Use the audience configured by the cache verifier; do not derive it from
the host unless that is the verifier's contract. Project administrators can
select only an approved pair. An empty map disables this authentication
method. The chart passes it to all application modes and to the declared
settings bootstrap; changing it rolls the application Pods. Configure this
value instead of separate workload `env` overrides.

If the Kubernetes ServiceAccount is managed outside this chart, set its
annotation there. Restart application Pods after changing their identity.
Grant the Google identity the cache access it needs. Custom egress policies
must permit the cache and the
[GKE metadata server](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/workload-identity#gke_mds).
For GKE Dataplane V2, allow `169.254.169.254/32` on TCP port `80`; otherwise
allow `169.254.169.252/32` on TCP port `988`. The chart's NetworkPolicies
restrict ingress only and need no additional egress rule.
No Google private-key Secret or static bearer token is required.

## Configure the client

In Project Settings, configure the CAS or ByteStream client's direct TLS
address and Google ID-token audience. For declared project settings, add
`googleIdTokenAudience` to the existing client object:

```json
{
  "address": "cache.example.com:443",
  "insecure": false,
  "googleIdTokenAudience": "https://cache.example.com",
  "supportsBytestream": true
}
```

This is a client fragment, not a complete settings file. Merge it into the
existing project's or managed namespace's `casClient`; configure
`bytestreamClient` too if it uses a separate endpoint. Preserve the existing
`instanceName`, aliases, message limits and other client settings. Follow
[declared settings adoption](../charts/hermetiq/README.md#adopting-on-an-existing-install)
to export existing settings, update the ConfigMap and its sha256, and apply
the complete file without resetting omitted fields.

Use `host:port` or `grpcs://host:port`, spelled exactly as the allowlist key.
Plaintext, skipped server-certificate verification and arbitrary gRPC
resolver schemes are rejected. The server certificate must be valid for the
host; configure `serverCertificateAuthorities` when a private CA is used.
Mutual TLS can be combined with ID tokens. Remove static `authorization`
metadata and OAuth2 client credentials from this client; they conflict with
the generated bearer credential. Other metadata is preserved.

Hermetiq obtains the service account's ID token from the metadata identity
endpoint using the configured audience, then attaches it as `authorization:
Bearer <token>`. This is the
[Google metadata ID-token flow](https://docs.cloud.google.com/docs/authentication/get-id-token#metadata-server).
The audience is configuration, not a secret. Declarative apply and managed
namespace saves validate the client without fetching a token. Test Connection
and saving a changed project client exercise RPCs, which retrieve the token.
For other paths, retrieval happens on the first read.

## Verify before removing the Envoy

After deploying a compatible release and applying the settings, exercise a
known CAS read and a profile read through Hermetiq. Confirm the cache sees
the intended service-account identity and audience. Repeat after the initial
token expires to verify refresh, and check that an unapproved address or
audience is rejected when saving settings. A missing identity or failed
token refresh must fail the read, without falling back to an unauthenticated
request. Remove the old cache-read Envoy only after these checks pass.
