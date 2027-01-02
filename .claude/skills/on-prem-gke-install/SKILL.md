---
name: on-prem-gke-install
description: >
  Guide for installing Hermetiq + Buildbarn on-prem Helm charts into a GKE
  cluster using Gateway API (GKE Gateway, Envoy Gateway or kgateway). Use when
  a user wants to test an unreleased hermetiq-k8s PR branch, stand up a new
  test namespace, configure Auth0, Microsoft Entra ID or another OIDC provider
  (including MCP auth), turn on storage high availability, validate rendered
  Helm output, run RBE examples, or debug a failed install. Encodes lessons learned from
  from-scratch install tests — see `references/known-gotchas.md` for the full
  list.
argument-hint: "[namespace name], [PR number(s)], or a specific install step to debug"
---

# Hermetiq + Buildbarn On-Prem GKE Install

You are guiding a user through installing the Hermetiq + Buildbarn on-prem
Helm charts into a GKE cluster, most likely to test an unreleased PR branch
of `Hermetiq/hermetiq-k8s`. That repository is the single source for the
Hermetiq, Buildbarn, and BB Worker Operator charts, starter values, examples,
and install/runbook documentation. Be concrete: give exact
commands, ask for the specific values you need (namespace, domain, PR
numbers, cluster/project name) rather than assuming a template, and check
each step's actual output before moving to the next.

This skill ships in the same repository (`.claude/skills/`), so a checkout
of a release tag or PR branch has the skill that matches its charts and docs.

Read `references/known-gotchas.md` early — it documents doc gaps and chart
quirks discovered during a real from-scratch install test, several of which
will otherwise cost 30+ minutes of debugging each.

## 1. Clone the right repo and branch

If the user is keeping an existing remote cache, follow
[Bring your own remote cache](../../../docs/bring-your-own-remote-cache.md)
for the Hermetiq install and verification. Skip the Buildbarn, worker
operator, worker pool and KEDA steps below.

Charts and install docs are usually **unreleased PR branches** during
testing, not the `main` branch or an `oci://` release. Use a `git worktree`
per PR so this doesn't disturb other work on the same clone's `main`:

```bash
cd <hermetiq-k8s-clone>
git fetch origin pull/<PR_NUMBER>/head:pr-<PR_NUMBER>
git worktree add <pr-worktree> pr-<PR_NUMBER>   # e.g. ../hermetiq-k8s-pr<PR_NUMBER>
```

Ask the user where their `hermetiq-k8s` clone lives rather than assuming a
path; `<pr-worktree>` below means the worktree directory created here.

For a released install, follow the repository README and use the pinned OCI
charts at `oci://ghcr.io/hermetiq/`, at the versions in its "Supported chart
bundle" table. For the full stack, use the three versions together. Clone
hermetiq-k8s at the Hermetiq chart's release tag from that table (for example
`hermetiq-v1.2.1`, the first with this skill and `buildbarn-values-ha.yaml`)
so the docs and starter values match. For an unreleased PR, use all three chart
directories and supporting files from the same worktree so the bundle stays
internally consistent:

- `charts/hermetiq`
- `charts/buildbarn`
- `charts/bb-worker-operator`
- `custom-values/`, `examples/`, and `docs/`

**The release commands in the README reference `oci://ghcr.io/hermetiq/<chart>`.**
When testing an unreleased PR, replace that with the local checkout path
instead — dropping `--version X.Y.Z` — or you'll test the wrong artifact
entirely:

```bash
# Don't do this when testing a PR:
helm upgrade --install hmq oci://ghcr.io/hermetiq/hermetiq --version <VERSION> ...

# Do this instead:
helm upgrade --install hmq \
  <pr-worktree>/charts/hermetiq \
  --namespace <namespace> \
  --values <pr-worktree>/<environment>-custom-values/hermetiq-values.yaml
```

## 2. Prepare the namespace and check storage prerequisites

```bash
kubectl get namespace <namespace>   # confirm it doesn't already exist
kubectl create namespace <namespace>
# Required if running FUSE-based RbeWorker pods (all starter workers use FUSE
# virtualBuildDirectory) or hostPath raw-block storage:
kubectl label namespace <namespace> pod-security.kubernetes.io/enforce=privileged --overwrite
kubectl auth can-i '*' '*' --all-namespaces   # must return: yes
kubectl get storageclass                      # verify premium-rwo / hyperdisk-balanced (or gp3)
```

For storage high availability (`custom-values/buildbarn-values-ha.yaml`:
storage replication and scheduler handover), the storage shards need as many
eligible nodes as `storage.replicas` (three by default), and those nodes must
not be Spot or preemptible: a reclaimed pool can take both copies of an item.

If using GKE Local NVMe raw block storage (`--local-nvme-ssd-block` + `custom-values/buildbarn-values-local-ssd-block.yaml`), apply `custom-values/partition-ephemeral-disks-daemonset.yaml` first and confirm storage nodes carry `hermetiq/ephemeral-lvm=ready`:

```bash
kubectl get nodes -l hermetiq/ephemeral-lvm=ready
```

If the user gets `container.roles.create not allowed` or similar when the
chart tries to create RBAC objects, that's a **Cloud IAM** gap, not a
Kubernetes RBAC gap — GKE gates in-cluster RBAC object creation behind a
separate Cloud IAM permission (`container.admin` or equivalent) on the GCP
project. Ask an admin to grant it; `kubectl auth can-i` on its own won't
surface this.

Check how the Buildbarn Worker Operator is installed:
- If `bb-worker-operator` is already running **cluster-wide** (`rbac.mode=cluster`, the chart default; the starter `custom-values/bb-worker-operator-values.yaml` sets no overrides), do not install a second one for a new namespace: it reconciles `RbeWorker` CRs across all namespaces, and two operators watching one namespace both reconcile it.
- For a **namespace-scoped** operator, set `rbac.mode: namespace` and `metrics.secure: false`, have a cluster administrator apply the CRDs from the operator's release tag, and install `bb-worker-operator` into `<namespace>` with `--skip-crds`. See the operator README's "RBAC scope".
- Never delete the `RbeWorker` CRD: that deletes every `RbeWorker` and its worker Deployments in every namespace.

For optional worker scale-down protection, follow “Protect busy pods during
scale-down” in `charts/bb-worker-operator/README.md`. Verify the CRD and
operator image support it, the operator can reach BuildQueueState on 8984,
and KEDA's backend scrapes the operator before enabling individual pools.
Check `bb_worker_operator_busy_pods` after opt-in. Keep the worker grace period.

## 3. Gateway API routing — check what's actually installed

Don't assume GKE Gateway (`gke-l7-*` GatewayClass) is available just because
the cluster is GKE. Check first:

```bash
kubectl get gatewayclass
```

- If only `gke-l7-*` classes exist → `routing.provider: gateway-httproute-only`
  and `gateway.policies: none`.
- If `kgateway` exists → `routing.provider: gateway`, and follow
  `docs/kgateway.md`: pass `custom-values/gateway-kgateway.yaml` last on both
  releases (it sets `gateway.policies: kgateway`).
- If `eg` (Envoy Gateway) exists → `routing.provider: gateway` and
  `gateway.policies: envoyGateway` (the chart default).
- If several exist, use the one the rest of the cluster standardizes on (check
  for an existing reference Gateway/HTTPRoute in another namespace first).
  GKE Gateway has no GRPCRoute; with `gateway-httproute-only` the charts route
  gRPC through HTTPRoutes instead.

```yaml
routing:
  enabled: true
  provider: gateway   # or gateway-httproute-only — pick per the check above
gateway:
  enabled: true
  name: <namespace>-gateway
  namespace: <namespace>
  policies: kgateway  # envoyGateway (default), kgateway or none; same value in both charts
```

Long-lived gRPC streams (RBE, BEP ingest) need a backend timeout above the
platform default — set `gateway.gke.backendPolicy.timeoutSec` well above the
expected build duration if using `gateway-httproute-only`.

## 4. Sanitized Helm values

From the `hermetiq-k8s` worktree, copy `custom-values/` to an
environment-specific directory such as `<environment>-custom-values/`. The
repository ignores names ending in `-custom-values`. Edit that copy rather
than the source examples or another namespace's live values file; copying a
live install defeats a from-scratch test and risks carrying over naming
collisions (see `references/known-gotchas.md`).

```bash
cd <pr-worktree>
cp -R custom-values <environment>-custom-values
```

The worker operator supports manual replacement whenever
`scaleDownProtection.schedulerAddress` is configured, even without KEDA
protection. For chart 1.2.0, check both shared CRDs (`RbeWorker` and
`RbeWorkerReplacement`) before upgrading the controller. A cluster
administrator applies both from the release tag. Older schemas can silently
drop new fields even when the controller supports them.
Check worker storage for the new 1 GiB local CAS index. For an unreleased
build, supply the test image repository, tag and matching digest.
Check operator access to BuildQueueState (TCP 8984), its TLS Secret if
needed and the scope of its pod eviction permission. With RBE Ops, fleet
reads and an API token enabled, the Hermetiq chart grants the existing API
ServiceAccount access to replacement requests in `bootstrap.projectNamespace`
(release namespace by default). Confirm the project's saved namespace and
review other workloads using that account. Set `rbe.workerReplacement.enabled: false`
to omit this grant. For API-only access, configure the GKE Workload Identity binding
for `<release>-rbe-api` before setting `rbe.workerReplacement.dedicatedServiceAccount: true`.
See “Drain and replace a worker” in the Hermetiq chart README.

Check the effective `authorization.defaultAccess` after applying identity
overlays. The chart defaults to `viewer`. Only set `builder` if every authenticated
human should have Builder in every project. With `apiKeys.enabled: true`, this
allows personal keys wherever the project permits them. Keep publisher
enforcement enabled. The Builder default needs application images 1.3.1 or later.

Minimum values to set explicitly in `hermetiq-values.yaml`:

```yaml
namespaceOverride: <namespace>
hosts:
  domainBase: <namespace>.<your-domain>
postgres:
  host: <cloudsql-private-ip>
  database: <namespace>
  user: <namespace>
  password:
    existingSecret: postgres-db
    existingSecretKey: password
oidc:
  issuerUrl: https://<your-tenant>.<region>.auth0.com/
api:
  jwt:
    enabled: true
  # Leave api.mcpResourceUrl UNSET: the chart derives https://<hosts.mcp>
  # (mcp.<hosts.domainBase>) and the server publishes the /mcp resource itself.
  # Setting a trailing slash or /mcp path here breaks RFC 9728 metadata (see gotcha #1).
victoriaMetrics:
  metricsEnabled: true
  projectLabelEnabled: true    # Required for RBE Infrastructure page & Barn Owl namespace evidence
  projectLabel: namespace
  baseUrl: http://vmselect-vmks.<namespace>.svc.cluster.local:8481/select/0/prometheus
app:
  streamPartitionCount: 4      # 8-16 for large scale
  normalizeRepoUrls: true
# The chart requires authorization. Administrators come from an issuer-qualified
# group, not an email list (app.adminEmails grants no admin authority):
authorization:
  administratorGroups:
    - issuer: https://<your-tenant>.<region>.auth0.com/
      group: <admin-group>
      source: jwt
  groupBindings:
    - projectId: "0"
      issuer: https://<your-tenant>.<region>.auth0.com/
      group: <builders-group>
      roles: [builder]
publisher:
  # Allow RbeWorker pods in the cluster to stream Completed Action Logs (CAL) to bep-nats-pub:50091.
  # Must be a comma-separated string (not a YAML list); leaving it empty rejects all worker CAL calls:
  trustedCalCidrs: "10.0.0.0/8"
gateway:
  # Envoy Gateway only. Enable ClientTrafficPolicy in hermetiq-values.yaml ONLY when sharing
  # hermetiq-gateway with the buildbarn chart (leave it false in buildbarn-values.yaml).
  # With kgateway, gateway-kgateway.yaml turns it off; downstream tuning is a kgateway ListenerPolicy.
  clientTrafficPolicy:
    enabled: true
```

The starters address in-cluster services in the `hermetiq` namespace:
`nats.url`, `redis.host`, `otel.endpoint` and `victoriaMetrics.baseUrl` in
`hermetiq-values.yaml`, `hosts.otel` in `buildbarn-values.yaml`, the
VictoriaMetrics write URL in `otel-collector-values.yaml`, the frontend address
in `project-settings.json`, and the Completed Action Logger and VictoriaMetrics
addresses in each worker manifest under `rbeworkers/`. When those services run
in `<namespace>`, point every one there. A leftover address still renders and
silently sends data to another installation's services, so check none is left:

```bash
grep -rn --include='*.yaml' --include='*.json' '\.hermetiq\.svc' <environment>-custom-values/   # expect no output
```

Hermetiq, Buildbarn and the identity provider each have an overlay in
`custom-values/`: `hermetiq-values-entra.yaml` and `buildbarn-values-entra.yaml`
for Entra ID, `gateway-kgateway.yaml` for kgateway, and
`buildbarn-values-ha.yaml` for storage replication and scheduler handover.
Pass overlays after the base file, and the gateway overlay last.

Minimum values to verify in `buildbarn-values.yaml` (see `charts/buildbarn/README.md` and gotcha #16):

```yaml
hosts:
  domainBase: <namespace>.<your-domain>
  otel: otel-collector.<namespace>.svc.cluster.local

storage:
  keyLocationMapSizing:
    validate: true             # Fail helm template if any store's KLM < 2x block object capacity
  persistence:
    # Decide on iscc and fsac BEFORE first helm install on mode=pvc (volumeClaimTemplates
    # are immutable, and starter RbeWorker manifests require fsac for FUSE prefetching):
    iscc:
      enabled: true
    fsac:
      enabled: true
    # For large-scale 10 TiB caches (5 x 2 TiB or 10 x 1 TiB shards):
    # - Set storage.replicas: 10 (1 TiB/shard) or 5 (2 TiB/shard) on dedicated non-spot nodes
    #   (storage.podAntiAffinity.enabled: true, the default) and
    #   storage.terminationGracePeriodSeconds: 120-180.
    # - Use file/device-backed KLM (backend: blockDevice with keyLocationMap: file on a 12Gi-20Gi
    #   -meta PVC, or backend: filesystem) with keyLocationMapSizeMi: 7680 (1 TiB) or 15360 (2 TiB).
    # - Size storage.resources.requests.memory to 16Gi (1 TiB/shard) or 28Gi-32Gi (2 TiB/shard)
    #   so the mmap'd KLM stays resident in OS page cache.

frontend:
  jwks:
    enabled: true
    issuer: https://<your-tenant>.<region>.auth0.com/
    audience: https://bep.<namespace>.<your-domain>
    sync:
      enabled: true
      url: https://<your-tenant>.<region>.auth0.com/.well-known/jwks.json

scheduler:
  # Background learning, which reruns some actions on a smaller size class, is
  # a separate setting and off by default
  # (docs/iscc-size-classes.md#background-learning).
  sizeClassAnalysis:
    enabled: true
  # Declare every RbeWorker platform queue that can scale to zero (minReplicas: 0 or
  # idleReplicas: 0), or builds targeting those pools fail immediately with
  # "No workers exist". Copy the list from the starter buildbarn-values.yaml, which
  # mirrors custom-values/rbeworkers/; each entry must equal the pool's
  # spec.config.generated.platformProperties exactly. Don't retype the images.
  predeclaredPlatformQueues: [...]

gateway:
  name: hermetiq-gateway
  clientTrafficPolicy:
    enabled: false             # Owned by hermetiq-values.yaml on the shared Gateway
```

Deploy `RbeWorker` pools using a Kustomize overlay (`kubectl apply -n <namespace> --kustomize <environment>-custom-values/rbeworkers`) so `prometheus.serverAddress`, `completedActionLoggerAddress` (`bep-nats-pub:50091`), `nodeSelector`, and `tolerations` are patched consistently across all worker pools.

Check node ephemeral storage before applying the worker overlay. The Codex,
Envoy and Drake examples each request 52 GiB per pod. If you override cache
sizes, budget for the CAS blocks, index and full shared file pool plus room
for logs and scratch files. Check any separate CAS volume limit too.

If the target chart version predates an official release, check whether the
brief specifies a temporary image override (unreleased `bep-nats` tags are
common during PR testing):

```yaml
images:
  bepNats:
    repository: <registry>/bep-nats  # registry and tags supplied with the pre-release build
    apiTag: "<tag>"
    pubTag: "<tag>"
    subTag: "<tag>"
    bootstrapTag: "<tag>"
```

## 5. Identity provider setup

Ask which provider the installation uses, then follow its guide in the same
`hermetiq-k8s` checkout.

**Microsoft Entra ID.** Follow `docs/entra-id.md` and layer
`custom-values/hermetiq-values-entra.yaml` and `buildbarn-values-entra.yaml`
on the base values. Differences from Auth0 worth stating up front:

- One app registration per API (BEP, Buildbarn, MCP), with v2 access tokens
  and the `idtyp` optional claim, plus a dashboard web app, a public client for
  the developers' credential helper, one app per CI system, a Cache.Read app for
  bb-browser and Hermetiq's cache reads, and one registration per AI client
  (Entra has no dynamic client registration).
- The MCP API's Application ID URI must be the MCP URL, on a domain verified
  in the tenant.
- Roles bind to group object IDs; people are identified by `oid`.
- The dashboard's getting-started page hands out a generated credential helper
  (`tools/hermetiq-credential-helper login`); no helper has to be written.
- The Entra overlay's `claimsValidationExpression` replaces the base file's
  `frontend.jwks.issuer`/`audience`. On Buildbarn chart 1.2.0 or 1.2.1, or with
  `frontend.internalService.enabled: false`, bb-browser also needs its own
  Cache.Read application and the `buildbarn-browser-entra` Secret.

**Auth0.** Follow `docs/mcp-auth0-runbook.md`. A typical installation needs
two pre-provisioned applications plus tenant-level MCP Dynamic Client
Registration (DCR) configuration:

1. **SSO app** (Regular Web Application) — dashboard/Grafana/Browser login,
   OIDC Authorization Code flow. Needs callback/logout/web-origin URLs for
   each enabled UI.
2. **Bazel M2M app** (Machine to Machine, Client Credentials flow) —
   authenticated BEP, cache writes, and remote execution. Configure
   `publisher.jwks.audience` for BEP and `frontend.jwks.audience` for RBE.
   They may reuse one Auth0 API/audience initially; splitting them is an
   optional isolation boundary, not an install requirement. See gotcha #15
   for why `requireCanWriteToCache` needs no custom Auth0 claim.
3. **MCP DCR tenant setup** — enable DCR, register the MCP URL as an Auth0 API,
   create a default grant for `third_party_clients`, and promote the login
   connection to domain level. MCP clients such as Claude create their own
   third-party application; do not reuse the dashboard SSO client secret.

For a non-interactive command-line smoke test, create a separate **MCP smoke
M2M app** and grant that client the MCP API/audience explicitly. Do not reuse
the Bazel BEP/RBE M2M app by default: granting it the MCP audience expands the
credentials' trust boundary. If an operator deliberately accepts that
expansion, they must still add an explicit client grant for the MCP audience.
Interactive clients should continue to use the supported DCR flow.

**Critical: MCP URL must be `https://mcp.<namespace>.<your-domain>/mcp` (with `/mcp`, no trailing slash)** across all of:
- The Auth0 API identifier (`https://mcp.<namespace>.<your-domain>/mcp`) and default `client-grant` `audience`
- Leave `api.mcpResourceUrl` **unset** in `hermetiq-values.yaml` (the chart derives the origin `https://<hosts.mcp>`, by default `mcp.<hosts.domainBase>`, and the server publishes the `/mcp` resource itself)
- The MCP client's configured server URL (e.g. Claude's MCP connector URL: `https://mcp.<namespace>.<your-domain>/mcp`)
- The server's rendered protected-resource metadata at `https://mcp.<namespace>.<your-domain>/.well-known/oauth-protected-resource/mcp`

A mismatch fails silently on the client side (looks like a generic
"not authorized" error), not as a clear server-side validation error. If MCP
auth isn't working and everything else looks right, check this first.

Creating an M2M application does **not** automatically authorize it against
an API — you (or the tenant admin) must also create a **Client Grant**
(Applications → APIs tab → Add API, or `POST /api/v2/client-grants`) for each
distinct Bazel audience. MCP DCR clients instead use the runbook's default
`third_party_clients` grant.
Missing an explicit client grant for any M2M audience produces:
```
access_denied: Client "..." is not authorized to access resource server "...".
You need to create a "client-grant" associated to this API.
```

## 6. Validate rendered Helm output before installing

Install the shared services at the versions the README and the Hermetiq
chart README pin (VictoriaMetrics, OpenTelemetry Collector, KEDA, NATS,
DragonflyDB), with the matching starter values; a newer major version can
reject the starter's settings (see gotcha #18).

Always dry-run before touching the cluster:

```bash
helm dependency update <chart-path>
helm lint <chart-path> --values <values-file>
helm template <release> <chart-path> --namespace <namespace> --values <values-file> > /tmp/rendered.yaml
kubectl apply --dry-run=server -f /tmp/rendered.yaml
# if kubeconform is installed:
helm template <release> <chart-path> --namespace <namespace> --values <values-file> | kubeconform -strict -summary
```

If `helm upgrade --install ... --wait --timeout 5m` reports
`context deadline exceeded`, don't assume it's a real failure — Buildbarn's
`storage` StatefulSet can legitimately take 10+ minutes to initialize on
first install. Increase `--timeout` or re-check pod status directly instead
of trusting the Helm client's timeout as ground truth.

If short build bursts churn frontend read caches, check that the selected
Buildbarn chart exposes `keda.frontend.prometheusTriggers` before using
`custom-values/buildbarn-values-frontend-autoscaling.yaml` after site values.
Verify the namespace, pod and method labels, a scrape interval of at most
30 seconds and all enabled metrics on `frontend-keda`. Tune the example
targets to the workload. See "Frontend autoscaling" in the Buildbarn README.

## 7. Run the RBE examples

Check Quickstart for the selected project. With API keys enabled, a project
admin can install and commit the secret-free helper once. An eligible Builder
can create and copy a personal key once in Step 1. On older dashboards use
**Users**. Set up service accounts for CI on **Users**. Follow
`docs/api-keys.md` for storage and helper version checks. Never ask for a
key or put it in Bazel's environment. Use **Organization setup** for the
configured sign-in alternative.

Follow `docs/bazel-client-settings.md` for Step 2's Python metadata script
and grouped `hermetiq.bazelrc` or existing `.bazelrc`. Check the Buildbarn
endpoint. Build reporting and remote caching alone do not exercise workers.

Start with `examples/README.md` in `hermetiq-k8s`, then check every linked
example and record pass/fail/why for
each in an `examples-results.md`. Some examples need dedicated node
pools/worker fleets (e.g. `testcontainers`, `testcontainers-sysbox`) that a
shared test cluster's default `ubuntu22-04` worker pool won't satisfy —
that's a legitimate "blocked, out of scope" result, not a chart bug, as long
as node-pool creation was explicitly out of scope for the test.

Before running an example, replace its `<your-domain>` and
`$CREDENTIAL_HELPER` placeholders with the values for this installation.
Confirm that the resulting `bep.<your-domain>`, `bb.<your-domain>`, and
`dashboard.<your-domain>` hosts match the chart values and live Gateway
routes.

If either `frontend.jwks.enabled` (RBE) or `publisher.jwks.enabled` (BEP) is
`true` — i.e. you're testing real auth enforcement, not the `mode: allow`
bypass — you'll also need a working `--credential_helper` wired to every
authenticated host (`bep.*` and/or `bb.*`). With Entra ID, use the helper the
dashboard's getting-started page generates. With Auth0, see gotcha #14 for the working
flags and a real stdin-handling bug worth avoiding, and gotcha #15
for what `requireCanWriteToCache` authorization actually requires (less than
it looks like — no custom Auth0 claim needed).

For sustained RBE builds, size Bazel's `--remote_timeout` for the largest
single blob transfer; the default 60 seconds is a common cause of apparently
hung or reset uploads. Also preserve the Buildbarn chart's
`gateway.grpcRoutes.frontend.backendTrafficPolicy.maxStreamDuration` value of
`"0s"` when overriding `gateway.grpcRoutes`, so Envoy Gateway does not add a
separate HTTP/2 stream cap. See gotcha #3 for diagnosis order and use the
`envoy` example as a long-running stress test.

## 8. Verify MCP, VictoriaMetrics, and Grafana

**MCP — verify both directions:**

With Entra ID, MCP clients need a pre-registered client and the MCP scope (see
`docs/entra-id.md`, "AI clients"); check with Claude Code instead of the
Auth0 `curl` flow below, and still verify the protected-resource metadata.

The raw `curl` flow below uses a dedicated M2M application created for smoke
testing. In Auth0, authorize that application for the MCP API whose identifier
is `https://mcp.<namespace>.<your-domain>/mcp`. Keep the Bazel BEP/RBE M2M
application separate unless the operator deliberately accepts the additional
MCP trust described in step 5. For a user-interactive check, use Claude,
Codex, or another supported client through the DCR flow instead of extracting
its token.

Create the dedicated grant before requesting a token (or use Applications →
APIs → Authorize in the Auth0 dashboard):

```bash
auth0 api post client-grants --data '{
  "client_id":"<mcp-smoke-client-id>",
  "audience":"https://mcp.<namespace>.<your-domain>/mcp",
  "scope":[] }'
```

```bash
# Verify RFC 9728 protected-resource metadata first:
curl -fsS https://mcp.<namespace>.<your-domain>/.well-known/oauth-protected-resource/mcp \
  | jq -er '.resource == "https://mcp.<namespace>.<your-domain>/mcp"'

# Unauthenticated should fail:
curl -s -o /dev/null -w "%{http_code}\n" https://mcp.<namespace>.<your-domain>/mcp
# expect 401

# Authenticated should succeed and return real data. These are credentials for
# the dedicated MCP smoke M2M app, not the Bazel BEP/RBE client:
MCP_URL=https://mcp.<namespace>.<your-domain>/mcp
MCP_PROTOCOL_VERSION=2025-11-25
TOKEN=$(curl -s -X POST "https://<tenant>.auth0.com/oauth/token" \
  -H "Content-Type: application/json" \
  -d '{"client_id":"<mcp-smoke-client-id>","client_secret":"<mcp-smoke-client-secret>","audience":"https://mcp.<namespace>.<your-domain>/mcp","grant_type":"client_credentials"}' \
  | jq -er '.access_token')

mcp_request() {
  curl -fsS -X POST "$MCP_URL" \
    -H "Authorization: Bearer $TOKEN" \
    -H "Content-Type: application/json" \
    -H "Accept: application/json, text/event-stream" \
    -H "Mcp-Protocol-Version: $MCP_PROTOCOL_VERSION" \
    --data "$1"
}

# Initialize the stateless Streamable HTTP connection.
mcp_request \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"on-prem-smoke","version":"1.0"}}}' \
  | jq -e '.result.protocolVersion == "2025-11-25"'

# Discover the live catalog and fail before calling if the feature-gated tool
# is unavailable in this deployment.
TOOLS=$(mcp_request \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}')
jq -e '.result.tools | any(.name == "summarize_infrastructure_health")' \
  <<<"$TOOLS"

# Call only the canonical name confirmed by tools/list.
mcp_request \
  '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"summarize_infrastructure_health","arguments":{"timeRange":"1h"}}}' \
  | jq .
```

A real "useful tool call" means the response has actual field values (health
statuses, queue depths, latencies), not an empty/stub payload — don't stop at
"got a 200," check the content. If `summarize_infrastructure_health` is absent
from `tools/list`, verify that infrastructure metrics are configured and
enabled; do not substitute an unlisted or legacy tool name.

**VictoriaMetrics — verify more than scrape health:**

```bash
kubectl -n <namespace> port-forward svc/vmselect-vmks 8481:8481 &
curl -s --data-urlencode 'query=up{namespace="<namespace>"}' \
  "http://localhost:8481/select/0/prometheus/api/v1/query" | jq '.data.result | length'
# then confirm real business metrics exist, not just scrape-health:
curl -s "http://localhost:8481/select/0/prometheus/api/v1/label/__name__/values" \
  --data-urlencode 'match[]={namespace="<namespace>"}' \
  | jq -r '.data[]' | grep -c '^buildbarn_'
```

**Grafana — confirm the login redirect, the datasource namespace, and that
dashboard template variables aren't hardcoded to another namespace:**

```bash
curl -s -I https://grafana.<namespace>.<your-domain>/
# expect a 302 to your Auth0 tenant's /authorize endpoint

# check the datasource points at THIS namespace's VictoriaMetrics, not another:
kubectl -n <namespace> exec <grafana-pod> -c grafana -- sh -c \
  'wget -qO- --header="Authorization: Basic $(echo -n admin:$ADMIN_PW | base64)" http://localhost:3000/api/datasources' \
  | jq -r '.[] | .url'
```

Check every dashboard's template variables for hardcoded namespace/environment
values (`"type": "constant"` variables are especially easy to miss since
they're often hidden from the UI, `"hide": 2`). A hardcoded default pointing
at another namespace will silently render empty panels in your namespace, or
worse, show another environment's data on a shared cluster. This is a real
pattern found in a `hermetiq-demo` dashboard shipped by the chart — check for
it in every dashboard, not just the one it was found in.

## 9. Collecting debug info when something fails

Fastest path to signal, in order:

```bash
kubectl -n <namespace> get pods
kubectl -n <namespace> get events --sort-by=.lastTimestamp
kubectl -n <namespace> describe pod <pod>
kubectl -n <namespace> logs <pod> --all-containers
kubectl -n <namespace> get httproute,gateway -o wide
helm -n <namespace> status <release>
```

A pod in `Error`/`Failed` phase with `restartPolicy: Always` and 0 restarts
usually means the ReplicaSet already replaced it and left the dead pod
behind (common after a transient startup race or spot-node preemption) —
check `kubectl get pod <name> -o jsonpath='{.status.phase}'`; if it's
`Failed`, it's safe to `kubectl delete pod <name>` (targeting the specific
pod by name, never a namespace-wide wildcard delete) once you've confirmed
current replicas are healthy.

If a pod is stuck `Terminating` past its `deletionGracePeriodSeconds` with no
finalizers, it likely needs `kubectl delete pod <name> --grace-period=0 --force`
— but only after confirming the container already exited (check
`.status.containerStatuses[*].state.terminated`) so you're not force-deleting
something still doing real work.

## Reference Files

- `references/known-gotchas.md`: full write-up of doc gaps and chart quirks
  found during a real install test, with exact error messages and fixes.
