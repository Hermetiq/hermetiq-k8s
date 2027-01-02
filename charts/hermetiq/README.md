# Hermetiq Helm Chart

**Try it in the cloud:**
[Sign up for Hermetiq Cloud](https://dashboard.hermetiq.io/) to explore
Hermetiq and Managed Buildbarn before setting up a Kubernetes deployment.

This README is the operator reference packaged with the Hermetiq chart. It
covers the services the chart depends on, its values, the installation, and
day-2 operations. The repository's
[installation guide](https://github.com/Hermetiq/hermetiq-k8s#installation)
gives the full-stack order (routing, identity provider, metrics stack, worker
operator, Buildbarn) and sends you here for its "Install Hermetiq" step.

Already have a remote cache? Follow
[Bring your own remote cache](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bring-your-own-remote-cache.md)
to connect Hermetiq to it and skip the Buildbarn and worker operator charts.

How this README is organized:

- **Install** is a linear path. Read it top to bottom.
- **Configure** follows the blocks of the starter
  [`hermetiq-values.yaml`](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/hermetiq-values.yaml),
  in the same order as the file.
- The remaining parts are reference for optional features, production
  hardening, and operations.

## Contents

**Install**

- [Migration guides](#migration-guides)
- [What the chart installs](#what-the-chart-installs)
- [Install prerequisites](#install-prerequisites): checklist, PostgreSQL, NATS
  JetStream, DragonflyDB, Secrets
  - [Checklist](#checklist)
  - [Shared services and routing](#shared-services-and-routing)
  - [PostgreSQL](#postgresql)
  - [NATS JetStream](#nats-jetstream)
  - [DragonflyDB or Redis](#dragonflydb-or-redis)
  - [Secrets](#secrets)
- [Configure your values file](#configure-your-values-file): what to set,
  block by block
  - [Decide before the first install](#decide-before-the-first-install)
  - [Co-installing with Buildbarn](#co-installing-with-buildbarn)
  - [Inspect the packaged defaults](#inspect-the-packaged-defaults)
- [Install](#install): pre-flight checks, the command, verification
  - [Pre-flight checks](#pre-flight-checks)
  - [Run the install](#run-the-install)
  - [Verify the installation](#verify-the-installation)
  - [Next steps](#next-steps)

**Configure** (same order as `hermetiq-values.yaml`)

- [Licensing and trials](#licensing-and-trials): agreement, trials, license
  keys; the
  [licensing guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md)
  covers the rest
  - [Agreement and contact email](#agreement-and-contact-email)
  - [Trial licenses](#trial-licenses)
  - [Paid license keys](#paid-license-keys)
  - [Air-gapped licenses](#air-gapped-licenses)
  - [Status and expiry](#status-and-expiry)
  - [More about licensing](#more-about-licensing)
- [Hosts](#hosts)
- [PostgreSQL and schema management](#postgresql-and-schema-management): bootstrap, optional declared project settings, partitions
  - [Connection](#connection)
  - [Bootstrap job](#bootstrap-job)
  - [Background analytics indexes](#background-analytics-indexes)
  - [Default project](#default-project)
  - [Declared project settings](#declared-project-settings)
  - [Partition policy](#partition-policy)
  - [Maintenance CronJobs](#maintenance-cronjobs)
- [BigQuery analytics (optional)](#bigquery-analytics-optional): analytics coverage and the [BigQuery setup guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md)
  - [Chart steps](#chart-steps)
  - [Partition retention with replication](#partition-retention-with-replication)
  - [API identity](#api-identity)
  - [Rendering checks](#rendering-checks)
  - [Turning it off](#turning-it-off)
  - [Freshness alerts](#freshness-alerts)
- [ClickHouse analytics (preview)](#clickhouse-analytics-preview): the schema and the hourly load of finished builds into a ClickHouse server you run or the chart deploys through the ClickHouse Operator
  - [Deploy ClickHouse with the operator](#deploy-clickhouse-with-the-operator)
  - [Loading finished builds](#loading-finished-builds)
  - [Partition retention with ClickHouse](#partition-retention-with-clickhouse)
  - [Parity, shadow reads, and serving queries](#parity-shadow-reads-and-serving-queries)
- [Routing](#routing): providers, TLS, gateway policies for Envoy Gateway,
  kgateway and other implementations, timeouts
  - [Providers](#providers)
  - [TLS certificates](#tls-certificates)
  - [Gateway policies](#gateway-policies)
  - [Envoy Gateway policies](#envoy-gateway-policies)
  - [kgateway](#kgateway)
  - [Other Gateway API implementations](#other-gateway-api-implementations)
  - [Dashboard gRPC-web forwarding](#dashboard-grpc-web-forwarding)
  - [Route timeouts](#route-timeouts)
  - [Client connection tuning for high-RTT clients](#client-connection-tuning-for-high-rtt-clients)
- [Redis-compatible cache](#redis-compatible-cache)
- [NATS ingest and stream configuration](#nats-ingest-and-stream-configuration):
  partitions, stream configuration, build event backpressure
  - [Stream partitions](#stream-partitions)
  - [Stream configuration](#stream-configuration)
  - [Actions without a known invocation](#actions-without-a-known-invocation)
  - [Build event backpressure](#build-event-backpressure)
- [Observability](#observability): OpenTelemetry, VictoriaMetrics, dashboards
  - [OpenTelemetry](#opentelemetry)
  - [Metrics-backed infrastructure tools](#metrics-backed-infrastructure-tools)
  - [Completed-action worker metadata](#completed-action-worker-metadata)
  - [PromQL query configuration](#promql-query-configuration)
  - [Dashboards and scrape objects](#dashboards-and-scrape-objects)
  - [VictoriaLogs](#victorialogs)
- [Workload identity](#workload-identity)
- [Application settings](#application-settings)
- [Authentication and SSO](#authentication-and-sso): OIDC, gRPC and MCP
  authentication, project access, CAL trust, sign-in
  - [OIDC provider](#oidc-provider)
    - [Cloudflare Access](#cloudflare-access)
  - [gRPC authentication](#grpc-authentication)
  - [Independent publisher signing keys and rotation](#independent-publisher-signing-keys-and-rotation)
  - [Project access policy](#project-access-policy)
  - [Application images](#application-images)
  - [External Auth0 credential helpers](#external-auth0-credential-helpers)
  - [Browser authorization and independent JWT profiles](#browser-authorization-and-independent-jwt-profiles)
  - [Optional SCIM provisioning](#optional-scim-provisioning)
  - [Completed Action Logger trust](#completed-action-logger-trust)
  - [MCP authentication](#mcp-authentication)
  - [API keys for builds](#api-keys-for-builds)
  - [Admin access](#admin-access)
  - [Optional Helm-managed administrator roster](#optional-helm-managed-administrator-roster)
  - [Dashboard sign-in](#dashboard-sign-in)
  - [Grafana SSO](#grafana-sso)
- [Workload sizing, scheduling, and availability](#workload-sizing-scheduling-and-availability)
  - [Replicas and resources](#replicas-and-resources)
  - [Node scheduling](#node-scheduling)
  - [Pod disruption budgets and anti-affinity](#pod-disruption-budgets-and-anti-affinity)
  - [API gRPC response size](#api-grpc-response-size)
  - [Additional environment variables](#additional-environment-variables)
- [Dashboard](#dashboard): feature flags, Quickstart
  - [Feature flags](#feature-flags)
  - [Quickstart customization](#quickstart-customization)
- [ServiceAccount tokens and RBAC](#serviceaccount-tokens-and-rbac)
  - [Token mounting](#token-mounting)
  - [RBAC rules](#rbac-rules)
- [External configuration ConfigMaps](#external-configuration-configmaps)
  - [Cache TTL configuration](#cache-ttl-configuration)

**Optional features**

- [Progress log storage](#progress-log-storage)
  - [S3-compatible storage](#s3-compatible-storage)
  - [Retention and sizing](#retention-and-sizing)
- [Cache-event analytics](#cache-event-analytics)
  - [Remove the old cache event streams](#remove-the-old-cache-event-streams)
- [Per-action detail without remote execution](#per-action-detail-without-remote-execution)
- [RBE Infrastructure](#rbe-infrastructure)
  - [Drain and replace a worker](#drain-and-replace-a-worker)
- [Barn Owl AI assistant](#barn-owl-ai-assistant)
  - [Enable Barn Owl](#enable-barn-owl)
  - [Anthropic-compatible gateways](#anthropic-compatible-gateways)
  - [Policy and budgets](#policy-and-budgets)
  - [Streaming timeout](#streaming-timeout)
  - [JEV model routing](#jev-model-routing)
  - [Verify Barn Owl](#verify-barn-owl)
- [Cost reporting](#cost-reporting)

**Production readiness**

- [Large-scale deployments and high-throughput ingest](#large-scale-deployments-and-high-throughput-ingest)
- [Security hardening](#security-hardening): pod security, network policies,
  [outbound connections](#outbound-connections)
  - [Pod and container security context](#pod-and-container-security-context)
  - [Network policies](#network-policies)
  - [Outbound connections](#outbound-connections)

**Operate**

- [Operations](#operations): logs, subscribers, partitions, NATS, Secret
  rotation, upgrades
  - [Inspect Pods and logs](#inspect-pods-and-logs)
  - [Pause and resume subscribers](#pause-and-resume-subscribers)
  - [Inspect database partitions](#inspect-database-partitions)
  - [Inspect NATS and the dead-letter queue](#inspect-nats-and-the-dead-letter-queue)
  - [Rotate Secrets](#rotate-secrets)
  - [Temporary image overrides](#temporary-image-overrides)
  - [Upgrade and uninstall](#upgrade-and-uninstall)
- [Troubleshooting](#troubleshooting)

**Project**

- [Local chart development](#local-chart-development)
  - [Maintain PromQL and dashboards](#maintain-promql-and-dashboards)
- [License](#license)

## Migration guides

For upgrades from 1.0.x to 1.1.0, follow the [PostgreSQL upgrade guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/database-upgrade-from-1.0.4.md): it covers the rollup cutover, database lock waits, a Helm `--timeout` long enough for the schema hook, and the checks to run afterwards. With [BigQuery analytics](#bigquery-analytics-optional), apply the analytics module from `hermetiq-v1.1.0` straight after the chart upgrade; see [Upgrading from contract 1.1.0 (Hermetiq 1.0.4) to 2.1.0](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#operations).

> [!IMPORTANT]
> For upgrades from a chart version earlier than `1.0.0`, follow the
> [Hermetiq migration guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/migrate-to-1.0.0-hermetiq.md)
> before upgrading. It covers project authorization, dashboard authentication,
> and the coordinated CDC upgrade with Buildbarn and the worker operator.

## What the chart installs

| Workload | Kind | Role | Service ports |
|---|---|---|---|
| `grpc-api` | Deployment | Hermetiq API: gRPC and gRPC-web, REST, and the MCP server. Runs the optional Barn Owl prompt-runtime sidecar. | 50091 (gRPC), 80 (REST), 5150 (MCP) |
| `bep-nats-pub` | Deployment, optional HPA | Publisher: authenticates Bazel Build Event Protocol (BEP) streams and Buildbarn completed-action logs, then publishes them to NATS JetStream. | 50091 (gRPC) |
| `bep-nats-sub-<i>` | One Deployment per stream partition | Subscribers: each consumes one partition in order and writes to PostgreSQL. | none |
| `web-ui` | Deployment | Dashboard, behind an oauth2-proxy sidecar. | 80 |
| `grafana-oauth2-proxy` | Deployment | Single sign-on proxy in front of an existing Grafana. | 80 |
| `database-schema-bootstrap` | Job (Helm hook) | Creates and migrates the database schema and required indexes on install and upgrade. | none |
| `database-index-provisioning-<revision>` | Job | Builds and repairs analytics indexes after schema migration, without blocking the upgrade hook. | none |
| `partition-maintenance`, `progresses-partition-maintenance`, `target-trends-refresh-short`, and `target-trends-refresh-long` when `targetTrendsRefresh.longSchedule` is set | CronJobs | Partition maintenance and trend refreshes. | none |
| `olap-ship` | CronJob, only with `olap.clickhouse.enabled` | Loads finished builds into ClickHouse ([preview](#clickhouse-analytics-preview)). | none |

The chart also renders the `bep-nats` ServiceAccount and its Roles, ConfigMaps
for shared settings and Grafana dashboards, PodDisruptionBudgets, two
`VMPodScrape` objects for NATS and DragonflyDB metrics, and the routing
resources for the provider you select: Gateway API `GRPCRoute` and
`HTTPRoute`, an HTTPRoute-only GKE Gateway, Contour `HTTPProxy`, or classic
`Ingress`. NetworkPolicies are optional.

Bazel streams build events to the publisher, which authenticates the caller
and publishes to partitioned JetStream streams. One subscriber Deployment per
partition writes those events to PostgreSQL. The API serves the dashboard,
gRPC clients, and MCP clients from PostgreSQL, with the Redis-compatible store
as its application cache. The repository README has the
[architecture diagrams](https://github.com/Hermetiq/hermetiq-k8s#architecture).

The chart does not install PostgreSQL, a Redis-compatible cache, NATS,
VictoriaMetrics, Grafana, an OpenTelemetry Collector, KEDA, a Gateway or
ingress controller, cert-manager, or an identity provider. Many organizations
already run these; the prerequisites below and the repository guide cover the
rest.

## Install prerequisites

Everything in this section must exist before `helm` runs. Start with the
namespace, if the repository guide has not already created it:

```bash
kubectl create namespace hermetiq
```

Commands in this README use the `hermetiq` namespace; substitute your own if
it differs. They also assume your shell is in the copied values directory from
the repository's
[prepare custom values](https://github.com/Hermetiq/hermetiq-k8s#prepare-custom-values)
step. The chart renders into the release namespace unless `namespaceOverride`
names another.

### Checklist

Required for every install:

- [ ] Kubernetes 1.32 or newer and Helm 3.8 or newer, with capacity for the
  chart's workloads; see [Replicas and resources](#replicas-and-resources).
- [ ] A Gateway API, Contour, or Ingress controller, with DNS and TLS for the
  chart's [hosts](#hosts).
- [ ] An OIDC identity provider.
  [Authentication and SSO](#authentication-and-sso) lists what to register.
- [ ] Project grants for the Bazel and CI identities that publish builds; see
  [Project access policy](#project-access-policy).
- [ ] [PostgreSQL](#postgresql) 16 or newer with `pg_partman` 5.x.
- [ ] [NATS JetStream](#nats-jetstream) with at least three servers, or a
  one-replica stream configuration for a single-server test cluster.
- [ ] [DragonflyDB or another Redis-compatible cache](#dragonflydb-or-redis).
- [ ] An OTLP endpoint for the required `otel.endpoint` value; see
  [OpenTelemetry](#opentelemetry).
- [ ] The VictoriaMetrics operator CRDs, or the chart's two pod scrapes turned
  off; see [Dashboards and scrape objects](#dashboards-and-scrape-objects).
- [ ] A work email address and outbound HTTPS to the license services, or an
  air-gapped license; see [Licensing and trials](#licensing-and-trials).
- [ ] The [Secrets](#secrets) that the values file references.

Required for some installs:

- [ ] With Buildbarn in the cluster: its workers' pod CIDR and the
  VictoriaMetrics query URL; see
  [Co-installing with Buildbarn](#co-installing-with-buildbarn).
- [ ] At high build volume: an object-storage bucket and workload identity, or
  S3 access keys in a Secret, for build logs; see
  [Progress log storage](#progress-log-storage).

### Shared services and routing

The repository guide covers the pieces this chart shares with the Buildbarn
and worker operator charts. If you arrived from it, they are already in
place. Otherwise complete them first:

- [Routing, DNS, and TLS](https://github.com/Hermetiq/hermetiq-k8s#prepare-routing-dns-and-tls):
  the Gateway, Contour, or Ingress controller that `routing.provider` will
  use. Chart-managed TLS with Contour or Ingress also needs cert-manager and
  an issuer; see [TLS certificates](#tls-certificates).
- [Identity provider](https://github.com/Hermetiq/hermetiq-k8s#identity-provider):
  the OIDC applications and the `oauth2-proxy-client` Secret.
- [VictoriaMetrics and OpenTelemetry](https://github.com/Hermetiq/hermetiq-k8s#victoriametrics-and-opentelemetry):
  the VictoriaMetrics stack, which supplies the operator CRDs, the query
  endpoint, and Grafana, and the OpenTelemetry Collector, which is the OTLP
  endpoint the starter values point at.
- [KEDA](https://github.com/Hermetiq/hermetiq-k8s#keda): needed later for
  operator-managed worker pools, not by this chart.

### PostgreSQL

PostgreSQL is Hermetiq's system of record; NATS is an ingest buffer and
DragonflyDB is a rebuildable cache. Provision:

- PostgreSQL 16 or newer, with the `pg_partman` extension, version 5.x,
  installed on the server.
- A UTF-8 database owned by a dedicated Hermetiq user. The owner must be able
  to create and alter tables, indexes, functions, materialized views, and
  partitions.
- Encrypted connections, and network access from the Hermetiq namespace.
- Backups with tested restores, and storage, I/O, and WAL capacity for your
  BEP ingest volume and retention.

For a new database, run the equivalent of the following as a PostgreSQL
administrator, using the database and user names from your values file:

```sql
CREATE ROLE hermetiq_helm LOGIN PASSWORD '<db-password>';
CREATE DATABASE hermetiq_helm OWNER hermetiq_helm ENCODING 'UTF8' TEMPLATE template0;
\connect hermetiq_helm
CREATE EXTENSION IF NOT EXISTS pg_partman;
```

Store the same password in the Secret the starter values reference. It must
exist before the install, because the schema bootstrap hook runs before Helm
creates any chart-managed Secret:

```bash
kubectl -n hermetiq create secret generic postgres-db \
  --from-literal=password='<db-password>'
```

The matching values are under
[PostgreSQL and schema management](#postgresql-and-schema-management). Choose
the partition interval and retention there before the first install.

### NATS JetStream

The
[NATS starter values](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/nats-values.yaml)
enable JetStream and create a three-server NATS StatefulSet with one JetStream
volume per Pod. Review two settings before installing:

- `config.jetstream.fileStore.pvc.storageClassName` is `premium-rwo`, from the
  GKE example. Replace it with a StorageClass available in your cluster; on
  EKS, use `gp3` if that class is installed. An unavailable class leaves the
  JetStream PVCs unbound and the Pods Pending.
- The volume size and resource requests. For high partition counts, see
  [Large-scale deployments](#large-scale-deployments-and-high-throughput-ingest).

```bash
kubectl get storageclass
helm repo add nats https://nats-io.github.io/k8s/helm/charts/
helm repo update
helm upgrade --install --namespace hermetiq nats nats/nats \
  --version 2.15.3 \
  --values nats-values.yaml
```

> **Warning:** Hermetiq's packaged stream configuration places the
> `BEP_BUILD_TOOL` stream on three replicas, which JetStream can only do on a
> cluster of three or more NATS servers. Against a single server, stream
> creation fails when the subscribers start and no build events are ingested.
> For a single-server test setup, supply a stream configuration with
> `"replicas": 1`; see [Stream configuration](#stream-configuration).

If you run NATS another way, match the starter: clustering with three servers,
JetStream enabled with both file and memory storage, and `max_payload` raised
to 16MB. Hermetiq creates its own streams; set `nats.url` to the NATS client
Service.

### DragonflyDB or Redis

Hermetiq needs a Redis-compatible cache. The starter values use DragonflyDB,
run with `--cache_mode=true --dbnum=4`. Create its password Secret first:

```bash
kubectl -n hermetiq create secret generic dragonfly-auth \
  --from-literal=password="$(openssl rand -base64 24)"
```

If the DragonflyDB operator is already installed, review and apply the
[example instance](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/dragonflydb-operator-crd-instance.yaml):

```bash
kubectl explain dragonflies.dragonflydb.io
kubectl -n hermetiq apply \
  -f dragonflydb-operator-crd-instance.yaml
```

Otherwise, install the standalone chart with the
[starter values](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/dragonflydb-values.yaml):

```bash
helm upgrade --install --namespace hermetiq dragonfly \
  oci://ghcr.io/dragonflydb/dragonfly/helm/dragonfly \
  --version v2.2.1 \
  --values dragonflydb-values.yaml
```

To use an existing Redis-compatible service instead, skip the install and
point `redis.host` and its password Secret at that service; see
[Redis-compatible cache](#redis-compatible-cache).

### Secrets

The chart reads credentials from Secrets that you create in the release
namespace.

| Secret | Keys | Read by | Needed |
|---|---|---|---|
| `postgres-db` | `password` | bootstrap Job, API, publisher, subscribers, maintenance CronJobs | Always. Create it before the install. |
| `dragonfly-auth` | `password` | DragonflyDB and the Hermetiq workloads | Always, with the starter values. |
| `oauth2-proxy-client` | `OAUTH2_PROXY_CLIENT_ID`, `OAUTH2_PROXY_CLIENT_SECRET`, `OAUTH2_PROXY_COOKIE_SECRET` | dashboard, Grafana proxy, API, and the optional Buildbarn Browser proxy | When dashboard or Grafana sign-in is enabled, which is the default. |
| `hermetiq-license` | `license.key`, plus `license.lic` when air-gapped | API, publisher | Paid and air-gapped licenses only; see [Paid license keys](#paid-license-keys). |
| `anthropic-api` | `ANTHROPIC_API_KEY` | API and its prompt-runtime sidecar | Only with [Barn Owl](#barn-owl-ai-assistant). |
| `jev-api-key` | `JEV_API_KEY` | API | Only with [JEV model routing](#jev-model-routing). |

These are the names used by the starter values and by the examples in this
README. If you choose other names, change the matching `existingSecret` value.
The key names inside `oauth2-proxy-client` are fixed. The application creates
and maintains `hermetiq-license-state` itself; do not create or edit it.

The repository guide creates `oauth2-proxy-client` during identity-provider
setup. If you have not created it yet:

```bash
kubectl -n hermetiq create secret generic oauth2-proxy-client \
  --from-literal=OAUTH2_PROXY_CLIENT_ID='<client-id>' \
  --from-literal=OAUTH2_PROXY_CLIENT_SECRET='<client-secret>' \
  --from-literal=OAUTH2_PROXY_COOKIE_SECRET="$(openssl rand -base64 32 | tr -- '+/' '-_')"
```

[Rotate Secrets](#rotate-secrets) lists the workloads to restart when one of
these changes.

## Configure your values file

Start from the
[starter values](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/hermetiq-values.yaml)
and edit your copied `hermetiq-values.yaml`. The starter holds the main
inputs; the chart's
[`values.yaml`](https://github.com/Hermetiq/hermetiq-k8s/blob/main/charts/hermetiq/values.yaml)
documents every setting.

Work through the file top to bottom. Each row names what to set in one block
and what happens if you leave the starter's example in place. The last column
links to the section that explains the block.

| Block | Set | If you skip it | Details |
|---|---|---|---|
| `license` | `contactEmail` to a real work address; keep `agreement.accepted: true` | Rendering fails without both. The application refuses to start with the starter's `build-team@example.com` placeholder. | [Licensing and trials](#licensing-and-trials) |
| `hosts` | `domainBase` | Rendering fails. Your DNS, TLS, and OIDC callbacks must cover the hosts derived from it. | [Hosts](#hosts) |
| `bootstrap` | `retentionDays`, `partitionInterval` | The starter's 30 days and 6-hour partitions are seeded at first install, and changing these two values later has no effect. `retentionPerTable` can change single tables on any upgrade. The chart creates a default project either way. | [Partition policy](#partition-policy), [Default project](#default-project) |
| `postgres` | `host`, `database`, `user`, `password.existingSecret` | Rendering fails, or the bootstrap hook fails when the Secret is missing. | [PostgreSQL and schema management](#postgresql-and-schema-management) |
| `olap` | Leave commented out unless you run the BigQuery analytics store; set each part at the step its setup guide names | Analytics read PostgreSQL, with history limited to its retention. | [BigQuery analytics (optional)](#bigquery-analytics-optional) |
| `routing`, `gateway` | `routing.provider`; `gateway.name` and, if needed, `gateway.namespace` | Rendering fails without `gateway.name`. On a controller other than Envoy Gateway, the starter's Envoy policy kinds fail to install; set `gateway.policies` to `kgateway` or `none` there. | [Routing](#routing), [Gateway policies](#gateway-policies) |
| `redis` | `host`, `password.existingSecret` | Rendering fails. | [Redis-compatible cache](#redis-compatible-cache) |
| `nats` | `url` | Rendering fails. Against a single-server NATS, no builds are ingested. | [NATS ingest and stream configuration](#nats-ingest-and-stream-configuration) |
| `otel` | `endpoint`, with scheme and port | Rendering fails. | [OpenTelemetry](#opentelemetry) |
| `victoriaMetrics` | `baseUrl` to your vmselect read endpoint | Metrics-backed MCP tools and the RBE Infrastructure page have no data. | [Observability](#observability) |
| `gcpWorkloadIdentity` | On GKE with object storage, BigQuery or Google-authenticated cache reads, the Google service account. Otherwise remove the block; the chart default is off. | Rendering fails when it is enabled without a service account. | [Workload identity](#workload-identity) |
| `app` | `streamPartitionCount` | The chart partition count applies. | [Stream partitions](#stream-partitions), [Application settings](#application-settings) |
| `authorization` | Trusted administrator groups and project grants for users and CI | Authenticated humans receive Viewer access by default; publishing requires Builder or Admin access. Email allowlists do not grant installation administration. | [Project access policy](#project-access-policy), [Admin access](#admin-access) |
| `oidc` | `issuerUrl`, exactly as it appears in your tokens; keep a trailing slash only if the tokens have one | Rendering fails. | [OIDC provider](#oidc-provider) |
| `api` | `replicas`, `resources` | The starter's small sizing applies. | [Replicas and resources](#replicas-and-resources) |
| `publisher` | `trustedCalCidrs` when Buildbarn workers report here; `replicas`, `resources` | Every completed-action call is rejected with `UNAUTHENTICATED` and remote-execution action telemetry stops arriving. | [Completed Action Logger trust](#completed-action-logger-trust) |
| `dashboard` | `oauth2Proxy.client.existingSecret`; optionally `oauth2Proxy.backendLogoutUrl` | Rendering fails without client credentials. Without the logout URL, signing out clears only the local cookie. | [Dashboard sign-in](#dashboard-sign-in) |
| `rbe`, `assistant` | Leave commented out unless you want the feature | The RBE Infrastructure page and Barn Owl stay hidden. | [RBE Infrastructure](#rbe-infrastructure), [Barn Owl AI assistant](#barn-owl-ai-assistant) |
| `rbac` | Keep `mode: namespace`; add `rules.rbeFleet: true` with `rbe` | The RBE Infrastructure page lacks fleet data. | [ServiceAccount tokens and RBAC](#serviceaccount-tokens-and-rbac) |

Replace every placeholder, including the example domain `helm.hermetiq.dev`
wherever it appears, and confirm that each Secret and Service the file names
exists.

### Decide before the first install

Settle these before running the install. The first three are hard to change
afterwards, and the fourth fails without an error:

- The partition interval and retention under `bootstrap` seed `pg_partman`
  once; see [Partition policy](#partition-policy).
- `app.streamPartitionCount` fixes the stream and subscriber topology; see
  [Stream partitions](#stream-partitions).
- The license is bound to the UID of the release Namespace, which changes if
  the namespace is deleted and recreated; see
  [License identity and state](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#license-identity-and-state).
  Without a key, the install depends on its trial: with
  `license.trial.enabled: false` it does not start, and a trial that can't be
  issued stops it after 24 hours. Allow egress to the license services or
  create the key Secret first; see
  [Installs without a license](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#installs-without-a-license)
  and [Outbound connections](#outbound-connections).
- An empty `publisher.trustedCalCidrs` drops Buildbarn's action telemetry; see
  [Completed Action Logger trust](#completed-action-logger-trust).

The starter values and chart defaults also assume a particular platform.
Change whichever of these does not match your cluster:

- `routing.provider: gateway` on Envoy Gateway, with its policy kinds and
  `gateway.clientTrafficPolicy` enabled; see [Routing](#routing).
- `gcpWorkloadIdentity` for GKE; see [Workload identity](#workload-identity).
- Services named `nats`, `dragonfly`, `otel-collector`, and `vmselect-vmks` in
  the `hermetiq` namespace.
- A Grafana Service named `vm-grafana`. The chart renders a Grafana route and
  a sign-in proxy in front of it by default; see [Grafana SSO](#grafana-sso).
- amd64 Linux nodes, which the chart's default node selector requires; see
  [Node scheduling](#node-scheduling).

### Co-installing with Buildbarn

When the Buildbarn chart runs in the same cluster:

- Set `publisher.trustedCalCidrs` to the pod CIDR its workers run in.
- Keep the starter's `victoriaMetrics` settings, with `baseUrl` at your
  vmselect endpoint; see
  [Metrics-backed infrastructure tools](#metrics-backed-infrastructure-tools).
- Enable `gateway.clientTrafficPolicy` in only one of the two charts when
  they share a Gateway.
- If Buildbarn runs in another namespace, set `bootstrap.projectNamespace` to
  it and grant the `bep-nats` ServiceAccount read access there; see
  [ServiceAccount tokens and RBAC](#serviceaccount-tokens-and-rbac).
- If FUSE-based workers share the Hermetiq namespace, that namespace needs the
  `privileged` Pod Security level; see
  [Pod and container security context](#pod-and-container-security-context).
- Run Hermetiq with the Buildbarn chart from the same
  [supported chart bundle](https://github.com/Hermetiq/hermetiq-k8s#supported-chart-bundle).
  Hermetiq reads and validates the Buildbarn configuration that chart
  renders, and the two are upgraded together.

### Inspect the packaged defaults

Read the exact defaults and README of the version you are installing before
writing advanced overrides:

```bash
helm show values oci://ghcr.io/hermetiq/hermetiq --version 1.3.0
helm show readme oci://ghcr.io/hermetiq/hermetiq --version 1.3.0
```

## Install

### Pre-flight checks

Run these before installing. Use the namespace and Service names from your own
values where they differ from the starter.

1. Look for placeholders left in the values files. Matches inside comments are
   harmless, and so is one that a later `--values` file overrides, such as the
   issuer and authorization lists that `hermetiq-values-entra.yaml` replaces:

   ```bash
   grep -nE '<[A-Za-z-]+>|example\.com|helm\.hermetiq\.dev' hermetiq-values*.yaml
   ```

2. Confirm that the Secrets and Service endpoints the starter values reference
   exist. Every endpoint should have at least one ready address:

   ```bash
   kubectl -n hermetiq get secret postgres-db dragonfly-auth oauth2-proxy-client
   kubectl -n hermetiq get endpoints nats dragonfly otel-collector vmselect-vmks vminsert-vmks
   kubectl -n hermetiq rollout status deployment/otel-collector --timeout=5m
   ```

3. Confirm that NATS is ready and JetStream is enabled:

   ```bash
   kubectl -n hermetiq rollout status statefulset/nats --timeout=5m
   kubectl -n hermetiq exec -it \
     "$(kubectl -n hermetiq get pods -l app.kubernetes.io/component=nats-box \
       -o jsonpath='{.items[0].metadata.name}')" \
     -- nats server check jetstream
   ```

4. Check the CRDs for the features you enabled. For pod scrapes, verify
   `vmpodscrapes.operator.victoriametrics.com`. For Gateway API, check
   `HTTPRoute`, `GRPCRoute`, and the policy group selected in your values:

   ```bash
   kubectl api-resources --api-group=gateway.networking.k8s.io
   # gateway.policies=kgateway
   kubectl api-resources --api-group=gateway.kgateway.dev
   # gateway.policies=envoyGateway
   kubectl api-resources --api-group=gateway.envoyproxy.io
   ```

   Envoy Gateway must also enable its patch-policy extension and use the
   configured dashboard listener names; see
   [Dashboard gRPC-web forwarding](#dashboard-grpc-web-forwarding).

5. Confirm the external pieces: the OIDC issuer's discovery document is
   reachable, the dashboard callback URL and BEP audience are registered, and
   the Gateway or Ingress controller has a ready address. For chart-managed
   Contour or Ingress certificates, cert-manager and the issuer must be ready
   too. KEDA is only needed later, for operator-managed worker pools.

6. Render the chart with your values. Validation is strict, and the error
   names the first missing or conflicting value:

   ```bash
   helm template hmq oci://ghcr.io/hermetiq/hermetiq \
     --version 1.3.0 \
     --namespace hermetiq \
     --values hermetiq-values.yaml > /dev/null
   ```

### Run the install

Install the pinned OCI release:

```bash
helm upgrade --install --namespace hermetiq hmq \
  oci://ghcr.io/hermetiq/hermetiq \
  --version 1.3.0 \
  --values hermetiq-values.yaml
```

If the command fails before creating resources, rerun the `helm template`
step with `--debug` and read the validation error before changing a value.

### Verify the installation

Wait for the bootstrap hook and the core Deployments:

```bash
helm status hmq -n hermetiq
kubectl -n hermetiq get jobs
kubectl -n hermetiq get deploy \
  -l app.kubernetes.io/part-of=hermetiq
kubectl -n hermetiq rollout status deployment/grpc-api --timeout=5m
kubectl -n hermetiq rollout status deployment/bep-nats-pub --timeout=5m
kubectl -n hermetiq rollout status deployment/web-ui --timeout=5m
```

The number of `bep-nats-sub-*` Deployments should equal
`app.streamPartitionCount`. List them, then every Pod with its readiness and
image:

```bash
kubectl -n hermetiq get deploy -l app.kubernetes.io/component=subscriber
kubectl -n hermetiq get pods \
  -o custom-columns='NAME:.metadata.name,READY:.status.containerStatuses[*].ready,IMAGE:.spec.containers[*].image'
```

With the starter values, expect `bep-nats-pub-*`, `bep-nats-sub-*`,
`grpc-api-*`, `web-ui-*`, and `grafana-oauth2-proxy-*` Pods to be `Running`
with every container ready.
Pods of completed Jobs, such as `database-schema-bootstrap-*` and a scheduled
`progresses-partition-maintenance-*` run, show `Completed`; that is healthy.
If the shared services live in the same namespace, their Pods appear too:
DragonflyDB, KEDA, three NATS servers, the OpenTelemetry Collector, and
VictoriaMetrics, including `vmstorage-*` and `vmselect-*`. Pod suffixes,
replica counts, and the services present depend on your values.

Check the Services and their endpoints, then the routing resources. Run only
the lines for your `routing.provider`: kubectl fails the whole command when
any kind in the list is not installed in the cluster.

```bash
kubectl -n hermetiq get svc,endpoints grpc-api web-ui bep-nats-pub

# routing.provider: gateway
kubectl -n hermetiq get grpcroute,httproute
kubectl -n hermetiq get backendtrafficpolicy   # Envoy Gateway only
kubectl -n hermetiq get trafficpolicy          # kgateway only
# routing.provider: gateway-httproute-only
kubectl -n hermetiq get httproute,healthcheckpolicy,gcpbackendpolicy
# routing.provider: contour
kubectl -n hermetiq get httpproxy
# routing.provider: ingress
kubectl -n hermetiq get ingress
```

Check that the streams exist and that the application stored its license
state:

```bash
kubectl -n hermetiq exec -it \
  "$(kubectl -n hermetiq get pods -l app.kubernetes.io/component=nats-box \
    -o jsonpath='{.items[0].metadata.name}')" \
  -- nats stream report

kubectl -n hermetiq get secret hermetiq-license-state
```

Then query the license endpoint as described under
[Status and expiry](#status-and-expiry). The install notes that Helm prints
list the external endpoints and the licensing mode in effect.

### Next steps

Resolve Pods stuck in `Pending` or `CrashLoopBackOff`, containers that are not
ready, and failed Jobs before continuing;
[Troubleshooting](#troubleshooting) lists the common causes. When the
installation is healthy:

1. [Install the BB Worker Operator](https://github.com/Hermetiq/hermetiq-k8s#install-the-worker-operator).
2. [Install Buildbarn and its worker pools](https://github.com/Hermetiq/hermetiq-k8s#install-buildbarn-and-worker-pools).
3. Sign in to the dashboard as an administrator and review Project Settings;
   see
   [post-installation configuration](https://github.com/Hermetiq/hermetiq-k8s#post-installation-configuration).
4. After the first scheduled `partition-maintenance` run, confirm that it
   completed and that every table's partitions reach ahead of now; see
   [Inspect database partitions](#inspect-database-partitions).

Come back to the reference sections below when your environment needs them.

## Licensing and trials

**Values:** `license`. The starter sets `contactEmail` and
`agreement.accepted`.

The Hermetiq container images are proprietary software and need a license to
run. A new install can start on an automatic 30-day trial.

### Agreement and contact email

`license.agreement.accepted` must be `true`. The images are distributed under
the Hermetiq Software License Agreement, packaged with this chart as
`SOFTWARE-LICENSE-AGREEMENT.md` and published at `license.agreement.url`.
Rendering fails until acceptance is confirmed, and the install notes repeat
the URL.

`license.contactEmail` is required: rendering fails without a syntactically
valid address. Use a real work address: the application refuses to start with
the starter's `build-team@example.com` placeholder.

### Trial licenses

With no license key configured, the application issues itself a 30-day trial
against `license.contactEmail` on first start and stores the key in the
`hermetiq-license-state` Secret. Trials are bound to the release Namespace;
see
[License identity and state](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#license-identity-and-state).

Trial issuance needs outbound HTTPS to `license.saasUrl` (default
`https://api.cloud-usc1.hermetiq.io`), and periodic validation needs
`https://api.keygen.sh`. `HTTPS_PROXY` is honored. Validation runs off the
request path and is cached, so a transient outage of the licensing service
does not interrupt requests.

To convert a trial to a paid license, contact support@hermetiq.com. The
existing license is upgraded in place under the same key, and the Pods pick
it up at their next scheduled validation: normally within 4 hours, or up to
24 hours if the install has already lapsed. No cluster change is needed.

With `license.trial.enabled: false` and no key, the API and publisher exit at
startup; see
[Installs without a license](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#installs-without-a-license).

### Paid license keys

A key Secret is needed only for a license issued directly, without a trial,
and for air-gapped installs. Put the key in a Secret named `hermetiq-license`
under the data key `license.key`:

```bash
kubectl -n hermetiq create secret generic hermetiq-license \
  --from-literal=license.key='<key>'
```

Unless `license.key.existingSecret` names a different Secret, the chart mounts
`hermetiq-license` as an optional volume. Creating the Secret after the
install therefore loads the key with no values change and no rollout.

To use a Secret with other names, set `license.key.existingSecret` and
`license.key.existingSecretKey`. That is a values change, so it takes a
`helm upgrade` and a rollout. `license.key.value` is the inline alternative:
the chart then creates the `hermetiq-license` Secret itself.

### Air-gapped licenses

Set `license.airGapped: true` and `license.trial.enabled: false`, and name a
Secret that holds both the license key and a checked-out license file in
`license.key.existingSecret`. The
[licensing guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#air-gapped-licenses)
has the data keys and how to renew.

### Status and expiry

The status endpoint and the `hermetiq_license_*` metrics expose expiry and
grace state for alerting. You can check the status at any time, even while
Pods are unready. `kubectl port-forward` blocks, so run it in one terminal:

```bash
kubectl -n hermetiq port-forward deploy/grpc-api 8008
```

Then query the endpoint from another:

```bash
curl -fsS localhost:8008/api/v1/license/status
```

When a license lapses past its grace window, the `grpc-api` and
`bep-nats-pub` Pods report 0/N ready on the `license` readiness check, and
restarted Pods enter `CrashLoopBackOff` until a valid license is installed.
`kubectl describe pod` and the Pod logs name the expiry, the end of the grace
window, and the fix. Subscribers and the dashboard keep running, no data is
deleted, and ingest and API access resume where they left off. Note that
`helm upgrade --wait` blocks while Pods are unready.

### More about licensing

The
[licensing guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md)
covers the rest:

- [Installs without a license](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#installs-without-a-license)
- [How long an install keeps serving](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#how-long-an-install-keeps-serving)
  when its license is missing, expired, rejected or can't be verified
- [License identity and state](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#license-identity-and-state),
  including the RBAC the license needs
- [Moving a license to a new namespace or cluster](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#moving-a-license-to-a-new-namespace-or-cluster)

## Hosts

**Values:** `hosts`. The starter sets `domainBase`.

External hostnames derive from `hosts.domainBase`. Override any of them
individually when your naming scheme differs. Do not use template expressions
in `hosts.*`; several templates read these values verbatim.

| Default host | Value | Serves |
|---|---|---|
| `dashboard.<domainBase>` | `hosts.dashboard` | Hermetiq dashboard (`web-ui`) |
| `bep.<domainBase>` | `hosts.bepGrpc` | BEP ingest gRPC endpoint that Bazel streams build events to |
| `api.<domainBase>` | `hosts.apiGrpc` | Hermetiq gRPC API |
| `api-web.<domainBase>` | `hosts.api` | Hermetiq web and REST API |
| `mcp.<domainBase>` | `hosts.mcp` | Hermetiq MCP server |
| `grafana.<domainBase>` | `hosts.grafana` | Grafana behind the SSO proxy; rendered while `gateway.routes.grafanaEnabled: true`, the default |

Register DNS records, TLS certificates, and OIDC callback URLs for these hosts
before installing; a wildcard for `*.<domainBase>` covers the defaults.
[Routing](#routing) configures the routes that expose them.

Several other defaults derive from `domainBase`. Set the value in the right
column only when your deployment uses a different address:

| Derived default | Override with |
|---|---|
| Buildbarn Browser link, `https://browser.<domainBase>` | `bootstrap.namespaceBrowserUrl` |
| Grafana overview dashboard, `https://grafana.<domainBase>/d/hermetiq-demo` | `bootstrap.namespaceDashboardUrl` and `victoriaMetrics.dashboardUrl`; `hosts.grafana` changes the host for both |
| Host Hermetiq accepts in Bazel's `bytestream://` links, `bb.<domainBase>` | `bootstrap.namespaceBytestreamHostAliases`; `dashboard.remoteCacheUrl` also changes it |
| BEP token audience, `https://bep.<domainBase>` | `publisher.jwks.audience` |
| MCP resource, `https://mcp.<domainBase>` | `api.mcpResourceUrl` |
| Quickstart remote-cache URL, `grpcs://bb.<domainBase>` | `dashboard.remoteCacheUrl` |
| oauth2-proxy redirect allowlist, `.<domainBase>` | add entries to `dashboard.oauth2Proxy.whitelistDomains` |

## PostgreSQL and schema management

**Values:** `bootstrap`, `postgres`, `partitionMaintenance`,
`progressesPartitionMaintenance`, `targetTrendsRefresh`. The starter sets the
connection, the retention, and the partition interval.

[PostgreSQL](#postgresql) under the prerequisites covers what the database
server must provide. This section covers what the chart does with it.

### Connection

```yaml
postgres:
  host: <db-host>
  database: hermetiq_helm
  user: hermetiq_helm
  password:
    existingSecret: postgres-db
    existingSecretKey: password
```

| Value | Default | Purpose |
|---|---|---|
| `postgres.port` | `5432` | Port of the primary |
| `postgres.sslMode` | `require` | TLS mode for connections |
| `postgres.password.existingSecret` | `postgres-db` | Secret that holds the password, under `existingSecretKey` |
| `postgres.readReplica.host`, `postgres.readReplica.port` | empty | Optional read replica. Dashboard Trends and MCP analytics queries go to it, so they do not compete with subscriber inserts on the primary. |

### Bootstrap job

The schema bootstrap Job is a Helm `pre-install` and `pre-upgrade` hook by
default, so schema migrations are applied before the workloads roll forward.
That has three consequences:

- Keep `postgres.password.existingSecret` set. Hooks run before Helm creates
  chart-managed Secrets, so the Secret must already exist.
- A successful hook Job stays in the namespace for log inspection. Helm
  deletes it just before the next install or upgrade creates a new one.
- On the first install the hook also runs before the chart's ServiceAccount
  exists, so that one run uses the namespace's `default` ServiceAccount, with
  no token mounted. Set `serviceAccount.create: false` with a pre-created
  ServiceAccount to bind it on the first install as well.

Helm waits for the hook for at most `--timeout`, five minutes by default; the
Job itself stops after `bootstrap.activeDeadlineSeconds` (two hours by
default). An upgrade with long migrations, such as 1.0.x to 1.1.0, needs a
longer `--timeout`; see the [PostgreSQL upgrade guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/database-upgrade-from-1.0.4.md).

Setting `bootstrap.hook.enabled: false` turns the Job into an ordinary release
resource named `database-schema-bootstrap-<revision>`, removed
`bootstrap.ttlSecondsAfterFinished` seconds after it finishes. Helm then no
longer completes the migrations before it rolls the Deployments. In that mode
the chart can create the database Secret for you: set
`postgres.password.existingSecret: ""` and `postgres.password.value`, and it
creates a Secret named `postgres`.


### Background analytics indexes

The schema hook builds and verifies only the indexes the services require before
startup. The ordinary release Job `database-index-provisioning-<revision>` builds
analytics indexes afterwards with `dbadmin provision-indexes`. It waits until the
image's required schema migrations are recorded, including when bootstrap hooks
are disabled. It skips valid indexes on retry and yields to later migrations.
Queries over unfinished partitions can be slower until indexing completes.

Keep `indexProvisioning.enabled: true` (the default) to finish indexes added by a
release. Disabling it leaves analytics index provisioning to the operator. Helm
normally does not wait for this ordinary Job; `helm upgrade --wait-for-jobs`
waits for it when Job waiting is enabled, so omit that flag to keep background
indexing out of upgrade completion.

Each command attempt has a 24-hour budget. The Job allows three retries and has
a **100-hour total deadline**, including all attempts and their backoff. Finished
Jobs expire after 24 hours. A later Helm revision replaces the previous revision's
Job, and the new process resumes from PostgreSQL's valid indexes.

| Value | Default | Purpose |
|---|---|---|
| `indexProvisioning.enabled` | `true` | Create the analytics index Job on install and upgrade |
| `indexProvisioning.backoffLimit` | `3` | Maximum Pod retries after failures |
| `indexProvisioning.activeDeadlineSeconds` | `360000` | Total Job lifetime across retries |
| `indexProvisioning.ttlSecondsAfterFinished` | `86400` | Retention of finished Jobs and their logs |
| `indexProvisioning.env`, `resources`, `nodeSelector`, `tolerations` | see values | Extra environment and workload placement/resource settings |

Inspect progress with `kubectl logs -f job/database-index-provisioning-<revision>`
in the release namespace. The log identifies each partition and summarizes
remaining work, including indexes that need manual repair.

The Job runs `dbadmin provision-indexes`, which needs application images 1.2.0
or later. If you pin `images.bepNats.bootstrapTag` or `bootstrapDigest`, update
it to a 1.2.0 image when you upgrade.

### Default project

With `bootstrap.projectName` set, the bootstrap Job creates the first project
and its managed Buildbarn namespace entry. The chart defaults already do this;
the commented block in the starter only shows where to change them. To skip
project creation, clear both `bootstrap.projectName` and
`bootstrap.projectId`.

| Value | Default | Purpose |
|---|---|---|
| `bootstrap.projectName` | `build-analytics` | Name of the project to create |
| `bootstrap.projectId` | `"0"` | ID of that project. Buildbarn configuration and the RBE access policy refer to it, so change it there too. Leave it empty to have a UUID generated. Rendering fails if it is set without `projectName`. |
| `bootstrap.projectNamespace` | release namespace | Namespace Buildbarn runs in. Set it when Buildbarn is installed elsewhere. The bundled Grafana dashboards use it for their initial Buildbarn metrics filter. |
| `bootstrap.namespaceBrowserUrl`, `bootstrap.namespaceDashboardUrl` | derived from `hosts.domainBase` | Buildbarn Browser and Grafana links stored with the namespace; see [Hosts](#hosts) |
| `bootstrap.namespaceBytestreamHostAliases` | host in `dashboard.remoteCacheUrl`, else `bb.<domainBase>` | Public Buildbarn hosts Bazel uses as `--remote_cache`. Hermetiq reads trace profiles and other outputs only from hosts listed here. Used on first bootstrap, when Buildbarn runs in the `hermetiq` namespace. On an existing install, set **Admin > Managed Namespaces > Bytestream URI Host Aliases** instead. |

These values only create the project. Configure its settings in the UI after
installation. If you prefer to automate that configuration, such as the cache
client and build-log bucket, see the optional
[Declared project settings](#declared-project-settings) feature below.

### Declared project settings

**Optional and disabled by default.** This feature is not required for an
initial install. Most users can leave `bootstrap.projectSettings` at its
defaults and configure Project Settings manually in the UI after installing;
no settings JSON file, ConfigMap or credential Secret is needed for this feature.

Opt in when you want to automate Project Settings instead of entering them by
hand. You keep a JSON file in a ConfigMap, and the bootstrap Job applies it on
every install and upgrade, after the migrations. Projects and managed
namespaces in the file become read-only in Project Settings, and the page
names the file. If the database is rebuilt, the next `helm upgrade` restores
them.

Requirements only when enabling this option:

- The chart's default application images for the bootstrap Job, the API,
  publisher and subscribers, and the dashboard. If you pin images, use the same
  release for all of them.
- `bootstrap.hook.enabled: true`, the default. Only the pre-upgrade hook applies
  the file before the Pods start; rendering fails otherwise.
- The ConfigMap, and the Secret if any, exist before the upgrade starts, like
  `postgres.password.existingSecret`. Under Argo CD, create them in an earlier
  sync wave or a separate application, not in the same sync as this chart.

| Value | Default | Purpose |
|---|---|---|
| `bootstrap.projectSettings.configMap.name` | `""` | ConfigMap holding the file. Empty leaves the feature off. |
| `bootstrap.projectSettings.configMap.key` | `project-settings.json` | Key of the file in the ConfigMap |
| `bootstrap.projectSettings.configMap.sha256` | `""` | Required with `name`: the file's sha256 (`sha256sum project-settings.json`). The Job refuses any other content, so update the ConfigMap and this value together. |
| `bootstrap.projectSettings.existingSecret` | `""` | Secret holding the credentials the file references. Mounted only into the bootstrap Job. |
| `bootstrap.projectSettings.dryRun` | `false` | Log what the file would change and apply nothing: no settings and no locks |

#### The settings file

If you choose to enable this option for a **new install**, copy and customize
[`custom-values/project-settings.json`](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/project-settings.json).
It declares project `0` and the `hermetiq` namespace, matching the installation
guide's namespace and the chart's default project. Replace the `example.com`
URLs and adjust both namespace references if Buildbarn runs elsewhere; also
set `bootstrap.projectNamespace` to that namespace. Its namespace CAS client
uses the Buildbarn chart's default internal frontend Service at
`frontend-internal.hermetiq.svc.cluster.local:8980`, with plaintext in-cluster
gRPC and ByteStream support. Adjust the address if the Service name or
namespace differs. Bazel records trace profiles and other outputs under the
cache host it was given, such as `bytestream://bb.example.com/...`, so the
client lists that host in `bytestreamUriHostAliases`; replace `bb.example.com`
with your `--remote_cache` host. Without it, Hermetiq refuses those URIs and
trace profiles are never parsed. The starter contains no credentials or artifact storage;
add those settings if your installation needs them. Create the ConfigMap
from your customized file and use its sha256
in `bootstrap.projectSettings.configMap.sha256`.

If you choose to enable it for an **existing install**, follow
[Adopting on an existing install](#adopting-on-an-existing-install) to export
the saved settings first. Applying the starter would reset omitted fields.

The following example adds a CAS client with TLS and Secret references, plus
an artifact bucket. It uses a separate `buildbarn` namespace, so it also needs
`bootstrap.projectNamespace: buildbarn`. Replace the example addresses,
certificate, bucket and Secret key with your installation's values:

```json
{
  "managedNamespaces": {
    "buildbarn": {
      "browserUrl": "https://browser.example.com",
      "casClient": {
        "address": "frontend.buildbarn.svc.cluster.local:8980",
        "instanceName": "main",
        "serverCertificateAuthorities": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n",
        "metadata": [{"key": "authorization", "secretKey": "buildbarn-cas-authorization"}],
        "supportsBytestream": true
      }
    }
  },
  "projects": {
    "0": {
      "name": "build-analytics",
      "namespace": "buildbarn",
      "artifactStorage": {"provider": "gcs", "bucket": "acme-build-logs",
                          "traceProfilesEnabled": true, "compressedLogsEnabled": true}
    }
  }
}
```

- **Each entry is complete.** An omitted field gets the value a new project
  gets, not what was set in the UI. Write `""`, `[]` or `{}` to declare a field
  empty. This includes the Browser and Grafana URLs that
  `bootstrap.namespaceBrowserUrl` and `bootstrap.namespaceDashboardUrl` seed:
  a declared namespace that omits `browserUrl` or `dashboardUrl` clears them.
  An export captures them.
- **The file is self-contained.** Every project's `namespace` must also appear
  under `managedNamespaces` (`{}` if it has no settings). If the file declares
  the project from `bootstrap.projectId`, its namespace must be the chart's
  Buildbarn namespace, which the Grafana dashboards use.
- **Values are stored as written, or rejected.** Instance names are kept as
  written. Unknown fields are errors. A value Hermetiq would store differently,
  such as a build ID mode in lower case, is rejected with the expected form.
- **Credentials are never in the file.** A client's `clientKeyPair.privateKey`,
  `oauth2ClientCredentials.clientSecret`, and headers that carry credentials
  take `{"secretKey": "<key>"}`, a key of `bootstrap.projectSettings.existingSecret`.
  Store header values and client secrets without a trailing newline, for
  example with `kubectl create secret --from-literal`.

**Project fields** (`projects.<project-id>`):

| Field | Purpose |
|---|---|
| `name` | Project name |
| `namespace` | Managed Buildbarn namespace, also declared under `managedNamespaces` |
| `description` | Project description |
| `browserUrl` | Buildbarn Browser URL |
| `dashboardUrl` | Grafana dashboard URL |
| `storeSuccessfulActionsFromBepEnabled` | Store every action of a build, from build events and from the trace profile, not only failed ones; default `false`. See [Per-action detail without remote execution](#per-action-detail-without-remote-execution). |
| `completedActionLogEnabled` | Enable completed-action logs; default `true` |
| `cacheEventsEnabled` | Has no effect from Hermetiq 1.3.0. Still accepted, so existing files keep working |
| `outputFilesEnabled` | Enable output files; default `false` |
| `mcpEnabled` | Enable MCP access; default `true` |
| `apiKeysEnabled` | Accept API keys for this project, where `apiKeys.enabled` is on; default `true`. Needs Hermetiq 1.3.0 |
| `artifactStorage` | Artifact storage configuration; see the fields below |
| `casClient` | CAS client configuration; see Client fields below |
| `bytestreamClient` | ByteStream client configuration; see Client fields below |
| `buildIdMode` | Build ID mode |
| `buildUrlBuildIdRegex` | Regular expression for extracting the build ID from a build URL |
| `metadata` | Project metadata key-value pairs |
| `promotedMetadataKeys` | Metadata keys to promote |
| `leaderboardBotExclusions` | Bot identities to exclude from leaderboards |
| `cacheDetailIncludePatterns` | Patterns to include in cache detail |
| `cacheDetailExcludePatterns` | Patterns to exclude from cache detail |
| `forwardBepEndpoints` | BEP forwarding endpoints |

**Artifact storage fields** (`projects.<project-id>.artifactStorage`):

| Field | Purpose |
|---|---|
| `provider` | Object storage provider |
| `bucket` | Storage bucket or Azure container |
| `prefix` | Object key prefix |
| `azureStorageAccount` | Azure storage account |
| `traceProfilesEnabled` | Enable trace profile storage |
| `compressedLogsEnabled` | Enable compressed log storage |
| `targetGraphEnabled` | Enable target graph storage |
| `s3` | S3-specific storage options; see the fields below |

**S3 fields** (`projects.<project-id>.artifactStorage.s3`, for `provider: s3`):

| Field | Purpose |
|---|---|
| `region` | Region that signs requests. Empty uses the Pods' `AWS_REGION`, which EKS Pod Identity doesn't set; see `artifactStorage.s3.region` |
| `endpoint` | Base URL of an S3-compatible store; empty means AWS |
| `forcePathStyle` | Address the bucket as `endpoint/bucket` instead of `bucket.endpoint`, as most S3-compatible stores need |

Credentials never go here; the Pods get them from their identity or from
`artifactStorage.s3`'s access-key Secret.

**Managed namespace fields** (`managedNamespaces.<namespace>`):

| Field | Purpose |
|---|---|
| `description` | Managed namespace description |
| `metadata` | Namespace metadata key-value pairs |
| `browserUrl` | Buildbarn Browser URL |
| `dashboardUrl` | Grafana dashboard URL |
| `casClient` | CAS client configuration; see Client fields below |
| `bytestreamClient` | ByteStream client configuration; see Client fields below |

**Client fields** (within any `casClient` or `bytestreamClient`):

| Field | Purpose |
|---|---|
| `address` | gRPC server address |
| `instanceName` | Buildbarn instance name, stored as written |
| `insecure` | Connect without TLS |
| `serverCertificateAuthorities` | Trusted server CA certificates in PEM format |
| `clientKeyPair` | Client TLS certificate and private key; the private key must reference a Secret key |
| `maxMsgSizeBytes` | Maximum gRPC message size in bytes |
| `metadata` | gRPC metadata headers; credential values must reference Secret keys |
| `supportsBytestream` | Whether the client supports ByteStream |
| `bytestreamUriHostAliases` | Host aliases recognized in ByteStream URIs |
| `oauth2ClientCredentials` | OAuth 2 client-credentials configuration; the client secret must reference a Secret key |
| `googleIdTokenAudience` | Audience for a Google service-account ID token from the GKE metadata server; requires verified TLS and a matching address/audience entry in `app.rpcGoogleIdTokenTargets`. See [Google-authenticated cache reads](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/google-cache-read-authentication.md); requires application 1.1.0 or later. |

The file never changes the default project, the Access tab's group bindings
(use `authorization.groupBindings`; see [Project access policy](#project-access-policy)), dashboard
customizations, the Config Editor link, or the cache full-capture window. The
whole Project Settings page is read-only for a declared project, so the
full-capture window cannot be set there either.

#### Adopting on an existing install

Export the settings you already have, so the first apply changes nothing.
`dbadmin` ships in the API image:

```bash
kubectl -n hermetiq exec deploy/grpc-api -c api -- \
  /app/dbadmin export-project-settings --project 0 > project-settings.json
kubectl -n hermetiq exec deploy/grpc-api -c api -- \
  /app/dbadmin export-project-settings --project 0 \
  --secret-manifest hermetiq-project-settings > project-settings-secret.yaml
kubectl -n hermetiq create configmap hermetiq-project-settings \
  --from-file=project-settings.json=project-settings.json
kubectl -n hermetiq apply -f project-settings-secret.yaml
rm project-settings-secret.yaml
```

`--project` brings the project's managed namespace with it; with no
`--project` or `--namespace`, everything is exported. The first command prints
the file's sha256. The Secret manifest holds live credentials, so delete it once
applied.

Then set `bootstrap.projectSettings.configMap.name`,
`bootstrap.projectSettings.configMap.sha256`,
`bootstrap.projectSettings.existingSecret` and
`bootstrap.projectSettings.dryRun: true`, and run `helm upgrade`. The bootstrap
Job's log must report `0 change(s)`. Set
`bootstrap.projectSettings.dryRun: false` and upgrade again to apply and lock.

To check a file before you commit it, run
`dbadmin apply-project-settings --file project-settings.json --check` (add
`--secrets-dir` to check credentials too). It needs no database.

#### Operating

- **Change a setting:** edit the file, update the ConfigMap and
  `bootstrap.projectSettings.configMap.sha256`, and run `helm upgrade`. Running
  Pods pick up the change within about 15 seconds; nothing restarts.
- **Rotate a credential:** update the Secret and run `helm upgrade`.
- **Roll back:** settings roll forward only. `helm rollback` runs no
  pre-upgrade hook, so the database keeps the last applied file. To revert a
  setting, upgrade with the previous file.
- **Unlock:** remove the project or namespace from the file, or apply `{}`, and
  upgrade. It keeps its last values and becomes editable. Removing
  `bootstrap.projectSettings.configMap.name` alone does not unlock anything.
- **Rebuild:** after the database is recreated, run `helm upgrade`. The Job
  recreates the schema and the bootstrap project, then reapplies the file.
- **Failure:** an invalid file, a sha256 mismatch or a missing Secret key fails
  the Job before anything changes, and Helm stops the upgrade before any Pod
  rolls.

### Partition policy

The first successful bootstrap creates time-based partitions for the analytics
tables from these values:

| Value | Default | Meaning |
|---|---|---|
| `bootstrap.partitionInterval` | `6 hour` | Time covered by each partition. `12 hour` and `1 day` are common with longer retention. |
| `bootstrap.retentionDays` | `30` | Days of analytics data to keep, for every table not in `retentionPerTable` |
| `bootstrap.retentionPerTable` | `{}` | Days to keep single tables, by table name. Also applied on every upgrade. |
| `bootstrap.premake` | `30` | Number of future partitions maintenance keeps created |

`public.progresses`, which holds build log output, has hourly partitions but
the same `bootstrap.retentionDays` as the other analytics tables. Build logs are usually
the largest table by far, so on a busy install store them in object storage
instead. See
[Progress log storage](#progress-log-storage).

Except for `retentionPerTable`, these values only seed `pg_partman`. After the
first bootstrap, `public.part_config` is authoritative: later bootstrap runs do
not overwrite an operator's changes, and the maintenance jobs read retention
from that table, not from `bootstrap.retentionDays`. To change premake later,
update `public.part_config`. Do not change `partition_interval` in place,
because a different interval requires rebuilding the affected partition set.

#### Retention per table

A few tables take most of the disk, so shortening those frees far more space
than a shorter `retentionDays` for everything. List them under
`retentionPerTable` and run `helm upgrade`:

```yaml
bootstrap:
  retentionDays: 30
  retentionPerTable:
    targets: 7
    target_ledger: 7
    remote_actions: 15
    cache_events: 15
```

The bootstrap Job writes the listed tables' retention to
`public.part_config`, replacing any earlier value, and leaves every other table
alone. The next `partition-maintenance` run (`progresses-partition-maintenance`
for `progresses`) then permanently drops partitions older than the new
retention. [Inspect database partitions](#inspect-database-partitions) has the
queries for table names, sizes and current retention.

Hermetiq reads some tables as one. If you list a table from this list, list the
others beside it with the same number of days, or the chart refuses the upgrade:

- `targets`, `target_ledger`
- `tests`, `test_summaries`, `test_ledger`, `test_tags`
- `cache_event_rollups`, `cache_invocation_rollups`, `cache_mnemonic_rollups`
- `invocations`, `target_graph_impacts`, `target_graph_test_findings`,
  `olap_shipped`

For example, failed tests are stored in `tests` and cached passes in
`test_ledger`. If only `tests` were shortened, an older failed build would show
its passing tests and no failures.

- **What you lose:** a build stays listed for as long as `invocations` keeps
  it. Past a shorter table's retention, that build's page and the charts that
  read the table have no data from it. Keeping a table longer than
  `invocations` only stores rows whose build is gone.
- **First cleanup:** it drops everything past the new limit in one transaction,
  and writes to that table wait until it finishes. Builds keep running and their
  events wait in NATS. Going from 30 to 7 days on `progresses`, which has hourly
  partitions, paused live build logs for about 30 seconds in our test. On a busy
  install, shorten it in steps, such as 21, 14, then 7, one maintenance run
  apart.
- **Undo:** removing a table from the list does not change its retention. Set
  it to the number of days you want instead. `helm rollback` runs no
  pre-upgrade hook, so it does not restore the old retention either.
- **Errors:** a name that is not a partitioned table fails the Job before it
  changes the database, and Helm stops the upgrade. The chart also refuses the
  tables Hermetiq tracks its own work in: `action_processed_messages`,
  `cache_processed_batches`, `invocation_liveness`, `target_trend_folded`,
  `test_tags_resolved` and `test_trend_folded`.
- **BigQuery or ClickHouse:** the API still reads the newest six days from
  PostgreSQL, so the chart refuses less than 7 days for the tables it reads
  there. The chart sees only the tables you list. If you shortened a table
  below 7 days and then removed it from the list, list it again with at least
  7 days, and wait until PostgreSQL holds that many, before you turn on
  BigQuery or ClickHouse reads.
- **Images:** needs `images.bepNats.bootstrapTag` 1.3.0 or later.

`bootstrap.retentionDays` is what sets the database's disk: see Database
disk in the
[sizing guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/sizing-guide.md#hermetiq-ingest-and-database).
Size these for your expected ingest before the first install.
[Large-scale deployments](#large-scale-deployments-and-high-throughput-ingest)
has the partition arithmetic for long retention windows.

### Maintenance CronJobs

| CronJob | Values block | Default schedule | Does |
|---|---|---|---|
| `partition-maintenance` | `partitionMaintenance` | `0 1 * * *` | `pg_partman` maintenance for the analytics tables |
| `progresses-partition-maintenance` | `progressesPartitionMaintenance` | `15 * * * *` | The same for `public.progresses` |
| `target-trends-refresh-short` | `targetTrendsRefresh` (`shortSchedule`) | `5 * * * *` | Folds finished builds into the hourly target, critical-path and test trend rollups, and fills retained history newest first. By default a build is counted two hours after it finishes. |
| `target-trends-refresh-long` | `targetTrendsRefresh` (`longSchedule`) | Disabled (`""`) | Optional second schedule for the same refresh; usually leave it disabled |
| `olap-ship` | `olap.clickhouse.ship` | `15 * * * *`, only with `olap.clickhouse.enabled` | Loads finished builds into ClickHouse; see [Loading finished builds](#loading-finished-builds) |

Target refresh uses a five-minute per-statement limit, a 45-minute Kubernetes
active deadline, and no immediate failed-Job retries. The hourly schedule tries
again on its next tick. `statementTimeout`, `activeDeadlineSeconds` and
`backoffLimit` can be overridden under `targetTrendsRefresh`.

Each refresh pass stops after 40 minutes and commits as it goes, so the next
run continues where it left off. Turning `targetTrendsRefresh` off stops
target, critical-path and test trends from updating. The CronJobs run the
schema bootstrap image (`images.bepNats.bootstrapTag`).

`targetTrendsRefresh.closedDuration` optionally passes `--closed-duration` to
both refresh schedules. Leave it empty for older images; images supporting
per-build folding default to `2h`. This is the delay after a build finishes
before its targets and, where supported, critical path are counted, not the
chart's query range. A nonempty value requires an image that supports the flag.

For normal workloads, keep the delay above the abandoned-build detection
worst case: 30 minutes of inactivity, up to 30 minutes until the next scan,
and 30 minutes of grace without liveness data, or 90 minutes with default
settings. Shorter delays can let abandoned builds change already published
hours. A build is counted once; target, test or profile data arriving after
that claim is not added later. A short delay for synthetic load tests therefore
requires the subscribers and profile processing to drain within that delay.

The totals and effective query window use whole hours. Running the refresh
more often or shortening the delay does not make the current partial hour
queryable. Keep the delay aligned with `olap.clickhouse.ship.closedDuration`
when comparing the two stores.

Watch their most recent Jobs. The partitioned tables have no default
partition: the schema bootstrap Job (`dbadmin migrate`) and the maintenance
Jobs drop every `*_default` table, rows included, and a row whose time falls
outside every partition fails its own insert. Each table's partitions reach
about `premake` intervals ahead of now, and that reach shrinks for as long as
maintenance keeps failing.
[Inspect database partitions](#inspect-database-partitions) has the queries
and the commands to run maintenance by hand.

## BigQuery analytics (optional)

**Values:** `olap.bigquery`, `olap.cdc`, `gcpWorkloadIdentity`. Off by
default.

BigQuery analytics moves the dashboard's trend and analytics queries, and the
matching MCP tools, from PostgreSQL to a BigQuery store in your own Google
Cloud project. Datastream replicates a fixed list of PostgreSQL tables into
BigQuery, and the API queries views and prepared tables there. BigQuery keeps
rows after PostgreSQL's partition retention drops them, so analytics history
can reach back further than `bootstrap.retentionDays`.

| Reads BigQuery when enabled | Stays on PostgreSQL |
|---|---|
| Build and project trends | Ingestion and application state |
| Cache and remote execution analytics | Build lists and individual build details |
| Target and test analytics | Profile and change-impact trends |
| Critical paths and build metrics | |
| Failed and flaky action trends | |

Build History charts combine BigQuery history with the most recent data from
PostgreSQL.

The store is provisioned outside the chart, by the OpenTofu module in
`iac/gcp-analytics`. Follow its
[setup guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md): it has the prerequisites,
the order of the applies and a check for each one. The module builds the same
tables and views as Hermetiq Cloud's store. It needs a GKE cluster with
Workload Identity and application images 1.1.0 or later.

A store set up with Hermetiq 1.0.4 (contract 1.1.0) upgrades in order: upgrade
this chart to 1.1.0 first, then apply the module from `hermetiq-v1.1.0`.
Targets reports BigQuery analytics as unavailable until the new refresh
publishes. See
[Upgrading from contract 1.1.0 (Hermetiq 1.0.4) to 2.1.0](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#operations).

### Chart steps

Two steps of the guide's
[apply order](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#apply-order) are chart
upgrades.

1. **Publications and replication slots** (guide step 3), after the module's
   first apply. Your DBA creates the PostgreSQL role Datastream connects as
   before this upgrade; the guide has the SQL. Create a Secret with that
   role's password, then set `olap.cdc` and upgrade:

   ```bash
   kubectl -n hermetiq create secret generic postgres-datastream \
     --from-literal=password='<password>'
   ```

   ```yaml
   olap:
     cdc:
       publicationPrefix: hermetiq_analytics   # the module's publication_prefix
       role: datastream_user                    # the module's source_user
       replicationSlots:
         enabled: true
         password:
           existingSecret: postgres-datastream
   ```

   The schema Job's `dbadmin migrate` creates the `<prefix>_core` and
   `<prefix>_cache` publications and grants the role `SELECT` on the
   replicated tables. With `replicationSlots.enabled`, the same Job then
   creates the two replication slots, connecting as the role. If the role
   doesn't exist, or can read tables that aren't replicated, the Job fails
   and Helm stops the upgrade.

   Do this upgrade just before the module's `streams_enabled` apply. A slot
   holds WAL from the moment it exists until its stream reads it.
2. **Turning it on** (guide step 7), after the module's views and refresh
   jobs exist. Copy the module's `bep_nats_env` output into `olap.bigquery`,
   keep `olap.cdc` as it is, and upgrade:

   ```yaml
   olap:
     bigquery:
       enabled: true
       project: acme-analytics       # QUERY_OLAP_BQ_PROJECT
       dataset: hermetiq_analytics   # QUERY_OLAP_BQ_DATASET
       location: europe-west1        # QUERY_OLAP_BQ_LOCATION
       # Only if the output has them:
       # landingDataset: ...         # QUERY_OLAP_BQ_LANDING_DATASET
       # landingTablePrefix: ...     # QUERY_OLAP_BQ_LANDING_TABLE_PREFIX
     cdc:
       publicationPrefix: hermetiq_analytics
       replicationSlots:
         enabled: true
         password:
           existingSecret: postgres-datastream
   # Only on an install that doesn't set gcpWorkloadIdentity yet:
   gcpWorkloadIdentity:
     enabled: true
     serviceAccount: hermetiq-olap-reader@acme-analytics.iam.gserviceaccount.com   # reader_service_account
   ```

   Targets and Test Analytics report analytics as unavailable until their
   first refresh publishes, about 15 minutes after the module's views apply.
   That is expected; the guide's
   [What to expect after turning it on](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#what-to-expect-after-turning-it-on)
   explains it.

| Value | Default | Meaning |
|---|---|---|
| `olap.cdc.publicationPrefix` | empty | The module's `publication_prefix`. When set, the schema Job creates and checks the publications and grants, and partition maintenance waits for the streams |
| `olap.cdc.role` | `datastream_user` | PostgreSQL role Datastream connects as, the module's `source_user`. You create it, with `REPLICATION` |
| `olap.cdc.replicationSlots.enabled` | `false` | Create the two replication slots in the schema Job. A missing slot is created on every upgrade; existing slots are checked and never dropped |
| `olap.cdc.replicationSlots.password.existingSecret`, `.existingSecretKey` | empty, `password` | Secret holding the role's password |
| `olap.cdc.cacheStream` | `true` | The module's `cache_stream_enabled`. Keep it `true` |
| `olap.bigquery.enabled` | `false` | Serve the analytics in the table above from BigQuery |
| `olap.bigquery.project`, `.dataset`, `.location` | empty | From the module's `bep_nats_env` output |
| `olap.bigquery.landingDataset`, `.landingTablePrefix` | empty | Set only when `bep_nats_env` has them |
| `olap.bigquery.alerts` | off | [Freshness alerts](#freshness-alerts) |

A `QUERY_OLAP_*` variable set in `api.env` overrides the value the chart
derives from `olap.bigquery`.

### Partition retention with replication

Setting `olap.cdc.publicationPrefix` changes how the `partition-maintenance`
CronJob expires data. Before it drops a replicated table's expired
partitions, it requires both replication slots to be active and within 4 GiB
of the current WAL position (`run-maintenance --require-cdc-caught-up`). That
way PostgreSQL never drops rows BigQuery hasn't copied yet.

- **Future partitions are not affected.** Every run creates them first,
  whatever the slots say, so ingestion continues.
- **A paused, stalled or not yet started stream stops the drops.** The
  CronJob fails and the replicated tables keep growing until the stream
  catches up. Watch the CronJob's Jobs and PostgreSQL's disk while a stream
  is down. This includes the time between chart step 1 and the module's
  streams apply.
- **The guard follows `olap.cdc.publicationPrefix`, not
  `olap.bigquery.enabled`.** It stays on while the API reads PostgreSQL, for
  as long as the streams exist.
- **`progresses-partition-maintenance` is unchanged,** because
  `public.progresses` isn't replicated.

Whenever you drop a replication slot, turn `olap.cdc.replicationSlots` off in
the same change. Otherwise the next upgrade creates the slot again, nothing
reads it, and PostgreSQL keeps WAL for it until the disk fills. If the stream
is gone for good, remove `olap.cdc.publicationPrefix` too, or partition
maintenance waits for a slot that will never catch up.

### API identity

The API reads BigQuery as the Google account in
`gcpWorkloadIdentity.serviceAccount`, which the chart puts on its Kubernetes
service account as the `iam.gke.io/gcp-service-account` annotation. Every
Hermetiq Pod runs as that Kubernetes service account, and it maps to one
Google account. That account needs READER on the analytics dataset and
`roles/bigquery.jobUser` on the analytics project.

- **If `gcpWorkloadIdentity` is already set**, for example for
  [progress log storage](#progress-log-storage), trace profiles or output
  files in Cloud Storage, keep it. Replacing it with the module's new reader
  takes that storage access away from every Hermetiq Pod. Pass the account to
  the module as `existing_service_accounts.reader`: the module grants it
  READER, and you grant it `roles/bigquery.jobUser` on the analytics project.
- **Otherwise**, let the module create the reader, with `reader_ksa` set to
  this chart's service account (`bep-nats` in the release namespace by
  default). The module grants both roles and the Workload Identity binding.
  Then set `gcpWorkloadIdentity.enabled: true` and
  `gcpWorkloadIdentity.serviceAccount` to the module's
  `reader_service_account` output.

### Rendering checks

The chart refuses these combinations at `helm template` and `helm upgrade`,
and the message names the value:

- `olap.bigquery.enabled` without `project`, `dataset` and `location`.
- `olap.bigquery.enabled` without `olap.cdc.publicationPrefix` while
  `partitionMaintenance` is enabled. Retention would not wait for the
  streams.
- `olap.bigquery.enabled` with `images.bepNats.apiTag` older than 1.1.0. The
  module's contract 2.1.0 replaces the target trend tables and adds test
  tags, and an older API would read tables that no longer refresh.
- `olap.cdc.replicationSlots.enabled` without the prefix or the password
  Secret, or with `images.bepNats.bootstrapTag` older than 1.0.4.
- `olap.cdc.cacheStream: false` while `partitionMaintenance` is enabled. The
  guard waits on both slots, so keep the module's cache stream on
  (`cache_stream_enabled = true`).
- `QUERY_OLAP_MODE` in `partitionMaintenance.env` or
  `progressesPartitionMaintenance.env`. It changes how `run-maintenance`
  treats the guard.

The image checks read release-version tags only. With a custom tag, confirm
yourself that the image is 1.1.0 or later.

### Turning it off

Set `olap.bigquery.enabled: false` and upgrade. The API reads PostgreSQL
again, with PostgreSQL's retention as the limit on history, and the store is
untouched. Leave `olap.cdc` as it is while the streams exist. To remove the
store, follow
[Removing the store](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#operations) in the
guide: the slots, `olap.cdc` and the streams have to go in the right order.

### Freshness alerts

With `olap.bigquery.enabled`, `olap.bigquery.alerts.enabled` renders a
VictoriaMetrics VMRule, `hermetiq-olap-publication`, from the API's
`hermetiq_olap_publication_status` metric. The metric reports the marker each
refresh publishes, for the `target_trends` and `test_facts` families:

| Alert | Fires when | Severity |
|---|---|---|
| `OLAPPublicationNotFresh` | A family's marker has been stale, invalid or unreadable for 15m, or missing after having been stale, so the API refuses its reads | critical |
| `OLAPPublicationMissing` | No marker for 1h and none stale in 7d, as before a new install's first refresh | warning |
| `OLAPPublicationStatusAbsent` | No API pod has reported the metric for 30m, so the other two can't fire. | warning |

It needs the VictoriaMetrics operator CRDs and the API's OTLP metrics
(`otel.endpoint`) reaching that VictoriaMetrics.

The rules group `by (family)`. When several installs share one metrics store,
add the labels that tell them apart with `olap.bigquery.alerts.groupBy`, or
one install's fresh marker hides another's stale one. Use labels that are on
the exported series, such as the OTLP resource attributes
`[k8s.cluster.uid, k8s.namespace.name]` when your collector sets them; labels
with dots are quoted in the rules. `family` and `status` can't be used.

`olap.bigquery.alerts.namespaceOverride` and `.labels` place the VMRule where
your operator picks it up.

These alerts cover a refresh that stops publishing. The module's own Cloud
Monitoring alert covers a refresh that fails; see
[Alerting](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#alerting) in the guide.

## ClickHouse analytics (preview)

**Values:** `olap.clickhouse`. Off by default.

ClickHouse is the long-term store for finished builds: trends, cache and remote
execution analytics, target and test analytics, critical path, build metrics,
failed actions, and Build History charts beyond PostgreSQL's retention. When
enabled, the chart applies the ClickHouse schema on upgrade, runs the hourly
`olap-ship` mover CronJob, and configures the API to probe ClickHouse
publication freshness. Setting `olap.clickhouse.serveReads: true` routes
supported analytics queries to ClickHouse once the mover has caught up.

Run the server yourself, or let the chart deploy one through the ClickHouse
Operator ([Deploy ClickHouse with the operator](#deploy-clickhouse-with-the-operator)).
A server of your own needs:

- ClickHouse 26.6 or later, reachable from the chart's namespace over HTTP or
  HTTPS (port 8123 or 8443 by default).
- A writer user (for `ensure-schema` and `olap-ship`) whose password is in a
  Kubernetes Secret, and optionally a separate read-only user
  (`olap.clickhouse.reader`, with `GRANT SELECT ON <database>.*`) for the API
  Deployment and `olap-parity` Job.
- These grants for the writer user on `<database>.*` (`hermetiq` by default),
  plus `CREATE DATABASE` if you don't create the database yourself:

  ```sql
  GRANT CREATE TABLE, ALTER ADD COLUMN, SELECT, INSERT, ALTER DELETE, TRUNCATE
    ON hermetiq.* TO hermetiq;
  GRANT SELECT ON system.processes TO hermetiq;
  CREATE ROW POLICY hermetiq_own_statements ON system.processes
    FOR SELECT USING user = currentUser() TO hermetiq;
  -- Optional read-only user for the API and olap-parity:
  GRANT SELECT ON hermetiq.* TO hermetiq_reader;
  ```

  The schema Job needs `CREATE TABLE`, `ALTER ADD COLUMN` and `SELECT`. The
  mover needs the rest, and the API / parity reader needs `SELECT` only:

  | Statement | Grants it checks |
  |---|---|
  | `INSERT INTO` a staging table, `INSERT ... SELECT` | `INSERT`, `SELECT` |
  | `ALTER TABLE ... ATTACH PARTITION ... FROM` and `REPLACE PARTITION ... FROM` | `INSERT` and `ALTER DELETE` on the target, `SELECT` on the staging table |
  | `ALTER TABLE ... DELETE`, which removes a batch that failed its check | `ALTER DELETE` |
  | `TRUNCATE TABLE` on a staging table | `TRUNCATE` |
  | Before it attaches a partition again, whether its earlier attach is still running | `SELECT ON system.processes`; the row policy limits it to the user's own statements |
- Application images 1.2.0 or later.

```yaml
olap:
  clickhouse:
    enabled: true
    url: https://clickhouse.example.com:8443
    database: hermetiq
    user: hermetiq
    password:
      existingSecret: clickhouse-auth
      existingSecretKey: password
    # Recommended: separate SELECT-only user for the API and olap-parity:
    reader:
      user: hermetiq_reader
      password:
        existingSecret: clickhouse-reader-auth
        existingSecretKey: password
    # Only for a certificate signed by a private CA:
    caCertificate:
      existingSecret: clickhouse-ca
      existingSecretKey: ca.crt
    # Turn on after the first olap-ship pass catches up and olap-parity passes:
    serveReads: false
    # Optional project allowlist (empty serves all projects when BigQuery is off):
    projects: []
```

The schema Job runs `dbadmin clickhouse ensure-schema` after the PostgreSQL
migrations. It creates the database if it is missing, creates missing tables,
and adds missing columns. It never drops or rewrites a table. If an existing
table differs in a way it can't fix by adding columns, such as a column's type
or a table's sort key, it changes nothing, names each difference and fails the
Job, which fails the install or upgrade. Running it again with nothing to
change is safe.

`topology` accepts `single` (one self-hosted server, the default) or `cloud`
(ClickHouse Cloud, where `MergeTree` tables are stored as `SharedMergeTree`).

### Deploy ClickHouse with the operator

**Values:** `clickhouseCluster`. Off by default. Preview.

The chart can deploy the ClickHouse server too. It depends on ClickHouse's
[`clickhouse-cluster-helm`](https://github.com/ClickHouse/clickhouse-operator)
chart (version 0.0.9), which renders a `ClickHouseCluster` and a
`KeeperCluster`. The [ClickHouse Operator](https://clickhouse.com/docs/products/kubernetes-operator/overview)
then creates the server's pods, Services and disks. The operator's API is
`clickhouse.com/v1alpha1`, so expect changes between its releases.

The defaults deploy one ClickHouse 26.8 server (one shard, one replica, 2 CPU
and 8Gi, a 100Gi disk) and one Keeper replica with a 5Gi disk, both pinned by
digest. `olap-ship` supports one server only, so the chart refuses more shards
or replicas.

Install these once per Kubernetes cluster, before the chart:

1. cert-manager, for the operator's webhooks. Skip it if the cluster has it.

   ```bash
   helm install cert-manager oci://quay.io/jetstack/charts/cert-manager \
     -n cert-manager --create-namespace --set crds.enabled=true
   ```

2. The ClickHouse Operator, at the same version as the cluster chart. It
   watches every namespace by default.

   ```bash
   helm install clickhouse-operator oci://ghcr.io/clickhouse/clickhouse-operator-helm \
     --version 0.0.9 -n clickhouse-operator-system --create-namespace
   kubectl get crd clickhouseclusters.clickhouse.com keeperclusters.clickhouse.com
   ```

   The operator can't be a dependency of this chart: its chart installs the
   CRDs as ordinary templates, so a single release couldn't create a
   `ClickHouseCluster` on its first install.

Then create the users' passwords in the release namespace. The server reads
them from these Secrets, and the Hermetiq workloads from the same ones. The
cluster chart always deploys into the release namespace, so the install fails
if `namespaceOverride` names a different one:

```bash
kubectl -n hermetiq create secret generic clickhouse-writer \
  --from-literal=password="$(openssl rand -hex 32)"
kubectl -n hermetiq create secret generic clickhouse-reader \
  --from-literal=password="$(openssl rand -hex 32)"
```

Create one more, empty, for the keys the operator generates (`clickhouse.spec.externalSecret`).
The operator fills it in and never deletes it, so the server can rejoin its
Keeper after an uninstall and reinstall on the same disks:

```bash
kubectl -n hermetiq create secret generic clickhouse-cluster-secrets
```

And turn both on, leaving `olap.clickhouse.url` empty:

```yaml
olap:
  clickhouse:
    enabled: true
    password:
      existingSecret: clickhouse-writer
    reader:
      user: hermetiq_reader
      password:
        existingSecret: clickhouse-reader
clickhouseCluster:
  enabled: true
  # Optional: the disk's storage class and size, and the server's resources.
  # clickhouse:
  #   spec:
  #     dataVolumeClaimSpec:
  #       storageClassName: premium-rwo
  #       resources:
  #         requests:
  #           storage: 500Gi
```

What the chart sets up:

- **Address.** `olap.clickhouse.url` becomes
  `http://<clickhouse.meta.name>-clickhouse-headless.<namespace>.svc:8123`
  (`hermetiq` by default), the Service the operator creates.
- **Users** (`clickhouse.spec.settings.extraUsersConfig`). The writer
  `hermetiq` has every privilege on the `hermetiq` database and sees only its
  own rows in `system.processes`. The reader `hermetiq_reader` has `SELECT` on
  it. The `default` user accepts connections only from inside the pod, for
  `kubectl exec`. The passwords come from the Secrets above through the
  container's environment. If you rename a user, the database or a Secret,
  change both `olap.clickhouse` and `clickhouseCluster`; the chart fails the
  install when they disagree.
- **Network.** The operator's NetworkPolicy admits its own traffic, and the
  chart's `<clickhouse.meta.name>-clickhouse-clients` policy admits this
  release's pods to port 8123. Anything else, such as metrics scraping on
  port 9363, needs a NetworkPolicy of your own.
- **Schema.** On the first install the server doesn't exist yet when the
  schema Job runs, so the post-install `clickhouse-schema` Job applies the
  schema. It retries for up to 20 minutes while the operator starts the
  server, so pass Helm a longer timeout: `--timeout 25m`. On later upgrades,
  if the operator reports the server `Ready`, the schema Job applies the
  schema before the API is upgraded, as it does for a server of your own.
- **Repairing the server.** If the server isn't `Ready`, for example because
  of a wrong storage class or too little memory, correct the values and
  upgrade again with `--timeout 25m`. Helm applies the new values first, then
  the `clickhouse-schema` Job waits for the server. If the server stays down,
  the upgrade is reported as failed, but the new values have been applied.

Everything under `clickhouseCluster.clickhouse` and `clickhouseCluster.keeper`
passes through to the cluster chart; its `values.yaml` lists every field of
both resources.

Growing the disk: raise `clickhouse.spec.dataVolumeClaimSpec.resources.requests.storage`
and upgrade. The storage class must allow volume expansion.

Turning it off, or uninstalling the release, deletes the `ClickHouseCluster`
and `KeeperCluster` but not their disks: the operator leaves the
PersistentVolumeClaims in place, and a later install picks up the same data.
That needs the `clickhouse-cluster-secrets` Secret from the first install:
without it, the server can't authenticate to the Keeper on the old disk and
restarts with `Not authenticated`.

Once `olap-ship` has loaded a batch, keep the claims and that Secret.
PostgreSQL records what has been loaded, so `olap-ship` refuses to run against
an empty server, and [partition retention](#partition-retention-with-clickhouse)
then stops too. Starting again from empty isn't supported yet.

### Loading finished builds

The `olap-ship` CronJob runs `dbadmin olap-ship` at 15 minutes past each hour
(`olap.clickhouse.ship.schedule`). It copies each build that finished at least
two hours earlier from PostgreSQL into ClickHouse, once.
`olap.clickhouse.ship.closedDuration` changes that delay. A run works in
capped batches until it has caught up or its time budget is spent, so after you
enable ClickHouse it can take several hourly runs to load the history
PostgreSQL retains. A run that starts while another still holds the lock logs
that and exits, and Kubernetes never starts two at once
(`concurrencyPolicy: Forbid`).

A batch is counted in PostgreSQL and checked in ClickHouse before it counts
as loaded. A batch whose counts disagree is removed from ClickHouse and its
builds load again in a later batch. A failed run fails its Job
(`backoffLimit: 0`) and the next hourly run carries on from there.

Batch size adjusts itself to how many targets and tests your builds have. A
batch whose PostgreSQL read runs past the mover's 10-minute statement timeout
is dropped and its builds load again in batches half its size. After that,
each batch grows or shrinks according to how long its reads took, and the
next run starts at the last size that worked, also when an earlier run ended
before a smaller batch loaded.

The mover's own PostgreSQL session uses `work_mem = 1GB` and up to 4 parallel
workers per query. `olap.clickhouse.ship.workMem` and
`olap.clickhouse.ship.parallelWorkers` change them; `parallelWorkers: 0` keeps
the server's setting. No other connection's settings change. Each parallel
worker can use `work_mem` for every sort and up to `hash_mem_multiplier` times
it for every hash, so one dense batch can briefly take several gigabytes of
database memory: size the database for that alongside the API, or lower these
values on a small one. Lower values make batches of builds with many targets
or tests smaller and slower, but never stop loading.

### Partition retention with ClickHouse

Once `olap-ship` has started loading builds, the `partition-maintenance`
CronJob drops an expired partition only when every build in it has been
loaded. Otherwise the CronJob fails with `partition prune interlock blocked`
and PostgreSQL keeps growing. It still creates future partitions, so ingestion
continues until the disk fills.

This also applies after you turn `olap.clickhouse` off: nothing loads new
builds any more, so their partitions are never dropped. Turning it on again
with the same ClickHouse data lets `olap-ship` catch up and retention resume.
To leave it off, there is no chart setting yet; each time partitions expire,
run the maintenance Job by hand without the check:

```bash
kubectl -n hermetiq create job --from=cronjob/partition-maintenance \
  partition-maintenance-manual-1 --dry-run=client -o json \
  | jq '.spec.template.spec.containers[0].args += ["--require-olap-shipped=false"]' \
  | kubectl apply -f -
```

This permanently deletes expired builds from PostgreSQL, including those
ClickHouse never received.

### Parity, shadow reads, and serving queries

Before turning on `olap.clickhouse.serveReads`, you can verify the loaded data:

- **Parity (`olap.clickhouse.parity.enabled: true`):** Renders a suspended
  `olap-parity` CronJob (`dbadmin olap-parity --family all`). Trigger a run by
  hand once `olap-ship` has caught up:
  ```bash
  kubectl -n hermetiq create job --from=cronjob/olap-parity olap-parity-manual-1
  kubectl -n hermetiq logs -f job/olap-parity-manual-1
  ```
- **Shadow comparisons (`olap.clickhouse.shadow`):** Setting `sampleRate` (between
  `0` and `1`) and `projects` samples settled family-1 reads on the API and
  compares ClickHouse against PostgreSQL in the background, reporting outcomes
  on `hermetiq_olap_shadow_comparisons_total`.
- **Serving reads (`olap.clickhouse.serveReads: true`):** When `olap.bigquery.enabled`
  is `false`, sets `QUERY_OLAP_PROVIDER=clickhouse` and `QUERY_OLAP_MODE=on` on
  `grpc-api` (restricted to `olap.clickhouse.projects` if non-empty). When
  BigQuery is also enabled, sets `QUERY_OLAP_CH_PROJECTS` so listed projects
  route to ClickHouse while others stay on BigQuery.
- **Freshness alerts (`olap.clickhouse.alerts.enabled: true`):** Renders the
  `hermetiq-olap-publication` `VMRule` grouped by `(backend, family)`. While
  `serveReads` is `false`, `OLAPPublicationNotFresh` fires at `warning` severity;
  when `serveReads` is `true`, it fires at `critical` severity.

## Routing

**Values:** `routing`, `gateway`, `tls`, `contour`, `ingress`. The starter
selects `routing.provider: gateway` and names the Gateway.

### Providers

`routing.provider` chooses the resources that expose the chart's hosts:

| `routing.provider` | Use with | Renders |
|---|---|---|
| `gateway` | Envoy Gateway, [kgateway](#kgateway), or another Gateway API controller that supports `GRPCRoute` | `GRPCRoute` for BEP and the gRPC API; `HTTPRoute` for the web API, dashboard, MCP, and Grafana; the policies that [`gateway.policies`](#gateway-policies) selects |
| `gateway-httproute-only` | GKE Gateway, which supports `HTTPRoute` but not `GRPCRoute` | `HTTPRoute` for every host; a GKE `HealthCheckPolicy` and `GCPBackendPolicy` |
| `contour` | Contour | `HTTPProxy` for every host |
| `ingress` | ingress-nginx | `Ingress` for every host, with the class from `ingress.className` (default `nginx`) |
| `none` | Your own Gateway, Ingress, HTTPProxy, or service-mesh routes | Internal Services only |

Set the provider explicitly. Left empty, the chart falls back to the older
`gateway.enabled` and `contour.enabled` flags, which select `gateway` by
default. `routing.enabled: false` is equivalent to `none`; both also skip the
route TLS Certificates and the Envoy Gateway and GKE policies.

For the Gateway providers, the chart attaches its routes to a Gateway that you
create. It never creates one. Create the Gateway, its listeners, DNS, and TLS
first, then name it:

```yaml
routing:
  provider: gateway
gateway:
  name: hermetiq-gateway
  # namespace: <gateway-namespace>   # when it differs from the release namespace
```

Routes attach by Gateway name and namespace only; there is no per-route
listener (`sectionName`) setting. Gateway providers expect TLS to be
terminated on the Gateway's listeners, with a certificate that covers the
chart's [hosts](#hosts). When the Gateway is in another namespace, its
listeners must allow routes from the release namespace (`allowedRoutes`), and
whoever runs Helm needs permission to create the CORS and client traffic
policies in the Gateway's namespace; see
[Envoy Gateway policies](#envoy-gateway-policies).

With `gateway-httproute-only`, the GKE `HealthCheckPolicy` for the API Service,
which mixes gRPC and HTTP ports, checks `GET /ready` on container port `8008`.

### TLS certificates

Gateway providers use the certificate on the Gateway. For Contour and Ingress,
choose one of three approaches:

1. An existing wildcard Secret. Set `tls.secretName`; every route uses it and
   no Certificate is rendered.
2. One shared cert-manager Certificate. Set `tls.certificate.enabled: true`
   and `tls.certificate.issuerRef.name` to an existing issuer, a
   `ClusterIssuer` unless you change `issuerRef.kind`. The chart refuses to
   render without the issuer name. The Certificate and its Secret are named
   `hermetiq-wildcard-tls` and cover `*.<domainBase>` unless you set
   `tls.certificate.dnsNames`.
3. Per-route certificates. For Contour, `contour.certManager.enabled: true`
   (the default) renders a `Certificate` for each route; set
   `contour.certManager.clusterIssuer` to an existing `ClusterIssuer`. For
   Ingress, `ingress.certManager.enabled: true` (off by default) adds
   cert-manager issuer annotations so that its ingress-shim creates them; set
   `ingress.certManager.clusterIssuer`.

Options 2 and 3 need cert-manager in the cluster, and `tls.secretName` cannot
be combined with `tls.certificate.enabled`. Without cert-manager, provide the
TLS Secrets that the routes reference yourself.

### Gateway policies

**Values:** `gateway.policies`.

With `routing.provider: gateway`, the chart renders policies next to the
standard routes for the Gateway API implementation that `gateway.policies`
names:

| `gateway.policies` | Use with | Renders |
|---|---|---|
| `envoyGateway` (default) | Envoy Gateway | The [Envoy Gateway policies](#envoy-gateway-policies) |
| `kgateway` | kgateway 2.3 or later | A `TrafficPolicy` per route with the same timeouts and CORS; see [kgateway](#kgateway) |
| `none` | Any other Gateway API implementation | No policies; see [Other Gateway API implementations](#other-gateway-api-implementations) |

The policy kinds exist only where their implementation is installed, so a
mismatch fails the install on unknown kinds. With `kgateway` or `none`, the
chart renders no Envoy Gateway kind, including the timeout policies that
`assistant.enabled` adds.

### Envoy Gateway policies

With `routing.provider: gateway`, the chart renders Envoy Gateway
(`gateway.envoyproxy.io`) resources next to the standard routes:

| Kind | Purpose | Toggle |
|---|---|---|
| `BackendTrafficPolicy` | Active health checks and route timeouts for the BEP, gRPC API, web API, and MCP routes; timeouts for the dashboard BFF | `gateway.healthChecks.enabled`, `gateway.timeouts.enabled` |
| `SecurityPolicy` | CORS for the BEP gRPC, API gRPC, API web, and MCP routes | `gateway.cors.enabled` |
| `ClientTrafficPolicy` | [Client connection tuning](#client-connection-tuning-for-high-rtt-clients) | `gateway.clientTrafficPolicy.enabled`, off by default |
| `EnvoyPatchPolicy` | Preserve gRPC-web on the dashboard's same-origin API path | `gateway.dashboardGrpcWeb.enabled`, on by default |

Health checks probe gRPC routes over TCP and HTTP routes on unauthenticated
readiness or metadata endpoints. The dashboard gets a timeout-only policy,
`<dashboard-route>-timeouts`, without active health checks. Grafana gets no
`BackendTrafficPolicy`. The CORS policies (`gateway-cors-policy` for BEP gRPC,
API gRPC, and API web; `mcp-cors-policy` for MCP) live in the release namespace
beside the routes they target; `ClientTrafficPolicy` and `EnvoyPatchPolicy` are
created in the Gateway's namespace, because a Gateway-scoped policy must live
beside the Gateway it targets.

Health checks and timeouts for a route share one `BackendTrafficPolicy`, named
`<route>-health-check`. Envoy Gateway does not merge policies of the same kind
that target the same route at the same level: it applies the oldest and marks
the rest `Overridden=True`. Keep that in mind before adding policies of your
own.

These kinds render only while `gateway.policies` is `envoyGateway`, the
default; see [Gateway policies](#gateway-policies). The toggles in the table
turn single policies off. They do not remove the API gRPC and dashboard
timeout policies while the assistant is on, because those carry the
assistant's streaming timeout.

### kgateway

Follow the [kgateway installation guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/kgateway.md) for the shared Gateway, values overlay and traffic checks.

```yaml
routing:
  provider: gateway
gateway:
  policies: kgateway
```

kgateway 2.3 or later is needed; earlier releases cannot attach a
`TrafficPolicy` to a `GRPCRoute`. The chart renders one `TrafficPolicy` per
route, named `<route>-traffic`, from the values it uses on Envoy Gateway:

| Route | `timeouts.request` by default | CORS |
|---|---|---|
| `bep-cloud-grpc` | `0s` | The dashboard host, with credentials |
| `api-cloud-grpc` | `300s` | The dashboard host, with credentials |
| `api-web` | `300s` | The dashboard host, with credentials |
| `dashboard` | `300s` | None; the dashboard calls its own host |
| `mcp` | `300s` | Any `https://` origin, without credentials |

The request timeouts come from `gateway.timeouts.<route>.requestTimeout`, and
with `assistant.enabled: true` the API gRPC and dashboard routes get at least
`assistant.streamTimeoutSeconds`, as on Envoy Gateway; see
[Route timeouts](#route-timeouts). The CORS rules come from `gateway.cors`,
with `maxAge` in whole seconds. Without these policies, kgateway's Envoy ends
each request 15 seconds after the client finishes sending. On the BES route
that cuts the end of each upload, where Bazel waits for the publisher to
acknowledge the last events, and on the API routes it cuts long queries.

A route whose request timeout is `0s` also gets `timeouts.streamIdle: 0s`, as
on Envoy Gateway. Envoy otherwise resets a stream that carries no data for 5
minutes. Bazel sends few or no build events while it waits for long actions,
so on the BES route that ended the upload with
`The Build Event Protocol upload failed: ... stream timeout`.

Some Envoy Gateway settings have no kgateway counterpart in the chart, and
none is needed:

- **Health checks** (`gateway.healthChecks`). Envoy sends traffic only to
  Pods whose readiness probes pass.
- **`maxStreamDuration` and `connectionIdleTimeout`.** Envoy's defaults
  apply: no stream limit and a one-hour idle timeout for connections without
  open streams.
- **Dashboard gRPC-web exception** (`gateway.dashboardGrpcWeb`). kgateway
  adds no gRPC-web filter, so the dashboard's gRPC-web calls reach it
  unchanged; see
  [Dashboard gRPC-web forwarding](#dashboard-grpc-web-forwarding).
- **HTTP/2 to the backends.** kgateway uses HTTP/2 to a backend when the
  Service port declares it, and the chart's gRPC Services set
  `appProtocol: kubernetes.io/h2c`.
- **Client connection tuning** (`gateway.clientTrafficPolicy`). kgateway
  keeps Envoy's default buffers and HTTP/2 windows unless a `ListenerPolicy`
  sets them. Consider one only if large uploads fail; see
  [Client connection tuning](#client-connection-tuning-for-high-rtt-clients).

After the install, check that kgateway accepted each policy: the `Accepted`
and `Attached` conditions under `status.ancestors` should be `True`.

```bash
kubectl -n hermetiq get trafficpolicies
kubectl -n hermetiq describe trafficpolicy bep-cloud-grpc-traffic
```

With the BES route's timeout removed, Bazel's `--bes_timeout` bounds the
upload; see
[Bazel client settings](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bazel-client-settings.md).
Set `gateway.policies: kgateway` in the Buildbarn chart too; it also renders
the frontend circuit breaker. See its
[kgateway](https://github.com/Hermetiq/hermetiq-k8s/blob/main/charts/buildbarn/README.md#kgateway)
section.

### Other Gateway API implementations

On a Gateway API implementation other than Envoy Gateway or kgateway, set
`gateway.policies: none`. The chart then renders only `GRPCRoute` and
`HTTPRoute` resources. Give the routes the same limits with that
implementation's own policies:

- **Route timeouts.** Envoy-based implementations apply a 15-second timeout
  to a route that sets none. Remove the timeout on `bep-cloud-grpc`, and give
  `api-cloud-grpc`, `api-web`, `dashboard` and `mcp` 300 seconds, or at least
  `assistant.streamTimeoutSeconds` with the assistant on.
  [Route timeouts](#route-timeouts) explains each value.
- **CORS** on `bep-cloud-grpc`, `api-cloud-grpc` and `api-web` for the
  dashboard host, and on `mcp` for any HTTPS origin without credentials, with
  the methods and headers in `gateway.cors`.
- **gRPC-web.** If the implementation translates gRPC-web to gRPC, it must
  not do so on the dashboard host; see
  [Dashboard gRPC-web forwarding](#dashboard-grpc-web-forwarding).
- **Client buffers and HTTP/2 windows.** The optional `ClientTrafficPolicy`
  exists because Envoy Gateway's defaults are small. Other implementations
  have their own defaults; check them if large requests fail.

### Dashboard gRPC-web forwarding

The dashboard's `/grpc/` calls pass through oauth2-proxy and nginx before reaching
the API's gRPC-web adapter. They must keep their gRPC-web framing along this
HTTP/1.1 path. Envoy Gateway's shared gRPC-web filter otherwise translates them
to native gRPC too early, producing HTTP 505 even though `/auth/me` succeeds.

With `routing.provider: gateway`, the chart's `EnvoyPatchPolicy` disables that
translation only for the configured dashboard hostname. The API and Buildbarn
hosts keep their existing translation, and other virtual-host filters are
preserved. The policy is not rendered for Contour, ingress-nginx, or GKE's
`gateway-httproute-only` provider.

> **Contour is not verified for the dashboard in this release.** Contour's
> Envoy enables the same gRPC-web translation on every route and has no
> per-route setting to turn it off, so dashboard queries under
> `routing.provider: contour` are expected to return HTTP 505 while sign-in
> works. The API, MCP and BEP hosts are not affected. The install notes repeat
> this warning. Verify a dashboard query after installing, or use
> `routing.provider: gateway` with Envoy Gateway or kgateway, or `ingress`.
> kgateway, ingress-nginx and GKE's load balancer do not translate gRPC-web
> and need no exception.

Enable patch policies in the Envoy Gateway controller before installing Hermetiq.
For the controller's Helm chart, merge this into its existing values:

```yaml
config:
  envoyGateway:
    extensionApis:
      enableEnvoyPatchPolicy: true
```

Restart the controller after updating its configuration. See the
[Envoy Gateway patch-policy guide](https://gateway.envoyproxy.io/v1.7/tasks/extensibility/envoy-patch-policy/)
for the controller setup. This controller setting is separate from the Hermetiq
chart's values:

```yaml
gateway:
  dashboardGrpcWeb:
    enabled: true
    listenerNames: [https]
```

Set `listenerNames` to every HTTPS listener serving the dashboard. The default
is `https`; the chart supports per-Gateway HTTPS listeners and derives each
route-configuration name as `<Gateway namespace>/<Gateway name>/<listener>`.
This HTTPS format is unchanged by Envoy Gateway's `XDSNameSchemeV2`; the policy
has been verified with v1.7.2. See the
[xDS naming reference](https://gateway.envoyproxy.io/v1.8/tasks/extensibility/envoy-patch-policy/#xds-name-scheme-v2).

For plaintext HTTP listeners with `XDSNameSchemeV2`, route-configuration names
use `http-<port>`. With `mergeGateways`, Envoy Gateway requires the patch policy
to target the GatewayClass. For either layout, install an operator-managed
dashboard exception using the actual xDS names and target, then set
`gateway.dashboardGrpcWeb.enabled: false` to avoid rendering this chart's
per-Gateway policy. The exception must preserve gRPC-web on the dashboard host;
disabling the chart policy alone does not correct the transport.

Confirm the applicable `EnvoyPatchPolicy` reports `Programmed=True` after the
upgrade, and verify a dashboard gRPC call as well as sign-in. A policy that
names a missing listener cannot protect that route. On another Gateway
implementation, `gateway.policies: kgateway` or `none` leaves the policy out.

### Route timeouts

`gateway.timeouts` sets Envoy Gateway timeouts on the chart's gRPC, web API,
dashboard, and MCP routes. It applies to `routing.provider: gateway` only
and is on by default. With `gateway.policies: kgateway`, the request timeouts
go into kgateway `TrafficPolicy` resources instead; see [kgateway](#kgateway). Without it, Envoy applies its 15-second default route timeout. The
other providers bound the gRPC routes and the dashboard route with one
setting each, 300 seconds by default: Contour through
`contour.httpProxy.responseTimeout`, nginx Ingress through
`ingress.grpc.proxyReadTimeoutSeconds` and `proxySendTimeoutSeconds`, and GKE
through `gateway.gke.backendPolicy.timeoutSec`. The dashboard route is
included because the dashboard's own API calls arrive on it. With the
assistant enabled, the API and dashboard bounds are raised to at least
`assistant.streamTimeoutSeconds` on every provider.

| Route | `requestTimeout` | `maxStreamDuration` |
|---|---|---|
| `bepGrpc` | `0s` | `0s` |
| `apiGrpc` | `300s` | not set |
| `apiWeb` | `300s` | not set |
| `dashboard` | `300s` | not set |
| `mcp` | `300s` | `0s` |

`"0s"` disables a timeout; it does not mean "immediate". A value that is not
set is omitted, which leaves Envoy's own default in place. Each of these
routes also sets `connectionIdleTimeout: 1h`. Grafana has no chart-managed
timeouts.

Envoy measures a route timeout from the end of the downstream request (the
client's half-close) to the completed upstream response. It therefore does not
cap the upload phase of a bidirectional stream. It does cap everything after
the half-close, and it caps a server-streaming response in full, because those
clients half-close immediately. That explains the defaults:

- `bepGrpc`: Bazel's BES `PublishBuildToolEventStream` is bidirectional and
  lives for the whole build, so the upload phase is not exposed, but the drain
  after Bazel half-closes is. Under the default
  `--bes_upload_mode=wait_for_upload_complete`, Bazel blocks there until the
  publisher acknowledges the remaining events. A publisher under NATS
  backpressure or in the middle of a rollout can exceed 15 seconds, which
  surfaces as a BES upload failure at the end of an otherwise successful
  build. `PublishLifecycleEvent` on the same route is unary and capped
  outright. Bound this route with Bazel's `--bes_timeout` instead.
- `apiGrpc`: unary analytics queries from the dashboard, MCP, and the CLI.
  Fifteen seconds is a plausible p99 for a wide-time-range Build History or
  trends query, and an Envoy reset surfaces as a generic gRPC error, not as a
  query timeout. The route is bounded, not disabled, and 300 seconds matches
  the Contour and GKE providers.
- `apiWeb`: REST and gRPC-web traffic on the external API hostname. Analytics
  queries receive the same bound as `apiGrpc`.
- `dashboard`: same-origin browser REST and gRPC-web calls through the
  authenticated dashboard BFF, with the same bound as the external API.
  Assistant streams also use this route, so enabling the assistant raises its
  request and stream limits to at least `assistant.streamTimeoutSeconds`.
- `mcp`: streamable-HTTP MCP traffic. A tool call can run a wide-time-range
  analytics query while the response stream stays open, so it needs the same
  headroom as `apiGrpc`.

Set `gateway.timeouts.enabled: false` to drop the chart-managed timeouts and
keep the health checks. With `assistant.enabled: true`, the API gRPC and
dashboard routes retain timeout policies even when ordinary timeouts are
disabled, and their request and stream limits are raised to at least
`assistant.streamTimeoutSeconds`; see [Streaming timeout](#streaming-timeout).

### Client connection tuning for high-RTT clients

`gateway.clientTrafficPolicy.enabled: true` renders an Envoy Gateway
`ClientTrafficPolicy` for the client-to-Envoy leg. It applies to
`routing.provider: gateway` with `gateway.policies: envoyGateway` only. The chart default is off and the starter
values turn it on; enable it when Bazel clients are far from the cluster.

Envoy Gateway's own defaults are conservative for build traffic. The chart's
values replace them:

| Setting under `gateway.clientTrafficPolicy` | Envoy Gateway default (v1.7.2) | Chart value |
|---|---|---|
| `bufferLimit`, the per-connection buffer | 32Ki | `8Mi` |
| `http2.initialStreamWindowSize` | 64Ki | `16Mi` |
| `http2.initialConnectionWindowSize` | 1Mi | `24Mi` |
| `http2.maxConcurrentStreams` | 100 | `1024` |
| `timeout.http.idleTimeout` | 1h | `7200s` |
| `tcpKeepalive` | | 60s idle, 15s interval, 5 probes |

The buffer limit matters most. At 32Ki, large BEP uploads and CAS blob
transfers hit watermark backpressure almost immediately, and every drain and
refill costs a full client round trip. The HTTP/2 windows are a second,
independent cap, so raising only `bufferLimit` can still produce
`413 request_payload_too_large`. The idle timeout is what prevents connection
churn: Envoy's HTTP idle timeout is request-based, and neither HTTP/2 PINGs
nor TCP keepalives reset it.

The policy is Gateway-scoped, so one policy covers every route on the target
listener: this chart's BEP, API, dashboard, and MCP routes and, on a shared
Gateway, the Buildbarn chart's CAS and AC routes. The Buildbarn chart ships
the same settings under the same key for standalone installs. Enable the
policy in exactly one chart. `ClientTrafficPolicy` resources do not merge:
with two on one Gateway, the oldest by creation time wins and the other
reports `Overridden=True`. The charts use different default policy names
(`hmq-gateway-client-traffic` and `bb-gateway-client-traffic`), so an
accidental double enable shows up in policy status, not as a Helm ownership
conflict.

Watch two things after enabling it. `bufferLimit` is per-connection memory on
the Envoy proxy, which often runs as a single replica, so check its memory
use. And without `gateway.clientTrafficPolicy.sectionName` the policy applies
to every listener on the Gateway; a listener-scoped policy fully overrides a
Gateway-scoped one instead of combining with it.

On TLS listeners the policy also advertises `h2` for gRPC and `http/1.1` for
browser traffic through `spec.tls.alpnProtocols`.

## Redis-compatible cache

**Values:** `redis`. The starter points at the DragonflyDB Service and its
password Secret.

```yaml
redis:
  host: dragonfly.hermetiq.svc.cluster.local
  password:
    existingSecret: dragonfly-auth
```

`redis.host` is required. The password is read from the Secret named by
`redis.password.existingSecret`, under `redis.password.existingSecretKey`
(default `password`). `redis.password.value` is the inline alternative. A
host and a password are all the chart passes to the application.

This is a rebuildable cache, not a system of record. For
[cache-event analytics](#cache-event-analytics) it also holds digest
metadata, so size its memory for your Buildbarn shard count; see
[Large-scale deployments](#large-scale-deployments-and-high-throughput-ingest).
[DragonflyDB or Redis](#dragonflydb-or-redis) under the prerequisites covers
installing the cache itself.

## NATS ingest and stream configuration

**Values:** `nats`, `app.streamPartitionCount`,
`subscriber.dropUnknownInvocations`. The starter sets `nats.url` and a
partition count of 4.

`nats.url` is the NATS client endpoint and is required. Hermetiq creates its
own streams there. [NATS JetStream](#nats-jetstream) under the prerequisites
covers the server.

### Stream partitions

`app.streamPartitionCount` sets the number of ingest partitions, N. For each
partition `i` from 0 to N-1 there is:

- one subscriber Deployment, `bep-nats-sub-<i>`, and
- one set of JetStream streams: `BEP_BUILD_TOOL_<i>`, `CACHE_ENRICH_<i>`, and
  `ACTION_STREAM_<i>`.

An invocation is assigned to a partition by `fnv32a(invocation_id) % N`, and
that partition's subscriber processes its events in order. Keep
`subscriber.replicas: 1`, because one consumer per partition is what preserves
per-build ordering. Subscriber Deployments roll with `maxSurge: 0` and
`maxUnavailable: 1`, so two consumers never run on one partition.

When choosing N:

- The chart default is `9`. The starter values set `4`.
- Choose N before production traffic starts. Changing it alters the stream and
  Deployment topology, and reducing it leaves unconsumed messages on the
  higher-numbered streams.
  [Large-scale deployments](#large-scale-deployments-and-high-throughput-ingest)
  has a sizing table.

### Stream configuration

The chart renders its packaged `files/config/nats_streams.json` into the
`bep-nats-stream-config` ConfigMap. The file defines these streams:

| Stream | Storage | Replicas | Retention |
|---|---|---|---|
| `BEP_BUILD_TOOL_<i>` | file | 3 | 30 minutes |
| `ACTION_STREAM_<i>` | file | 1 | 30 minutes |
| `CACHE_ENRICH_<i>` | file | 1 | 1 hour |
| `FWD_STREAM` | file | 1 | 10 minutes |

Each of the first three has a dead-letter stream (`BEP_DLQ_STREAM`,
`ACTION_DLQ_STREAM`, `CACHE_ENRICH_DLQ_STREAM`), kept for 24 hours, or 6 hours
for actions.

Hermetiq 1.2.1 and earlier also create a `CACHE_EVENTS_<i>` stream per partition
and `CACHE_DLQ_STREAM`. Nothing uses them from 1.3.0; see
[Remove the old cache event streams](#remove-the-old-cache-event-streams).

Only the build-tool stream is replicated, because the whole ingest path
depends on it; that is why [NATS needs three servers](#nats-jetstream). At
startup, Hermetiq updates managed streams' `maxAge` and any configured
positive `maxBytes` limit in place. It also repairs the action dead-letter
stream's subjects, keeping its retained messages. Other subjects, storage,
replicas and retention policy keep their live values; changing the JSON alone
does not update them. To change the
configuration file, copy the packaged file, edit it, and point
`nats.streamConfig.existingConfigMap` at your own ConfigMap:

```yaml
nats:
  streamConfig:
    existingConfigMap: hermetiq-nats-stream-config
    configMapKey: nats_streams.json
    rolloutChecksum: "sha256-or-version-of-the-config"
```

Two edits are common:

- For a single-server test NATS, set `"replicas": 1` on
  `bep.buildToolStream`.
- For resilience to NATS node loss on the action and cache-enrich streams in
  production, raise `action.stream.replicas` and
  `cacheEnrich.stream.replicas` to `3`.

The selected key is mounted at `/config/nats-streams/nats_streams.json` in
the publisher and subscriber Pods. Change `rolloutChecksum` whenever the
external content changes; see
[External configuration ConfigMaps](#external-configuration-configmaps).

The same file tunes the subscribers. Per consumer, `workerQueueCapacity`,
`pipelineMaxQueuedMessages`, and `pipelineMaxQueuedBytes` control fetch-ahead;
keep `maxAckPending` at or above `pipelineMaxQueuedMessages` so that the
server does not cap the pipeline first. `storeBatchMaxEvents`,
`storeBatchMaxWait`, and `storeBatchParallelism` control how database calls
are coalesced. These are advanced settings. Start with the packaged file and
change them only with ingest, NATS, and database telemetry in view.

### Actions without a known invocation

`subscriber.dropUnknownInvocations` defaults to `false`, preserving the
normal retry and dead-letter behavior for Bazel actions and actions without
a tool name whose invocation is not yet known. Unknown invocations explicitly
attributed to non-Bazel tools are already dropped. To discard unknown-invocation
actions from every tool immediately:

```yaml
subscriber:
  dropUnknownInvocations: true
```

This sets `BBCAL_DROP_UNKNOWN_INVOCATIONS=true` on every subscriber.

When enabled, the subscriber acknowledges and drops an action as soon as
the invocation lookup confirms it is missing, including on the first
delivery. These actions do not enter the DLQ. Database and lookup failures
still retry; they are not treated as a missing invocation. Dropped actions
are counted by
`hermetiq_remote_actions_dropped_total{reason="unknown_invocation"}`
without a per-action log line.

Enable this only when actions without ingested BEP invocations are expected
and their analytics are not needed. An action can arrive before its BEP
invocation: dropping on the first miss loses that action's analytics even
if the invocation arrives later. Changing the value rolls the subscriber
Deployments. Configure this through the value above: the chart refuses
`BBCAL_DROP_UNKNOWN_INVOCATIONS` in `subscriber.env`.

### Build event backpressure

Bazel streams build events to the publisher, `bep-nats-pub`, which stores
each one in its partition's `BEP_BUILD_TOOL_<i>` stream and acknowledges it to
Bazel once JetStream has stored it. The publisher caps how many stores can
wait on JetStream at once and retries a failed store a few times. When
JetStream stays slow, for example while a NATS server restarts or its disk is
busy, the publisher logs and returns one of these errors, and Bazel retries:

- `UNAVAILABLE: failed to publish to JetStream subject '...': nats: timeout waiting for ack`
- `RESOURCE_EXHAUSTED: JetStream async publish capacity unavailable for subject '...'`

At the end of the build, Bazel waits for the publisher to acknowledge every
event, for at most `--bes_timeout`. If that runs out, Bazel exits with code 38
although the build succeeded. To ride out a few minutes of backpressure:

- Set `--bes_timeout` to 300–600 seconds on the clients; see
  [Bazel client settings](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bazel-client-settings.md#build-event-upload).
- Leave the BES route without a Gateway timeout, so that `--bes_timeout` is
  the only limit; see [Route timeouts](#route-timeouts) and
  [Other Gateway API implementations](#other-gateway-api-implementations).
  On Contour, ingress-nginx and GKE the BES route shares the 300-second
  bound of `contour.httpProxy.responseTimeout`,
  `ingress.grpc.proxyReadTimeoutSeconds` and `proxySendTimeoutSeconds`, or
  `gateway.gke.backendPolicy.timeoutSec`; raise it above `--bes_timeout`.
- Size NATS rather than the publisher. More publisher replicas don't help,
  because the wait is on JetStream. Run three NATS servers with the CPU,
  memory and low-latency disk in
  [Large-scale deployments](#large-scale-deployments-and-high-throughput-ingest).

To keep a CI job's own exit code when only the upload fails, see
[CI jobs](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bazel-client-settings.md#ci-jobs).

## Observability

**Values:** `otel`, `victoriaMetrics`, `subscriber.workerMetrics`, `promqlQueries`,
`app.victoriaLogsEnabled`. The starter sets the OTLP endpoint and the
VictoriaMetrics query URL, and enables the metrics-backed tools.

### OpenTelemetry

```yaml
otel:
  endpoint: http://otel-collector.hermetiq.svc.cluster.local:4317
```

`otel.endpoint` is required. The Hermetiq workloads send their metrics and
traces to this OTLP receiver. Give the full URL, with scheme and port; the
Buildbarn chart's `hosts.otel`, by contrast, takes a bare hostname.

| Value | Default | Purpose |
|---|---|---|
| `otel.protocol` | `grpc` | OTLP transport |
| `otel.serviceName` | `hermetiq` | Service name attached to the telemetry; required |
| `otel.mtls.enabled`, `otel.mtls.secretName` | `false`, empty | Mounts the named Secret at `otel.mtls.mountPath` (default `/config/mtls`) for mutual TLS to the collector |

### Metrics-backed infrastructure tools

```yaml
victoriaMetrics:
  metricsEnabled: true
  projectLabelEnabled: true
  projectLabel: namespace
  baseUrl: http://vmselect-vmks.hermetiq.svc.cluster.local:8481/select/0/prometheus
```

`victoriaMetrics.metricsEnabled` (chart default `false`) registers the MCP
server's five PromQL-backed Buildbarn health tools. The two
VictoriaLogs-backed tools share the same client, so they are registered only
while it is on. The remaining MCP tools are unaffected. Enable it only when
the API can reach the read endpoint.

For the API's packaged metrics queries, `victoriaMetrics.baseUrl` must be the
VictoriaMetrics Prometheus-compatible read endpoint: vmselect, including its
`/select/<tenant>/prometheus` path. Do not include `/api/v1/query` or use the
vminsert endpoint. Left empty, the application falls back to a URL
that only suits a stack installed as `vm` in an `obs` namespace, so set it.

`victoriaMetrics.projectLabelEnabled` scopes the packaged PromQL selectors to
the project, and `victoriaMetrics.projectLabel` (default `namespace`) names
the label. With `namespace`, queries match the project's Buildbarn namespace
setting, which must name the namespace Buildbarn runs in; the Buildbarn
chart's recording rules keep that label. The RBE Infrastructure page and
Barn Owl's namespace evidence need this scoping. Leave it `false` only for a
self-managed, single-tenant Buildbarn whose metrics do not follow those rules.

### Completed-action worker metadata

Subscribers can look up the Kubernetes nodes that ran completed actions in
the same metrics store. This is optional and independent of the API's
`victoriaMetrics.metricsEnabled` setting:

```yaml
subscriber:
  workerMetrics:
    enabled: true
victoriaMetrics:
  baseUrl: http://vmselect-vmks.hermetiq.svc.cluster.local:8481/select/0/prometheus
```

`victoriaMetrics.baseUrl` is shared by the API and the subscribers, and the
starter's vmselect URL already works for both. Point it at Prometheus only if
the API's metrics tools are off or read from the same store. Use a
Prometheus-compatible base URL reachable from every subscriber; the client
appends `/api/v1/query`. An explicit endpoint is required when this
feature is enabled. For VictoriaMetrics, use the vmselect URL described
above. This setting queries an existing store; it does not install one or
enable scraping. The default worker-enrichment queries work with Prometheus;
some API infrastructure queries use MetricsQL extensions, so enabling the
API's metrics tools against that store may require additional query overrides.

The default worker lookup reads `kube_node_labels{node="<worker-node-name>"}`
from kube-state-metrics. Its `node` label must match the node name in
Buildbarn's completed-action worker metadata. Labels for OS, architecture,
instance type, region, zone and capacity type enrich the worker record.
kube-state-metrics adds node labels to `kube_node_labels` only when its
`--metric-labels-allowlist` names them, for example `nodes=[*]`; without
that, the lookup finds the node but records none of these labels. The
worker record's optional hourly price requires the separate node-price
metrics. This
does not enable per-action cost attribution. NATS and Dragonfly scrape
settings do not supply these node metrics. A store with different names can
override `costNodeLabels` and the pricing queries through `promqlQueries`.

Subscribers mount the same PromQL ConfigMap as the API when worker metrics
are enabled. Update `promqlQueries.rolloutChecksum` whenever an external
ConfigMap changes to roll all consuming subscriber partitions as well as
the API. Configure the flag, endpoint and query file through these values,
not through duplicate `subscriber.env` entries.

`subscriber.workerMetrics.enabled` defaults to `false`. Completed actions
and their reported worker node/pod names are still ingested when enrichment
is disabled or the metrics store has no matching node. Metrics integration
is needed only for the additional node metadata and optional node hourly price.

### PromQL query configuration

The MCP infrastructure tools read their query templates from
`/config/promql/promql.json`. The packaged templates target the recording
rules shipped with the Hermetiq Buildbarn chart. A self-managed Buildbarn with
different recording-rule names can supply a replacement ConfigMap:

```yaml
promqlQueries:
  existingConfigMap: hermetiq-promql-config
  configMapKey: promql.json
  rolloutChecksum: "sha256-or-version-of-the-config"
```

Partial overrides are supported. Unknown template placeholders and blank
required queries fail API startup, so that an incomplete file cannot silently
return incomplete diagnostics.

Scheduler queue assessments join measurements on
`(instance_name_prefix, platform, size_class)`. Overrides for executing peaks,
saturated minutes, and completed actions must preserve all three labels.
Aggregating the prefix away combines shared and private queues and prevents
private-pool capacity diagnosis.

Worker-pool CPU and memory request charts use `rbePoolPods` to select pods
through their ReplicaSet and Deployment owners, excluding pods created before
the current Deployment. The ownership selection is fixed at the requested
window end; query length does not grow with pod churn. Custom overrides of
`rbeContainerCpuRequestPercent` and `rbeContainerMemoryRequestPercent` must
use the `${poolPods}` expression in both usage and request sums. Override
`rbePoolPods` too if your installation renames the Kubernetes ownership
metrics or labels.

The templates load at API startup and, when worker metrics are enabled,
subscriber startup. After changing an external ConfigMap, change
`promqlQueries.rolloutChecksum` to roll those workloads; see
[External configuration ConfigMaps](#external-configuration-configmaps).

### Dashboards and scrape objects

The chart renders two kinds of objects for the metrics stack.

The first is Grafana dashboards. Each packaged dashboard becomes a ConfigMap
named `hermetiq-grafana-dashboard-<name>` with the label
`grafana_dashboard: "1"`, which the metrics stack from the repository guide
loads into Grafana. They cover BEP ingest, query and SQL performance, NATS and
JetStream, DragonflyDB, an overview (`hermetiq-demo`), and six Buildbarn
dashboards. The dashboard JSON is rendered with the default project ID, the
Buildbarn namespace, and two datasource UIDs. Override
`victoriaMetrics.metricsDatasourceUid` (default `VictoriaMetrics`) and
`victoriaMetrics.logsDatasourceUid` (default `VictoriaLogs`) when Grafana
provisions the datasources under other UIDs.

The second is pod scrapes. `victoriaMetrics.natsPodScrape` and
`victoriaMetrics.dragonflyPodScrape` render `VMPodScrape` objects that scrape
the NATS and DragonflyDB Pods. Both are enabled by default. Each has a
`selectorLabels` map and a `port`; check that they match the labels and
metrics port of your NATS and DragonflyDB Pods.

> **Warning:** `VMPodScrape` is a VictoriaMetrics operator kind. On a cluster
> without the operator's CRDs, the install fails with
> `no matches for kind "VMPodScrape"`. Install the metrics stack first, or turn
> both scrapes off as shown below.

```yaml
victoriaMetrics:
  natsPodScrape:
    enabled: false
  dragonflyPodScrape:
    enabled: false
```

### VictoriaLogs

Set `app.victoriaLogsEnabled: true` only when VictoriaLogs is deployed and
reachable. Set `api.env.VL_BASE_URL` to its HTTP API endpoint, and keep
`victoriaMetrics.metricsEnabled: true` for the shared metrics and logs client.
This example enables event history and leaves cost reporting off:

```yaml
app:
  victoriaLogsEnabled: true
  costReportTickerEnabled: false
api:
  env:
    VL_BASE_URL: http://victorialogs.observability.svc.cluster.local:9428
victoriaMetrics:
  metricsEnabled: true
  baseUrl: http://vmselect.observability.svc.cluster.local:8481/select/0/prometheus
```

This chart does not install VictoriaLogs. Without it, Barn Owl still has core
metrics and Kubernetes evidence, and reports event history as unavailable. If
an enabled source fails, Barn Owl reports incomplete coverage. Read that as
missing data, not as evidence that nothing happened.

## Workload identity

**Values:** `gcpWorkloadIdentity`, `azureWorkloadIdentity`,
`serviceAccount.annotations`. The starter enables `gcpWorkloadIdentity`; the
chart default is off.

Workload identity gives the Hermetiq Pods a cloud identity without stored
keys. Features that use it include [progress log storage](#progress-log-storage),
trace profiles, output files, [BigQuery analytics](#bigquery-analytics-optional) and
[Google-authenticated cache reads](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/google-cache-read-authentication.md).
The object-storage features support Google Cloud Storage and Azure Blob
Storage; progress log storage also supports
[S3-compatible stores](#s3-compatible-storage). Remove the starter's GCP block
outside GKE, and on GKE if you use none of these features.

```yaml
gcpWorkloadIdentity:
  enabled: true
  serviceAccount: hermetiq-bep@<gcp-project>.iam.gserviceaccount.com

# Or on AKS:
azureWorkloadIdentity:
  enabled: true
  clientId: <azure-client-id>
```

On GKE, create the Google service account, grant it the roles
the enabled features need, and allow the chart's Kubernetes ServiceAccount
(`bep-nats` in the release namespace by default) to impersonate it before
enabling the value:

```bash
gcloud iam service-accounts create hermetiq-bep \
  --display-name="Hermetiq BEP NATS" \
  --project=<gcp-project>

gcloud iam service-accounts add-iam-policy-binding \
  hermetiq-bep@<gcp-project>.iam.gserviceaccount.com \
  --role=roles/iam.workloadIdentityUser \
  --member="serviceAccount:<gcp-project>.svc.id.goog[hermetiq/bep-nats]"
```

The chart then adds the `iam.gke.io/gcp-service-account` annotation to the
ServiceAccount. On AKS it adds the `azure.workload.identity/use` label to the
ServiceAccount and to the API, publisher, subscriber, bootstrap, and
maintenance Pods, but not to the dashboard or the Grafana proxy, and it adds
the `azure.workload.identity/client-id` annotation to the ServiceAccount.

For another identity mechanism, set `serviceAccount.annotations`. On EKS, for
example, IRSA is the role annotation below; EKS Pod Identity needs no chart
value, only a Pod Identity association for the `bep-nats` ServiceAccount.

```yaml
serviceAccount:
  annotations:
    eks.amazonaws.com/role-arn: arn:aws:iam::<account>:role/<role>
```

Pods pick up a new identity only when they start. After adding the
annotation or a Pod Identity association, restart the API, publisher and
subscriber Deployments:

```bash
kubectl -n hermetiq rollout restart deployment \
  -l 'app.kubernetes.io/component in (api,publisher,subscriber)'
```

Grant the resulting identity only the permissions that the enabled features
need: progress-log storage needs read and write access for
the subscribers and API Pods, and trace and output-file features may need
additional read access. Google-authenticated cache reads also need the cache
server to authorize this identity and the operator to configure
`app.rpcGoogleIdTokenTargets`; the Workload Identity annotation alone does
not add an ID token to cache RPCs.

## Application settings

**Values:** `app`. The starter sets the partition count and repository URL
normalization. Configure administrator groups under
`authorization`; see [Admin access](#admin-access).

| Value | Chart default | Starter | Purpose |
|---|---|---|---|
| `app.streamPartitionCount` | `9` | `4` | Number of ingest partitions; see [Stream partitions](#stream-partitions) |
| `app.normalizeRepoUrls` | `false` | `true` | Stores the SSH, HTTPS, and scp-style forms of one git remote under a single host/owner/repo key, so per-repository analytics group together |
| `app.grpcAuthUserProvider` | `jwks` | | Identity provider type for the API and publisher; see [gRPC authentication](#grpc-authentication) |
| `app.invocationStartEvent` | `build_tool` | | How invocation rows are created. Keep the default; `lifecycle` is a legacy mode. Set it here, never in a workload `env` map. |
| `app.victoriaLogsEnabled` | `false` | | VictoriaLogs-backed tools and RBE Kubernetes events; see [VictoriaLogs](#victorialogs) |
| `app.costReportTickerEnabled`, `app.openCostUrl` | `false`, empty | | OpenCost-backed cost reporting; see [Cost reporting](#cost-reporting) |
| `app.rawBepExportEnabled`, `app.rawBepExportBucket` | `false`, empty | | A separate archive of raw build events in a GCS bucket or Azure container, given as a bare name. It is unrelated to [progress log storage](#progress-log-storage). |
| `app.rpcGoogleIdTokenTargets` | `{}` | | Cache endpoints and the Google ID-token audience each may receive, for Google-authenticated cache and profile reads on GKE; see [Google-authenticated cache reads](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/google-cache-read-authentication.md) |
| `app.terminationGracePeriodSeconds` | `90` | | Termination grace for the API, publisher, and subscriber Pods. Keep it above the application's 80-second shutdown timeout, which in turn exceeds its 45-second endpoint drain. |

The remaining `app` values (`environment`, `otelInterval`, `buildIdMode`,
`buildIdRegex`, `taskQueueName`, `ghEnvDir`, `mcpProtoIntelToolsEnabled`) keep
their chart defaults in the starter.

## Authentication and SSO

**Values:** `oidc`, `api.jwt`, `publisher.jwks`, `publisher.trustedCalCidrs`,
`authorization`, `api.scim`, `bootstrap.administratorRoster`, `dashboard.oauth2Proxy`,
`grafana.oauth2Proxy`. The starter sets the issuer and the OAuth client Secret;
configure project grants and administrator groups for your installation.

These controls answer different questions:

| Control | What it decides |
|---|---|
| `dashboard.oauth2Proxy.emailDomains` and `allowedGroups` | Who may sign in through the shared UI proxies. Passing this gate grants no Hermetiq or Grafana role. |
| `api.jwt.groupsClaim`, `publisher.jwks.groupsClaim` | Which verified JWT claim contains group names. These fields name a claim; they do not grant a role. |
| `authorization.administratorGroups` or the default verified admin group | Who administers the Hermetiq installation. See [Admin access](#admin-access). |
| `bootstrap.administratorRoster` | Optionally maintains the members of one dedicated SCIM administrator group from Helm values. See [Administrator roster](#optional-helm-managed-administrator-roster). |
| `authorization.defaultAccess`, project memberships, `groupBindings`, and `serviceAccounts` | Which projects a principal may access and whether they have Viewer, Builder, or project Admin permissions. |
| Grafana's own organization roles | What a signed-in user may do in Grafana. Hermetiq project and installation roles do not assign Grafana roles. |

The [dashboard BFF](#browser-authorization-and-independent-jwt-profiles) transports
the signed-in user's token to the API; the API makes the permission decisions.

Three kinds of caller reach Hermetiq: browsers, which sign in through
oauth2-proxy; clients of the gRPC API, BEP ingest, and MCP endpoints, which
present bearer tokens; and Buildbarn workers, which present no credential and
are admitted by network position. Register the following with your identity
provider (IdP) before installing. The repository guide's
[identity provider](https://github.com/Hermetiq/hermetiq-k8s#identity-provider)
step covers the IdP side.

| IdP object | Register | Used by |
|---|---|---|
| Web application, Authorization Code flow | Callback `https://dashboard.<domainBase>/oauth2/callback`, plus `https://grafana.<domainBase>/oauth2/callback` and `https://browser.<domainBase>/oauth2/callback` for the UIs you enable | Dashboard, Grafana, and Buildbarn Browser sign-in |
| Machine-to-machine client | Audience `https://bep.<domainBase>`, with the client authorized for it | Bazel's BEP token (`--bes_backend`) |
| MCP resource | Identifier `https://mcp.<domainBase>/mcp`, with Dynamic Client Registration | MCP clients such as Claude Code, Cursor, and Codex |

Microsoft Entra ID needs a different set of registrations and has no Dynamic
Client Registration; see the
[Microsoft Entra ID guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/entra-id.md).
For Okta, see the
[Okta guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/okta.md).

### OIDC provider

Set the issuer once and the chart wires it into every consumer:

```yaml
oidc:
  issuerUrl: https://<tenant>.auth0.com/
```

The value feeds `api.jwt.issuer`, `api.jwt.jwksUrl`, `publisher.jwks.issuer`,
`publisher.jwks.url`, and `dashboard.oauth2Proxy.oidcIssuerUrl`. The JWKS URL
defaults to `/.well-known/jwks.json` under the issuer; set `oidc.jwksUrl` if
your provider publishes its keys elsewhere. An issuer or URL set on an individual
component still wins. Select an explicit `publisher.jwks.source` to use independent
publisher keys, as described below. Use the exact issuer string that appears in your tokens,
including a trailing slash if there is one.

The issuer cannot supply the token audiences or the Buildbarn trust boundary.
[gRPC authentication](#grpc-authentication) and
[Completed Action Logger trust](#completed-action-logger-trust) cover those.

#### Cloudflare Access

For browser sign-in, create a [generic OIDC SaaS application in Cloudflare Access](https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/saas-apps/generic-oidc-saas/).
Use a confidential web client with authorization code, PKCE (`S256`) and
refresh tokens enabled. Set an Access policy for the people who may sign in.
Register the exact HTTPS callbacks for the UIs you expose, for example
`https://dashboard.example.com/oauth2/callback`,
`https://grafana.example.com/oauth2/callback` and
`https://browser.example.com/oauth2/callback`.

1. Copy [the Cloudflare values](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/hermetiq-values-cloudflare.yaml)
   and pass `-f hermetiq-values-cloudflare.yaml` after `-f hermetiq-values.yaml`.
   Copy `issuer` and `jwks_uri` from the application's discovery document
   to `oidc.issuerUrl` and `oidc.jwksUrl` respectively. Set
   `emailDomains` to the permitted email domains.
2. Put the web client ID, client secret and a generated cookie secret in
   [the shared OAuth Secret](#dashboard-sign-in). With a single issuer, leave
   `api.jwt.audience` empty so the API reads the web client ID from the Secret.
   With [JWT profiles](#browser-authorization-and-independent-jwt-profiles),
   use that ID as the browser audience and `sub` as the user ID.
3. The example clears the starter's sample group grants. Preserve any real
   grants on upgrades. If the ID token lacks groups, sign in once and use
   verified subjects from this issuer in the [administrator roster](#optional-helm-managed-administrator-roster).
   An email address alone doesn't identify an OIDC subject. Check [project access](#project-access-policy)
   separately for users who need to create personal keys.
4. For Bazel and CI, follow [API keys for builds](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/api-keys.md)
   on both charts. For optional [MCP](#mcp-authentication), check the client's
   registration and redirect requirements separately. A fixed public PKCE
   client also needs a compatible signed access token for the MCP audience.
   Keep MCP authentication enabled.

**Verify renewal.** The dashboard API checks the ID token. It can expire in
five minutes even when the access token lasts an hour. The example requests
`offline_access` and refreshes on the next request after four minutes. Adjust
the interval to your token lifetime. Start a fresh session, reload Build
History after the original ID token expires and verify that builds load
without a login prompt. If they don't, check for refresh-token issuance and
a new ID token on renewal. Extending the cookie alone won't help.
Sign out and check that the dashboard shows a sign-in button. This leaves
the Cloudflare session and other applications signed in.

### gRPC authentication

The API and the publisher run the same application process, `bep-nats`, and
that process verifies bearer tokens itself: for the gRPC API and the MCP
endpoint in the API Pods, and for BEP ingest in the publisher Pods. It is
configured through `GRPC_AUTH_*` environment variables; `JWKS_*` variables
are not recognized. The API Pods keep a `grpc-auth-proxy` sidecar for gRPC-web
framing and CORS; in single-issuer mode it still verifies JWTs against `JWT_*`
and rejects invalid tokens before forwarding, while in `api.jwt.profiles` mode
it runs in forward-only mode and delegates all verification to the core. The
core strips caller-supplied identity headers, including `X-Forwarded-User`,
before it authenticates.

`app.grpcAuthUserProvider` (default `jwks`) selects the verifier and is
required; the process refuses to start without it. There is no "off" setting:
selecting the provider is what turns verification on. For the API and for the
publisher, choose one configuration mode each.

1. Chart-managed, the default. Keep `api.jwt.enabled: true` and
   `publisher.jwks.enabled: true`. The issuer and JWKS URL derive from
   `oidc.issuerUrl`, and the audiences default as follows:

   | Workload | Audience value | Default |
   |---|---|---|
   | Publisher | `publisher.jwks.audience` | `https://bep.<hosts.domainBase>`, or `https://<hosts.bepGrpc>` when that host is overridden. Register it with the IdP and configure Bazel's BEP token to match. |
   | API | `api.jwt.audience` | The dashboard's oauth2-proxy client ID, read from the client Secret. The chart always adds the MCP resource URLs to it. |

   Group membership is read from the claim named by `api.jwt.groupsClaim` and
   `publisher.jwks.groupsClaim`, both `hermetiq/roles` by default. For example,
   `groupsClaim: hermetiq/roles` reads the array in `"hermetiq/roles":
   ["engineering"]`; it does not assign the engineering group any project role.
   Assign that group's permissions through the policy below.

2. Custom environment. Set the component's `enabled: false` and put a
   complete contract in `api.env` or `publisher.env`: exactly one non-empty
   `GRPC_AUTH_JWKS_URL`, `GRPC_AUTH_JWKS_FILE`, or `GRPC_AUTH_JWKS_INLINE`,
   plus non-empty `GRPC_AUTH_ISSUER` and `GRPC_AUTH_AUDIENCE`. The values may
   be literal scalars or Helm `tpl` expressions, which are the only forms the
   validation can inspect.

The chart validates both modes and refuses to render an incomplete
configuration. It also rejects those variables in `*.env` while the
chart-managed mode is on,
because that would produce duplicate or conflicting entries.
`GRPC_AUTH_USER_PROVIDER` is never set through `*.env`; use
`app.grpcAuthUserProvider`.

Buildbarn's completed-action calls carry no token. They are admitted only
through `publisher.trustedCalCidrs`; see
[Completed Action Logger trust](#completed-action-logger-trust).

### Independent publisher signing keys and rotation

`publisher.jwks.source` selects the publisher's public key source while leaving
dashboard/API OIDC configuration intact:

| Source | Required publisher value | Behavior |
|---|---|---|
| `auto` (default) | Any of the values below | Use the publisher URL, then the inherited OIDC URL, then the Secret or inline JSON. Helm notes identify local keys shadowed by the inherited URL. |
| `url` | `publisher.jwks.url` | Fetch only this URL; do not inherit the global OIDC URL. |
| `inline` | `publisher.jwks.json` | Render a Secret containing this public JWK set and mount it as a file. A keyset change rolls the publisher Pods. |
| `secret` | `publisher.jwks.existingSecret` | Mount this Secret, which must contain `jwks.json`, as a projected directory without `subPath`. |

Explicit modes require `publisher.jwks.enabled=true` and reject other nonempty
publisher key-source values. Global `oidc` values may remain set. In `auto`, a
local keyset shadowed by a URL is not trusted; select `inline` or `secret` to
use it. `enabled=false` still means the custom-environment configuration
mode above, not disabled token validation.

For CI signing its own RS256 JWTs while dashboard users log in through Okta:

```yaml
publisher:
  jwks:
    source: inline
    issuer: https://ci.example.com/hermetiq
    audience: hermetiq-bep
    # Use service only when this entire trusted profile represents machines.
    principalKind: service
    json: |
      {"keys":[{"kty":"RSA","use":"sig","alg":"RS256","kid":"ci-1","n":"REPLACE_WITH_PUBLIC_MODULUS","e":"AQAB"}]}
```

Keep the private signing key with the issuer. Match `iss`, `aud` and the JWT header's
`kid`; use a stable `sub` such as `buildkite-ci`. This configures BEP authentication;
configure Buildbarn's issuer/audience/keys separately for cache or execution traffic.

Both `publisher.jwks` and `api.jwt` expose `refreshInterval` (default `1h`),
`refreshRateLimit` (`5m`), `refreshTimeout` (`10s`) and `fileReloadInterval` (`10s`).
They render the corresponding `GRPC_AUTH_JWKS_*` durations. The verifier validates
positive durations and limits the file reload interval to ten seconds. URL-backed
verification also refreshes on an unknown `kid`, subject to the refresh rate limit.
Mounted file reload starts once Kubernetes projects the update; projection latency
is additional. Inline updates roll Pods; existing-Secret updates do not require a
chart upgrade.

With single-issuer authentication, `api.env` and `publisher.env` can also set
`GRPC_AUTH_PRINCIPAL_KIND` and the four `GRPC_AUTH_JWKS_*` refresh/reload
settings. Each explicit environment override takes precedence over the
corresponding `api.jwt` or `publisher.jwks` field and is rendered once.
Independent JWT profiles require these settings inside each profile instead.

Publish overlapping old/new keys before switching signing keys, then replace
credentials and retire the old key deliberately. Multi-key overlap requires JWTs
to carry `kid`. Removing a key invalidates new requests using it, including requests
with still-unexpired long-lived JWTs. A credential helper forwards the JWT and does
not perform key rotation itself.

`principalKind` defaults to `human` and can be `service` for a
machine-only credential profile. It renders `GRPC_AUTH_PRINCIPAL_KIND`; the verifier
does not assume a provider's optional `idtyp` claim is present. Explicit service
registrations in the project policy identify registered machines even when they
share a profile with humans.

### Project access policy

The chart enforces project authorization for the API and dashboard. Publisher
authorization is enabled by default (`ENFORCE_PUB_AUTHZ=true`): the publisher
requires `write:bep` permission for the selected project. By default, the API and
publisher share the `authorization` policy through `PROJECT_AUTHORIZATION_CONFIG`.
Configure grants and access defaults through the typed `authorization` values;
workload environment maps cannot replace that policy.

`authorization.defaultAccess` sets the baseline for authenticated humans across
**all projects**, including future projects. Service accounts still need explicit
project roles.

| Value | Access |
| --- | --- |
| `viewer` (default) | Read builds and the cache, and run remote execution. |
| `builder` | All Viewer permissions plus publishing builds, writing the cache, editing ConfigSets and issuing build credentials. |
| `none` | Access requires a separate grant. |

To let everyone who signs in create their own [API keys](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/api-keys.md)
in projects that allow keys, set both options in your installation values.

```yaml
authorization:
  defaultAccess: builder
apiKeys:
  enabled: true
```

The Builder default needs application images 1.3.1 or later, and the chart
refuses older API and publisher image tags. Keep publisher enforcement enabled
so project and credential scopes still apply. Builder grants no administrative
permissions. Assign `admin` separately for project administration.

If you only want to skip the publisher's permission checks, the following
override is available from chart `1.0.1`. It does not grant the Builder role
or allow users to create keys.

```yaml
publisher:
  env:
    ENFORCE_PUB_AUTHZ: "false"
```

Boolean `false` also works, as does
`--set publisher.env.ENFORCE_PUB_AUTHZ=false`. The chart emits exactly one entry.
Remove the override or set it to `"true"` to restore publisher enforcement.

With `false`, the publisher skips project-role and credential-scope permission
checks, so authenticated callers do not need a Builder grant to publish.
Authentication, JWT verification, and any signed project restrictions remain in
effect: a credential bound to one project still cannot publish to another.
Project authorization remains `enforced` in both the API and publisher, so
query/project RPCs and dashboard access retain their project checks. Turning
publisher enforcement back on requires appropriate project grants for publishing
callers.

**Publisher image compatibility:** the `v1.0.0` application rejects
`ENFORCE_PUB_AUTHZ=false` with an enforced policy at startup; the chart's
default images support it. The chart keeps the policy enforced rather than
switching the publisher to legacy authorization, which would also relax its
query/project RPCs.

For narrower access, keep Viewer as the baseline and grant Builder on a
specific project to an issuer-qualified group and a service account.

```yaml
authorization:
  defaultAccess: viewer
  groupBindings:
    - projectId: my-project
      issuer: https://idp.example.com/
      group: engineering
      roles: [builder]
  serviceAccounts:
    - issuer: https://ci.example.com/hermetiq
      subject: buildkite-ci
      projectRoles:
        my-project: [builder]
  instanceBindings:
    - namespace: my-buildbarn-namespace
      instancePrefix: my-instance
      projectId: my-project
```

The API and publisher cache access decisions for 30 seconds, so membership
changes and suspensions take effect within that window.

In the dashboard, **Users** shows direct project memberships in a table. Project
administrators can use **Manage** to change a member's role or remove their direct
membership, and **Add member** to assign a role to an existing principal.
**Project Settings → Access** contains group bindings, effective access details,
and the role-permission reference. Installation-managed grants remain in the
Helm `authorization` values. The default role and group grants do not create
direct memberships. Removing a direct membership leaves those grants in place.
Removing it, or lowering it to Viewer, deletes that person's API keys and other
build credentials for the project, even if they stay a Builder another way.

For personal API keys, Hermetiq checks the Builder default, direct roles and
SCIM-backed grants. A Builder role obtained only through JWT groups can publish
builds with an issuer-provided credential helper but cannot issue a key.

Use the project's actual saved managed namespace and instance mapping; an empty
`instancePrefix` is an explicit mapping choice, not an inferred default. Defining
these mappings does not automatically configure Buildbarn's listeners or trust.
With `api.mcpAuthDisabled=true`, MCP callers share its synthetic administrator
identity and cannot receive individual user revocation semantics.

### Application images

The API, publisher, schema bootstrap job, dashboard, and `grpc-auth-proxy`
enforce the policy together, so their images must come from the same
application release. The chart's default images are the `v1.3.0` release.

| Workload | Tag setting | Digest setting |
|---|---|---|
| API | `images.bepNats.apiTag` | `images.bepNats.apiDigest` |
| Publisher | `images.bepNats.pubTag` | `images.bepNats.pubDigest` |
| Subscribers | `images.bepNats.subTag` | `images.bepNats.subDigest` |
| Schema bootstrap and maintenance | `images.bepNats.bootstrapTag` | `images.bepNats.bootstrapDigest` |
| Dashboard and its init container | `images.dashboard.tag` | `images.dashboard.digest` |
| API auth proxy | `images.authProxy.tag` | `images.authProxy.digest` |

A nonempty digest takes precedence over the tag. When selecting another tag,
set its matching digest from that release or explicitly clear the digest with
`""`; changing only the tag keeps running the pinned image. JWT profile mode
needs an auth-proxy image that supports `GRPC_AUTH_PROXY_FORWARD_ONLY`, so
override the auth proxy together with the API and dashboard.

The chart refuses to render with images older than `v1.0.0`, which cannot
enforce the authorization policy or the browser flow. Custom tags and digests
are not recognised by that check; verify them against the same application
release before a staged rollout.

### External Auth0 credential helpers

An Auth0 helper using `grant_type: client_credentials` authenticates the
application named by the token's `sub`, commonly `<client-id>@clients`. It does
not inherit the user identity or installation-admin groups of the person who
created the application, owns its secret, or is signed in to the dashboard.
Browser email-domain admission does not apply to the BEP endpoint.

With the default publisher enforcement enabled, grant the helper's exact
verified `iss` and `sub` Builder access to each required project.
For a token with issuer `https://idp.example.com/` and subject
`example-build-client@clients`:

```yaml
authorization:
  serviceAccounts:
    - issuer: https://idp.example.com/
      subject: example-build-client@clients
      projectRoles:
        my-project: [builder]
```

Replace these example values with the token's issuer and subject and the project
selected by Bazel's `--bes_instance_name`. Preserve the issuer's trailing slash
and quote numeric project IDs as YAML keys, for example `"0": [builder]`.
Merge the entry with existing grants, then apply the values with
`helm upgrade` and wait for the API and publisher rollouts. This registers that application as a service
principal even when humans share the same JWT trust profile; changing the whole
profile to `principalKind: service` is unnecessary in that case.

Verify the helper sends its JWT in `Authorization: Bearer <token>` for the
BEP hostname, with the audience accepted by `publisher.jwks.audience`, then run
a build with the matching project selected. Auth0 token scopes alone do not
create a Hermetiq project grant.

For diagnosis, gRPC `Unauthenticated` (code 16) means authentication failed;
check the credential, signature, issuer, audience, and expiry. A verified token
that lacks `write:bep` receives `PermissionDenied` (code 7) when publisher
enforcement is enabled; check the exact
principal's project grants. Successful token exchange or browser admin access
does not by itself establish permission for the helper's application token.

### Browser authorization and independent JWT profiles

The chart requires the dashboard's backend-for-frontend (BFF): an nginx reverse
proxy that sends browser API requests through the dashboard's own origin and
authenticated session. Browser calls to `/grpc/` and `/api/v1/` reach the API
through this proxy; `/auth/me` reads the API's authoritative identity and access
decision. The BFF forwards the ID token provided by oauth2-proxy, so the IdP must
include the configured groups claim in that ID token when using group grants.
Putting groups only in an access token does not supply them to this browser flow.

The BFF carries credentials; it does not grant permissions. API authorization,
the BFF, and dashboard oauth2-proxy are required by this chart. Publisher
enforcement defaults to enabled and can be disabled independently through
`publisher.env.ENFORCE_PUB_AUTHZ`; see [Project access policy](#project-access-policy).
Shared cookies and `authorization.defaultAccess` remain configurable. In Gateway
mode the browser uses the existing dashboard `HTTPRoute`; no dashboard
`GRPCRoute` is added. Envoy must preserve gRPC-web through the HTTP/1.1 proxy
chain; see [Dashboard gRPC-web forwarding](#dashboard-grpc-web-forwarding).
HTTP 505 on `/grpc/` while `/auth/me` succeeds indicates the transport problem
described there, not evidence that an administrator lost their group grant.

Use API, publisher, dashboard, and auth-proxy images from one release, as
described in [Application images](#application-images).

Grafana uses its own oauth2-proxy with the shared login-admission settings, then
applies its own organization roles. It does not use Hermetiq project
authorization; see [Grafana SSO](#grafana-sso).

`api.jwt.profiles` and `publisher.jwks.profiles` optionally replace the
single-issuer settings. Each entry supplies `name`, `issuer`, `audiences`,
`principalKind: human|service` (omitted with `classification: entra`, which
also needs `userIdClaim: oid`), `credentialUse: browser|build|mcp`, and exactly
one of `jwksUrl`, `jwksInline` (JSON string), or `existingSecret` with optional
`existingSecretKey` (default `jwks.json`). Optional `userIdClaim`, `userIdPrefix`,
`groupsClaim`, `nameClaim`, `allowedAlgs` and refresh durations apply independently. Preserve
existing IDs; reserve separate nonempty prefixes for distinct issuers. Project
and groups claims are optional for CI credentials; current project grants still
control authorization. The API sidecar delegates verification to the core in
profile mode and strips asserted identity/XFCC. Secret directory mounts permit
key rotation; inline keys require a rollout. See
[`custom-values/hermetiq-values-entra.yaml`](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/hermetiq-values-entra.yaml)
for a worked profile example.

### Optional SCIM provisioning

SCIM is disabled by default. Configure provisioning only on the API workload.
Setting a SCIM user `active: false`, or deleting it, suspends that person in
every project:

```yaml
api:
  scim:
    enabled: true
    issuer: https://idp.example.com/
    userIdPrefix: "" # Must match this issuer's verified JWT identity mapping.
    existingSecret: hermetiq-scim
    existingSecretKey: token
    rolloutVersion: "1"
    groups:
      - {id: engineering, displayName: Engineering}
authorization:
  groupBindings:
    - projectId: my-project
      issuer: https://idp.example.com/
      group: engineering
      source: scim
      roles: [builder]
```

Create `hermetiq-scim` separately in the release namespace with a `token` key
containing a random provisioning credential (32–4096 non-whitespace bytes).
The chart mounts the Secret read-only into the API container and, when enabled,
the [administrator roster Job](#optional-helm-managed-administrator-roster).
The token is never placed in values, policy JSON, environment variables, or
publisher/subscriber pods.
Point the IdP at `https://<API host>/api/v1/scim/v2`, using that bearer token.
The SCIM `userName` must equal the issuer's stable JWT subject (or configured stable
ID claim), never an email alias; `userIdPrefix` must match the JWT trust profile.
Only the configured immutable group IDs are accepted. Each principal is limited to 128 SCIM group IDs and 6 KiB of serialized group IDs; an oversized mutation fails atomically with HTTP 413. `source: scim` bindings use
current directory membership, while JWT bindings continue to use signed claims.
Removing a group grant leaves the role provided by `authorization.defaultAccess` in place.

The API reads its provisioning token at startup. To rotate it, update the Secret,
change the nonsecret `api.scim.rolloutVersion` marker, complete the API rollout,
and update the IdP's provisioning credential. Plan for provisioning retries during
that transition. Normal user JWT/JWKS rotation is independent of this token.

### Completed Action Logger trust

Buildbarn workers stream completed actions to `bep-nats-pub:50091` directly.
This is the Completed Action Logger (CAL). The workers present no user
credential, so network position is the only thing that can admit them.
`publisher.trustedCalCidrs` is a comma-separated list of CIDRs (bare IPs are
allowed) whose peers may call it. The chart renders it as
`GRPC_AUTH_TRUSTED_CAL_CIDRS` on the publisher only.

> **Warning:** Leaving `publisher.trustedCalCidrs` empty disables CAL ingest.
> The exemption fails closed: with no trusted peers, every CAL call is
> rejected with `UNAUTHENTICATED` and remote-execution action telemetry
> silently stops arriving. The chart cannot guess a safe default, so the value
> ships empty.

Set it to the cluster's pod CIDR, or to the narrower range the Buildbarn
workers run in:

```yaml
publisher:
  trustedCalCidrs: "10.244.0.0/16"
```

The chart publishes no external route for completed-action calls: Buildbarn
reaches the publisher Service inside the cluster.

`GRPC_AUTH_TRUSTED_XFCC_CIDRS`, which would let peers assert
`x-forwarded-client-cert`, is deliberately never set. Nothing in this chart
terminates mTLS in front of the publisher, so client-certificate identities
stay fail-closed.

### MCP authentication

The MCP server runs in the API Deployment and uses the same verifier as the
gRPC API. With `oidc.issuerUrl` set and `api.jwt.enabled: true`, the chart
derives the protected MCP resource URLs from the MCP host. Clients connect to
`https://mcp.<domainBase>/mcp` and need a token issued for that exact
resource.

Leave `api.mcpResourceUrl` unset unless the public MCP origin differs from
`https://mcp.<domainBase>`. It is the origin only; the chart refuses a value
with a path. The related values are `api.mcpAuthorizationServer`,
`api.mcpAuthorizationServerMetadataUrl` (where well-known authorization-server
probes on the MCP host are redirected), `api.mcpScopesSupported` (the scopes
advertised in the protected-resource metadata and 401 challenges),
`api.mcpAuthDisabled`, and `api.mcpExposeUserIdentities`.

`api.credentialHelper.entra` makes the dashboard's Quickstart hand out a
credential helper that signs developers in with Microsoft Entra ID.
`dashboard.oauth2Proxy.codeChallengeMethod: S256` turns on PKCE for dashboard
sign-in. JWT profiles accept `credentialUse: mcp` and, for Entra
access tokens, `classification: entra` with `delegatedScope` and
`applicationRole`; see the
[Microsoft Entra ID guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/entra-id.md).

The
[MCP authentication guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/mcp-authentication.md)
covers those values, the audience rules, Dynamic Client Registration, and the
identity settings. The
[Auth0 runbook](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/mcp-auth0-runbook.md)
is a worked IdP example.

### API keys for builds

`apiKeys.enabled: true` lets projects use Hermetiq API keys for build events,
the remote cache and remote execution alongside your identity provider's tokens.
It is off by default. It also adds service accounts to each project's **Users**
page and opens port 50093 on `grpc-api` inside the cluster, where Buildbarn asks
about a key. See [API keys](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/api-keys.md)
for the matching Buildbarn settings and supported helpers.

With the updated dashboard and API images, eligible Builders and project
admins can create personal keys in **Step 1: Download API Key** of Quickstart
when the project allows keys. Copy each key before closing the dialog. Only
project admins see **Install the credential helper** in the API key setup.
They can download the secret-free script once for the repository. Create
service account keys for CI on **Users**. On 1.3.0, use **Users** for
personal keys too.

### Admin access

Installation administrators manage access across Hermetiq. With the default
single-issuer configuration and no `authorization.administratorGroups` override,
the verified `hermetiq-admin` group grants this access. The starter values set
an explicit `administratorGroups` entry, so replace its example group with
yours. For example, the browser's
verified ID token would include:

```json
{
  "iss": "https://idp.example.com/",
  "hermetiq/roles": ["hermetiq-admin"]
}
```

Here `api.jwt.groupsClaim: hermetiq/roles` selects the claim, while
`publisher.hermetiqAdminGroup: hermetiq-admin` selects the administrator group
for both the API and publisher. These are the chart defaults. The token must
also satisfy the configured issuer, audience, signature, and lifetime checks.

To explicitly restrict administrator trust to an issuer and group, configure:

```yaml
authorization:
  administratorGroups:
    - issuer: https://idp.example.com/
      group: hermetiq-admin
      source: jwt
```

The issuer and group must match verified token claims. `api.jwt.groupsClaim` and
`publisher.jwks.groupsClaim` default to `hermetiq/roles`; independent JWT profiles
set their own `groupsClaim`. Use `source: scim` for an authoritative provisioned
group when SCIM is enabled. Explicit `administratorGroups` replace the default
verified admin-group trust. When omitted, the verified admin group remains
available (`publisher.hermetiqAdminGroup`, default `hermetiq-admin` for the
single-issuer configuration).

`app.adminEmails` has no effect on installation administration; grant it
through a trusted group as above. Direct project Admin memberships grant
administration of those projects, not installation-wide administration.

### Optional Helm-managed administrator roster

`bootstrap.administratorRoster` is disabled by default. Enable it when you want
to keep a small, explicit list of installation administrators in Helm values,
without adding group claims to their login tokens. It uses the existing SCIM
API to manage one dedicated group; ordinary JWT verification and the
issuer-qualified administrator policy still decide access.

Use stable JWT subjects, quoted as strings even when they contain only digits.
Do not use email addresses or prepend the internal user ID prefix. Set the
SCIM issuer and `userIdPrefix` to the same values used by that issuer's verified
JWT identity mapping. The group must appear in `api.scim.groups` and in an
explicit `authorization.administratorGroups` entry with `source: scim`:

```yaml
bootstrap:
  administratorRoster:
    enabled: true
    groupId: hermetiq-helm-admin
    subjects:
      - "109876543210987654321"
      - "101234567890123456789"
    timeoutSeconds: 240

api:
  scim:
    enabled: true
    issuer: https://idp.example.com/
    userIdPrefix: "" # Match the verified JWT identity mapping.
    existingSecret: hermetiq-scim
    existingSecretKey: token
    groups:
      - id: hermetiq-helm-admin
        displayName: Helm administrators

authorization:
  administratorGroups:
    - issuer: https://idp.example.com/
      group: hermetiq-helm-admin
      source: scim
```

Merge these blocks into your full values file, preserving existing SCIM groups
and any other explicit administrator groups. An explicit administrator group
list replaces the chart's default JWT administrator-group trust; include that
JWT grant too if you intend to retain it. Pre-create the provisioning Secret as
described in [Optional SCIM provisioning](#optional-scim-provisioning). The
roster Job mounts that same Secret; its token does not belong in Helm values.

| Value under `bootstrap.administratorRoster` | Default | Purpose |
|---|---|---|
| `enabled` | `false` | Reconcile the dedicated administrator group during Helm install, upgrade and rollback |
| `groupId` | `hermetiq-helm-admin` | Dedicated, allowlisted SCIM group trusted by the administrator policy |
| `subjects` | `[]` | Exact desired member list, using quoted stable JWT subjects; an empty list removes all members from this group |
| `timeoutSeconds` | `240` | Total deadline for waiting for the API rollout and reconciling the roster |
| `image.repository`, `image.tag` | `python`, `3.13-slim-bookworm` | Python runtime for the hook; use the chart-pinned digest or mirror it to your registry |
| `image.digest` | chart-pinned sha256 | Immutable runtime image; a nonempty digest takes precedence over the tag |
| `image.pullPolicy` | `IfNotPresent` | Image pull policy |
| `resources` | 50m CPU / 64Mi memory requested; 250m CPU / 128Mi limited | Hook container resources |
| `nodeSelector`, `tolerations` | `null` | Optional scheduling overrides; otherwise inherit the chart's scheduling settings |

The chart runs `<release>-admin-roster` as a `post-install`, `post-upgrade`
and `post-rollback` hook. It waits for the complete API Deployment rollout,
including the expected SCIM and authorization configuration, ensures the
desired users exist through SCIM, then replaces the dedicated group's
membership with the exact roster. Its Kubernetes permissions allow only
`get` on that named Deployment, with no Secret-read permission. The token is
provided by the mounted Secret.

SCIM requests go to `http://grpc-api.<namespace>.svc/api/v1/scim/v2`.
There is no external endpoint override.
With `networkPolicy.enabled`, the chart permits the same release's roster Pod
to reach API port 8008. Custom egress policies must also permit DNS, the
Kubernetes API and that internal API Service. Set Helm's timeout to cover
rollout and roster work; `timeoutSeconds` bounds both within the hook, and
does not extend Helm's timeout. The Job's hard deadline adds 30 seconds to
that limit.

The Job leaves existing user records unchanged. An inactive desired user fails
the run instead of being reactivated. A subject absent from SCIM is created;
under the existing SCIM API, this can reprovision a previously deleted user
with the same issuer and subject. Removing someone from the roster only
removes this group's membership: it does not delete or suspend the user, or
revoke access granted by another administrator group.

Use the dedicated group only for this roster. An external directory sync or
another writer would compete with Helm's exact membership replacement. There
is no scheduled sync: changes take effect when the Helm hook runs. To retire
the feature, apply `subjects: []` while it is still enabled, then disable it
on a later upgrade. Disabling it alone leaves stored memberships intact.

A rollback reconciles the target revision's roster only when that revision
has the feature enabled. Rolling back to an older or disabled revision does
not undo already stored group membership. The completed hook Job remains
available until the next hook run. For release `hmq` in namespace `hermetiq`,
inspect its result with `kubectl -n hermetiq logs job/hmq-admin-roster`.
For a Google Workspace deployment,
see [Assessing a Google Workspace administrator roster](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/google-workspace-admin-roster.md).

### Dashboard sign-in

The dashboard runs behind an oauth2-proxy sidecar
(`dashboard.oauth2Proxy.enabled`, which must stay `true`). It reads its client
credentials from the Secret named by
`dashboard.oauth2Proxy.client.existingSecret`:

```yaml
dashboard:
  oauth2Proxy:
    client:
      existingSecret: oauth2-proxy-client
```

The Secret's keys must be `OAUTH2_PROXY_CLIENT_ID`,
`OAUTH2_PROXY_CLIENT_SECRET`, and `OAUTH2_PROXY_COOKIE_SECRET`; see
[Secrets](#secrets). `client.clientId`, `client.clientSecret`, and
`client.cookieSecret` are the inline alternative.

The chart renders the provider and session settings into a reusable ConfigMap,
`oauth2-proxy-config-web-ui`. Values specific to one deployment, such as
`OAUTH2_PROXY_REDIRECT_URL` and `OAUTH2_PROXY_UPSTREAMS`, are set on the
dashboard sidecar itself, so the Grafana proxy can reuse the ConfigMap and the
Secret and share one sign-in session.

| Value under `dashboard.oauth2Proxy` | Default | Purpose |
|---|---|---|
| `scope` | `openid email profile offline_access` | Scopes requested from the IdP |
| `emailDomains` | `[]` (required) | Email domains permitted to sign in to all proxies sharing the ConfigMap. `['*']` requires nonempty `allowedGroups`. |
| `allowedGroups` | `[]` | Additional admission restriction: membership in at least one listed IdP group is required. Does not grant application roles. |
| `oidcGroupsClaim` | empty | Claim oauth2-proxy reads groups from; falls back to `api.jwt.groupsClaim`, then `groups`. Set it explicitly with multiple JWT profiles. |
| `whitelistDomains` | `[]` | Extra domains allowed as redirect targets (`OAUTH2_PROXY_WHITELIST_DOMAINS`). `.<hosts.domainBase>` is added automatically, so redirects to the dashboard, Browser, and Grafana work without configuration. |
| `backendLogoutUrl` | empty | IdP logout URL to chain after oauth2-proxy clears its cookie |
| `cookieExpire`, `cookieRefresh` | oauth2-proxy defaults | Cookie lifetime and refresh interval. For silent renewal, request a refresh token and refresh before either the ID token or access token expires. The provider must renew the dashboard's ID token. |
| `cookieDomains` | `[]` | Share a session across subdomains, for example `[".example.com"]` |
| `env` | `{}` | Any other oauth2-proxy variable |

Configure admission explicitly. For one organization, set
`dashboard.oauth2Proxy.emailDomains: [example.com]` to your permitted email
domains. For an identity provider serving multiple organizations, use an
explicit group gate:

```yaml
dashboard:
  oauth2Proxy:
    emailDomains: ["*"]
    allowedGroups: [hermetiq-users]
    oidcGroupsClaim: hermetiq/roles
```

With both domain and group restrictions, users must satisfy both. The settings
are shared by the dashboard and Grafana; overriding
`OAUTH2_PROXY_EMAIL_DOMAINS`, `OAUTH2_PROXY_ALLOWED_GROUPS` or
`OAUTH2_PROXY_OIDC_GROUPS_CLAIM` in a workload's `env` is rejected; set them
through these shared values. Keep email verification enabled. Hermetiq
project roles and installation administrator groups remain separate from this
sign-in gate, as do Grafana roles.

Manage account registration at the identity provider. For Auth0 database
connections, configure whether signup is allowed on the connection; this chart
does not change tenant or connection settings. Directory-managed identities or
an intentionally shared tenant may need registration enabled, with admission
restricted by verified email domains or groups as above.

Without `dashboard.oauth2Proxy.backendLogoutUrl`, signing out clears only the
local cookie and the still-active IdP session silently signs the user back in.
This example, for Auth0, also sets explicit session lifetimes and a distinct
cookie name, which keeps sessions apart when another oauth2-proxy shares the
parent domain:

```yaml
dashboard:
  oauth2Proxy:
    cookieRefresh: 23h
    cookieExpire: 24h
    whitelistDomains:
      - <tenant>.auth0.com
    backendLogoutUrl: https://<tenant>.auth0.com/v2/logout?client_id=<client-id>&returnTo=https://dashboard.<domainBase>
    env:
      OAUTH2_PROXY_COOKIE_NAME: __Host-hermetiq
```

Add the `returnTo` host to Auth0's "Allowed Logout URLs" application setting
first. Because the Grafana proxy reuses the ConfigMap, logout chains
through the same IdP for both UIs. A `__Host-` cookie name cannot be combined
with `cookieDomains`.

### Grafana SSO

By default the chart puts an oauth2-proxy in front of Grafana.
`grafana.oauth2Proxy.enabled: true` renders a standalone
`grafana-oauth2-proxy` Deployment and Service and points the Grafana route at
that proxy. It reuses `oauth2-proxy-config-web-ui` and the
`oauth2-proxy-client` Secret, so it shares the dashboard session. The chart
renders the shared ConfigMap whenever the Grafana proxy uses it.

The proxy and the route render only while `gateway.routes.grafanaEnabled` is
`true`, which is the default. The proxy forwards to the Grafana Service named
by `gateway.routes.grafanaService` (default `vm-grafana`) on
`gateway.routes.grafanaServicePort`. The starter VictoriaMetrics values set
`grafana.fullnameOverride: vm-grafana` to match; change both together if you
rename the Grafana release.

If no Grafana runs beside this release, set
`gateway.routes.grafanaEnabled: false` to drop both the route and the proxy.
To expose Grafana without the proxy, set `grafana.oauth2Proxy.enabled: false`;
the route then targets the Grafana Service directly. First configure Grafana
to authenticate callers itself and adjust its backend policy; a direct route
must not trust caller-supplied authentication headers.

Register `https://grafana.<domainBase>/oauth2/callback` with the IdP, and
configure Grafana to trust the proxy headers in the VictoriaMetrics values:

```yaml
grafana:
  grafana.ini:
    users:
      allow_sign_up: false
      auto_assign_org: true
      auto_assign_org_role: Viewer
    auth.proxy:
      enabled: true
      header_name: X-Forwarded-User
      header_property: username
      headers: "Email:X-Forwarded-Email Groups:X-Forwarded-Groups"
      auto_sign_up: true
      enable_login_token: true
```

These settings belong to the **VictoriaMetrics/Grafana release**, not the
Hermetiq release. Apply them by upgrading that release with its complete values
and waiting for Grafana's rollout; upgrading Hermetiq alone does not change
Grafana's configuration. Before rolling Grafana, verify that its database uses
persistent storage or an external database. Restarting a pod whose database is
on `emptyDir` discards its users, role assignments, and locally saved dashboards;
preserve that data before applying configuration changes.

The [starter VictoriaMetrics values](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/victoriametrics-values.yaml)
also create a Grafana backend NetworkPolicy through the Grafana chart's
`extraObjects`. It permits only the same-namespace Hermetiq Grafana proxy and
the VictoriaMetrics agent belonging to that metrics release. The metrics agent
is also trusted: Grafana serves `/metrics` on the same port as header-based
authentication, and a NetworkPolicy cannot restrict URL paths. Keep permission
to create or relabel pods in that namespace limited to trusted operators.

Use a CNI that enforces NetworkPolicy and check that other policies do not
grant broader access to the Grafana pod. A ClusterIP Service alone does not
isolate Grafana, and Hermetiq's `networkPolicy.enabled` protects its proxy, not
this external backend. If the proxy or metrics agent runs in another namespace,
adjust the policy selectors deliberately. `auth.proxy.whitelist` can provide
additional protection when proxy source addresses are stable; a whole-cluster
pod CIDR does not distinguish the proxy from other pods.

`users.auto_assign_org_role: Viewer` applies to newly created users; it does not
demote existing administrators. Review existing Grafana memberships separately.
Passing `X-Forwarded-Groups` does not map groups to Grafana Admin, and Hermetiq's
API administrator group does not grant Grafana privileges. Manage Grafana roles
explicitly or configure a supported role mapping in Grafana's identity provider
integration. See [Grafana's auth proxy configuration](https://grafana.com/docs/grafana/latest/setup-grafana/configure-access/configure-authentication/auth-proxy/).

## Workload sizing, scheduling, and availability

**Values:** `api`, `publisher`, `subscriber`, `dashboard`, `autoscaling`,
`k8sNodeScheduling`. The starter reduces API and publisher replicas and
requests for a small install.

### Replicas and resources

The starter sizes the API and the publisher for a small install:

```yaml
api:
  replicas: 2
  resources:
    api:
      requests:
        cpu: 500m
        memory: 1000Mi
publisher:
  replicas: 2
  resources:
    requests:
      cpu: 600m
      memory: 1200Mi
```

| Workload | Values | Replicas | Requests (CPU, memory) | Limits |
|---|---|---|---|---|
| API | `api.replicas`, `api.resources.api` | 4; starter 2 | 1500m, 2000Mi; starter 500m, 1000Mi | 1900m, 4000Mi |
| Publisher | `publisher.replicas`, `publisher.resources` | 4; starter 2 | 1500m, 2000Mi; starter 600m, 1200Mi | 1900m, 4000Mi |
| Subscriber | `subscriber.replicas`, `subscriber.resources` | 1 per partition | 500m, 900Mi | 1000m, 1900Mi |
| Dashboard | `dashboard.replicas`, `dashboard.resources` | 1 | 250m, 512Mi | 1000m, 1024Mi |

The figures are chart defaults; the starter overrides only where noted.
`api.resources` is keyed by container (`api`, `authProxy`), while the other
`resources` blocks are flat. Size requests and replica counts to your load.
Other settings to know:

- `autoscaling.publisher.enabled: true` adds a HorizontalPodAutoscaler for the
  publisher (defaults: 3 to 10 replicas, 80% CPU and memory targets). The
  publisher is the only workload with one.
- Keep `subscriber.replicas: 1`; see [Stream partitions](#stream-partitions).
- Every partition has its own subscriber, and their memory use rises together
  when many large builds finish at once. Set `subscriber.resources.requests.memory`
  near the peak you observe, not far below the limit, so that the Kubernetes
  scheduler reserves it; subscribers that all burst far above their requests
  can run a node out of memory.
- `api.downloadDirSizeLimit` (default `10Gi`) bounds the `emptyDir` where the
  API assembles a target's output files into an archive for download.
  Concurrent downloads share it, and exceeding it evicts the API Pod, so keep
  it above the largest expected target output.

[Large-scale deployments](#large-scale-deployments-and-high-throughput-ingest)
has sizing for high-volume installs.

### Node scheduling

`k8sNodeScheduling` sets the node selector and tolerations for every workload.
Its default pins all Pods to amd64 Linux nodes:

```yaml
k8sNodeScheduling:
  nodeSelector:
    kubernetes.io/arch: amd64
    kubernetes.io/os: linux
  tolerations: []
```

To run Hermetiq on a dedicated node pool, add the pool's label and
toleration:

```yaml
k8sNodeScheduling:
  nodeSelector:
    kubernetes.io/arch: amd64
    kubernetes.io/os: linux
    node-type: <pool-label>
  tolerations:
    - key: <taint-key>
      operator: Exists
      effect: NoSchedule
```

Set `nodeSelector` or `tolerations` under an individual workload to override
the top-level values. The workload keys are `api`, `publisher`, `subscriber`,
`dashboard`, `grafana.oauth2Proxy`, `bootstrap`, `partitionMaintenance`,
`progressesPartitionMaintenance`, and `targetTrendsRefresh`.

### Pod disruption budgets and anti-affinity

API and publisher Pods use preferred hostname anti-affinity
(`api.podAntiAffinity`, `publisher.podAntiAffinity`) and have
PodDisruptionBudgets with `maxUnavailable: 1` enabled by default
(`api.podDisruptionBudget`, `publisher.podDisruptionBudget`). Keep at least
two replicas while a budget is enabled.

The subscriber, dashboard, and Grafana proxy budgets
(`subscriber.podDisruptionBudget`, `dashboard.podDisruptionBudget`,
`grafana.oauth2Proxy.podDisruptionBudget`) are disabled by default, because
those workloads commonly start with one replica. Enable them only after
choosing a replica count and disruption policy that still permits node
drains.

Every rendered budget sets `unhealthyPodEvictionPolicy: AlwaysAllow`, so a
node drain can evict an unready Pod even when the healthy Pod budget is
exhausted. Healthy Pods still follow `maxUnavailable`.

### API gRPC response size

`api.grpc.maxSendMessageBytes` sets the API server's maximum serialized gRPC
response size in bytes. It defaults to `20971520` (20 MiB) and renders
`GRPC_MAX_SEND_MESSAGE_BYTES` in the API container. For example, to allow
responses up to 32 MiB:

```yaml
api:
  grpc:
    maxSendMessageBytes: 33554432
```

API and dashboard images 1.0.4 or later support this setting and bounded
Build History list responses. The dashboard labels truncated lists as previews
and retains the original pattern count. Older API images with a hardcoded
10 MiB limit ignore this setting; upgrade the API and dashboard together.

An API error such as `RESOURCE_EXHAUSTED: trying to send message larger than
max (... vs. 20971520)` comes from this application limit, including when
traffic uses kgateway. Route timeouts and request-body limits do not change
it. The chart's auth proxy independently caps messages at 64 MiB
(`67108864` bytes); keep this value at or below that limit for requests
through the proxy, and ensure any external gRPC client accepts the intended
response size. Larger limits increase memory needed for concurrent responses.

An explicit `api.env.GRPC_MAX_SEND_MESSAGE_BYTES` takes precedence over
`api.grpc.maxSendMessageBytes`.

### Additional environment variables

Use the workload `env` maps for application flags that are not modeled as
chart values: `api.env`, `api.authProxy.env`, `publisher.env`,
`publisher.authProxy.env`, `subscriber.env`, `dashboard.env`,
`dashboard.oauth2Proxy.env`, `dashboard.prepareDashboardHtml.env`,
`grafana.oauth2Proxy.env`, `assistant.promptRuntime.env`, `bootstrap.env`,
`partitionMaintenance.env`, `progressesPartitionMaintenance.env`, and
`targetTrendsRefresh.env`.

Do not set `INVOCATION_START_EVENT` in a workload map. Use
`app.invocationStartEvent`, which the chart puts in the shared environment so
that the publisher and subscribers cannot drift into different ingest modes.
The chart does not reject a workload-level entry, and one would override the
shared value for that workload only.

Values in these maps are rendered with Helm's `tpl`, so they may contain
template expressions.

## Dashboard

**Values:** `dashboard`. The starter sets the oauth2-proxy client Secret; see
[Dashboard sign-in](#dashboard-sign-in) for those values.

### Feature flags

The chart sets the dashboard's feature flags from the values that enable each
feature, so the UI and the backend cannot disagree:

| Feature | Chart setting | Default | Dashboard variable |
|---|---|---|---|
| [Barn Owl](#barn-owl-ai-assistant) | `assistant.enabled` | off | `REACT_APP_ENABLE_ASSISTANT` |
| [RBE Infrastructure](#rbe-infrastructure) | `rbe.enabled`, plus a project access policy | off | `REACT_APP_ENABLE_RBE_UI` |
| [Cost reporting](#cost-reporting) | `app.costReportTickerEnabled` | off | `REACT_APP_COST_INTEGRATION_ENABLED` |
| Kubernetes events ([VictoriaLogs](#victorialogs)) | `app.victoriaLogsEnabled` | off | `REACT_APP_ENABLE_VICTORIA_LOGS` |
| BB Config Editor | not available in this chart | always off | `REACT_APP_ENABLE_BB_CONFIG` |

Do not set these variables in `dashboard.env`; Helm rejects conflicting
entries. Other dashboard environment settings remain available through that
map.

A disabled integration makes no cost or event requests and hides its RBE
tabs, links, and allocation and pricing columns. The current Kubernetes
fleet, scheduler, Pod, and node snapshots and the core metrics remain
available without OpenCost or VictoriaLogs.

BB Config Editor's Git-backed bbconfig service and isolated Jsonnet evaluator
are not part of this chart, and enabling Barn Owl or RBE Infrastructure does
not install them.

The dashboard image reads these flags at runtime. An image older than the
chart's default does not honor them, so keep `images.dashboard` on the
application release that matches the chart.

### Quickstart customization

Quickstart builds the project's Bazel settings from the installation's hosts.
In the updated dashboard, Step 2 provides a Python metadata script and a
grouped `hermetiq.bazelrc` by default. Users can append the settings to
`.bazelrc` or choose build reporting only. See
[Bazel client settings](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bazel-client-settings.md#sample-bazelrc).

When a remote cache endpoint is configured, Step 2 includes it by default.
An empty `dashboard.remoteCacheUrl` derives `grpcs://bb.<hosts.domainBase>`
from the chart's domain. Set the URL explicitly when Buildbarn uses a
separate domain or an overridden frontend gRPC host.

```yaml
dashboard:
  remoteCacheUrl: grpcs://bb.example.com
```

Only Step 1 accepts static customization. When the project offers
[API keys](#api-keys-for-builds), the updated dashboard keeps these
instructions under **Organization setup** alongside **API key**. Otherwise
the custom instructions appear directly in Step 1. Anyone can read
`/quickstart-config/quickstart-config.json` without signing in, so keep
secrets out of this file. To have the chart manage the JSON, set
`dashboard.quickstartConfig.data`.

```yaml
dashboard:
  quickstartConfig:
    data:
      step1:
        title: Install Your Company Credential Helper
        bullets:
          - Obtain the credential helper script from your platform administrator.
          - - text: "Save it under "
            - code: "%workspace%/tools"
        downloads:
          helper: false
        actions:
          - label: Open Internal Helper Docs
            href: https://docs.example.com/hermetiq/credential-helper
        warning:
          title: Security Warning
          paragraphs:
            - Never commit a helper that contains secrets or any generated credentials.
```

Or mount a ConfigMap that you manage:

```yaml
dashboard:
  quickstartConfig:
    existingConfigMap: web-ui-quickstart-config
    configMapKey: quickstart-config.json
```

`existingConfigMap` and `data` are mutually exclusive. The dashboard ignores
unknown fields and never renders raw HTML from this file.

## ServiceAccount tokens and RBAC

**Values:** `serviceAccount`, `rbac`. The starter keeps
`rbac.mode: namespace`.

Workloads normally share the `bep-nats` ServiceAccount. The optional
administrator roster Job has its own account. [Worker replacement](#drain-and-replace-a-worker)
uses the existing API account unless you explicitly request a dedicated one.

### Token mounting

The ServiceAccount mounts a token by default
(`serviceAccount.automountServiceAccountToken: true`), and each workload's own
value, such as `api.automountServiceAccountToken`, overrides it:

| Workload | Default | Uses the Kubernetes API for |
|---|---|---|
| API, publisher | inherit the shared value | License identity and state; workload and worker-pool discovery |
| Subscribers | inherit the shared value | Lease-based coordination only |
| Dashboard, Grafana proxy, bootstrap Job, maintenance CronJobs | `false` | Nothing |

For a hardened installation, turn the shared default off and keep tokens only
where they are needed:

```yaml
serviceAccount:
  automountServiceAccountToken: false

api:
  automountServiceAccountToken: true
publisher:
  automountServiceAccountToken: true
```

Subscribers run without a token in that configuration. They need one only
when lease-based coordination is in use, which is the case for BEP
forwarding; add `subscriber.automountServiceAccountToken: true` then. For any
other workload, set its value to `true`, or to `null` to inherit the shared
setting, if an environment-specific integration such as a Vault agent sidecar
uses the Kubernetes API.

### RBAC rules

The chart defaults to `rbac.mode: namespace` and creates only Roles and
RoleBindings. Set `rbac.mode: cluster` only when the application's
permissions must come from a ClusterRole; licensing still uses the release
Namespace UID. Switching an existing release from `cluster` to `namespace`
removes its former ClusterRole, so that upgrade needs an installer allowed to
delete it.

Review each rule under `rbac.rules`. The runtime Role is bound only in the
release namespace. The optional
[worker replacement Role](#drain-and-replace-a-worker) is bound in the
Buildbarn namespace.

| Rule | Default | Grants | Needed for |
|---|---|---|---|
| (always) | on | `get` on the release Namespace | [License identity](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#license-identity-and-state) |
| `licenseState` | `true` | Read and update the `hermetiq-license-state` Secret; `create` on Secrets | Trial persistence and offline validation grace |
| `deployments` | `true` | `get`, `list` on Deployments and StatefulSets | Buildbarn diagnostics: installed components and worker images |
| `configMaps` | `true` | `get`, `list` on ConfigMaps | Buildbarn configuration context in MCP diagnostics |
| `pods` | `true` | `get`, `list` on Pods | Node placement for the storage diagnostics |
| `rbeWorkers` | `true` | `get`, `list` on `rbeworkers.bb.hermetiq.com` | Worker-pool tools and cost reporting |
| `leases` | `true` | `get`, `create`, `update` on Leases | Subscriber leader election, used only for BEP forwarding |
| `rbeFleet` | `false` | `get`, `list` on ReplicaSets, KEDA ScaledObjects, and HorizontalPodAutoscalers | [RBE Infrastructure](#rbe-infrastructure) fleet ownership and scaler state |
| `secrets` | `false` | `get` on Secrets in the namespace | Application-managed client certificates |
| `certManager` | `false` | Read and write cert-manager Certificates | Application-managed client certificates |

The discovery rules grant no Secret access or write permissions. Disabling `deployments` and `configMaps` leaves metrics
queries available but removes the installed-component inventory and Buildbarn
configuration context from MCP diagnostics. Tools that depend on a disabled
rule report it as unavailable or not permitted instead of failing. If
Buildbarn runs in another namespace, these grants do not reach it: grant the
`bep-nats` ServiceAccount equivalent reads there. With worker replacement
enabled, its Role gives the API the fleet reads there.

`certManager` and `secrets` control the application's optional
client-certificate management, not route TLS. If you enable them, set
`api.env.DEFAULT_CERT_NAMESPACE` to the release namespace (the application
otherwise defaults to `mtls-client-certs`) and `api.env.CLUSTER_ISSUER` to
the client-certificate issuer. Route Certificates created by Helm need none
of these grants.

Test RBAC and security overrides with a server-side dry run against the target
cluster's admission policies.

## External configuration ConfigMaps

**Values:** `nats.streamConfig`, `cacheTtl`, `promqlQueries`,
`assistant.policy`, `rbe.accessPolicy`, `dashboard.quickstartConfig`.

Several JSON configuration files can come from a ConfigMap that you own
outside the Helm release. The selected key is mounted at the same container
path as the packaged default, so the application sees no difference.

| Values prefix | Packaged default | Mount path | Read by |
|---|---|---|---|
| `nats.streamConfig` | `files/config/nats_streams.json` | `/config/nats-streams/nats_streams.json` | publisher, subscribers |
| `cacheTtl` | `files/config/cache_ttl.json` | `/config/cache-ttl/cache_ttl.json` | API |
| `promqlQueries` | `files/config/promql.json` | `/config/promql/promql.json` | API (MCP tools), subscribers with worker metrics enabled |
| `assistant.policy` | embedded in the application | `/etc/hermetiq/aichat/policy.json` | API |
| `rbe.accessPolicy` | none | `/etc/hermetiq/rbe-access/policy.json` | API |
| `dashboard.quickstartConfig` | dashboard defaults | `/usr/share/nginx/html/quickstart-config/quickstart-config.json` | dashboard |

Each takes `existingConfigMap` and `configMapKey`. Helm cannot read or hash
the data of an external ConfigMap, so it cannot tell when the content changes.
Set `rolloutChecksum` to a hash or version of the content and change it with
every edit; that is the signal that rolls the consuming Pods. Inline and
packaged configuration roll the Pods automatically.

The Quickstart ConfigMap has no `rolloutChecksum`. For
`dashboard.quickstartConfig.existingConfigMap`, change a `commonAnnotations`
value on the next upgrade to roll the dashboard Pod.

The sections on [stream configuration](#stream-configuration),
[PromQL queries](#promql-query-configuration),
[Barn Owl policy](#policy-and-budgets),
[RBE access policy](#rbe-infrastructure), and
[Quickstart customization](#quickstart-customization) describe each file.

### Cache TTL configuration

The API reads its cache TTL settings from `/config/cache-ttl/cache_ttl.json`.
By default the chart renders `files/config/cache_ttl.json` into the
`bep-cache-ttl-config` ConfigMap. To override it:

```yaml
cacheTtl:
  existingConfigMap: hermetiq-cache-ttl-config
  configMapKey: cache_ttl.json
  rolloutChecksum: "sha256-or-version-of-the-config"
```

## Progress log storage

Build stdout and stderr (BEP progress events) are stored in one of two places.
The choice is made per project in Project Settings, not by a chart value. To
keep it in git, declare the project's `artifactStorage` in a
[declared project settings](#declared-project-settings) file.

| Mode | Where the logs live | How long a completed build's logs stay readable |
|---|---|---|
| PostgreSQL, the default | The partitioned `public.progresses` table: hourly partitions, maintained by `progressesPartitionMaintenance` | `bootstrap.retentionDays`, 30 days by default |
| Cloud object storage | Compressed chunk objects in a Google Cloud Storage bucket, an Azure Blob container, or an [S3-compatible](#s3-compatible-storage) bucket | Whatever age your bucket lifecycle rule sets |

The default needs no configuration. To use object storage, enable *Store
compressed invocation logs in cloud object storage* on the project and set its
bucket or container there. Subscribers then write progress logs directly to
the bucket and skip PostgreSQL, which keeps `public.progresses` small on
high-volume installs. Use object storage for any install with more than a
light build volume, because in PostgreSQL logs are kept as long as the rest
of the build data.

Object storage has two requirements on the cluster side:

1. Bucket access for the subscriber and API Pods. Subscribers write the
   logs; the API Pods read them back and run the Project Settings
   connectivity test. Both use the shared chart ServiceAccount, so enabling
   [workload identity](#workload-identity) and granting that identity read
   and write access to the bucket is all the wiring needed. S3-compatible
   stores without workload identity use access keys from a Secret instead;
   see [S3-compatible storage](#s3-compatible-storage). Both sets of Pods
   also need network egress to the storage endpoint, which the PostgreSQL
   mode does not.
2. A lifecycle rule on the `progress/` prefix. Hermetiq never deletes these
   objects, so without a rule they accumulate indefinitely. Scope the rule to
   `<prefix>/progress/` in the bucket's own infrastructure code and choose the
   retention you want for build logs. Keep it scoped to that prefix so that it
   does not also expire trace profiles, which are stored under
   `<prefix>/<project>/<invocation>/`.

Retention is then the bucket's lifecycle age, not a database window. Once
objects expire, log requests for those completed builds return empty logs,
the same way they do after a `progresses` partition ages out.

Reads prefer object storage for these projects and fall back to `progresses`
rows for invocations that have no objects, so invocations from before the
setting was enabled stay readable. If the bucket is unreachable, subscribers
keep ingesting by writing progress rows to PostgreSQL instead of dropping
events. Watch `hermetiq_progress_chunk_flush_total{outcome="spilled"}` and
treat a sustained rate as a storage problem to fix.

### S3-compatible storage

**Values:** `artifactStorage.s3`.

The *S3-compatible* provider in Project Settings stores progress logs in AWS
S3 or any S3-compatible store, such as OCI Object Storage or MinIO. Besides
the bucket and prefix, each project sets:

- **Endpoint**: the store's base URL, for example
  `https://<namespace>.compat.objectstorage.<region>.oraclecloud.com`. Leave it
  empty for AWS.
- **Region**: the region requests are signed for, for example `eu-central-1`
  or `us-ashburn-1`. Empty uses the Pods' `AWS_REGION`.
- **Path-style addressing**: `endpoint/bucket` instead of `bucket.endpoint`.
  OCI, MinIO and most S3-compatible stores need it.

Credentials come from the Pods, never from Project Settings:

- On EKS, use IRSA or EKS Pod Identity (see [workload identity](#workload-identity)).
- For stores that only accept access keys, such as OCI Customer Secret Keys or
  MinIO, put the key pair in a Secret and name it here. The API, publisher and
  subscriber Pods then read `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`
  from it.

Create the Secret from files rather than literals, so the key stays out of
shell history. The files must not end with a newline: `--from-file` keeps it,
and the AWS SDK sends it as part of the key, so every request fails to sign.
Write the files with `printf '%s'`, or strip an existing one with
`tr -d '\r\n' < key > key.clean`.

```bash
kubectl -n hermetiq create secret generic hermetiq-s3-keys \
  --from-file=AWS_ACCESS_KEY_ID=./access-key-id \
  --from-file=AWS_SECRET_ACCESS_KEY=./secret-access-key
```

```yaml
artifactStorage:
  s3:
    existingSecret: hermetiq-s3-keys
    # Defaults; change them if the Secret uses other key names.
    accessKeyIdKey: AWS_ACCESS_KEY_ID
    secretAccessKeyKey: AWS_SECRET_ACCESS_KEY
    # Optional AWS_REGION for projects that leave the region empty.
    # EKS Pod Identity does not set one.
    region: eu-central-1
```

A variable already set in `api.env`, `publisher.env` or `subscriber.env`
takes precedence over these values. Don't set `AWS_SECRET_ACCESS_KEY` there:
those values are stored in plain text in the Pod spec and the Helm release.

Static keys take precedence over IRSA and EKS Pod Identity, so name a key
Secret only where no workload identity is meant to apply. The chart doesn't
watch the Secret: after rotating the keys, restart the API, publisher and
subscriber Deployments with the `rollout restart` command in
[workload identity](#workload-identity).

The identity or key needs `s3:ListBucket` on the bucket
(`arn:aws:s3:::<bucket>`) and `s3:GetObject` and `s3:PutObject` on its
objects (`arn:aws:s3:::<bucket>/<prefix>/*`, or `arn:aws:s3:::<bucket>/*`
with no prefix). Limit `s3:DeleteObject` to the Project Settings
[connectivity probe](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/eks.md#progress-logs-in-s3).
A bucket encrypted with a customer-managed KMS
key also needs `kms:GenerateDataKey` and `kms:Decrypt` on that key.

With an empty project prefix, the lifecycle rule's prefix is `progress/`, with
no leading slash.

Two limits apply to S3-compatible projects:

- Only progress logs are stored. Trace profiles are not kept, and change
  impact snapshots cannot be enabled.
- OCI does not offer lifecycle rules through its S3 API. Create the
  `<prefix>/progress/` expiry as an OCI Object Storage lifecycle policy.

### Retention and sizing

In PostgreSQL, `public.progresses` keeps logs for `bootstrap.retentionDays`
(30 days by default), the same as the rest of a build's data. Progress rows
are the highest-volume rows Hermetiq writes, so at that retention they are
usually most of the database's disk. A few days after go-live, check how big
the table is and what retention it has:

```sql
SELECT pg_size_pretty(sum(pg_total_relation_size(i.inhrelid)))
FROM pg_inherits i
WHERE i.inhparent = 'public.progresses'::regclass;

SELECT retention FROM public.part_config
WHERE parent_table = 'public.progresses';
```

On a busy install, move logs to object storage and set the lifecycle age you
want. To keep logs in PostgreSQL for less time than the rest of the build
data, set `progresses` in `bootstrap.retentionPerTable` and run `helm upgrade`:

```yaml
bootstrap:
  retentionPerTable:
    progresses: 2
```

The next `progresses-partition-maintenance` run drops the older partitions.
Raising the retention works the same way. Before you raise it, check database
size, I/O, WAL, autovacuum, and partition maintenance.

Three optional `subscriber.env` variables tune chunk sizing. Their defaults
suit typical CI volumes and rarely need changing:
`PROGRESS_BLOB_CHUNK_FLUSH_INTERVAL` (default `20s`, which is also the delay
before a running build's newest output appears in live log tailing),
`PROGRESS_BLOB_CHUNK_MAX_BYTES` (default `262144`), and
`PROGRESS_BLOB_CHUNK_MAX_EVENTS` (default `1000`).

## Cache-event analytics

Hermetiq shows which actions hit or missed the remote cache, and why they
missed. It reads this from the compact execution log that Bazel can upload with
each build, so it needs Hermetiq 1.3.0 or later and Bazel 7.4 or later. Add this
to `.bazelrc`:

```text
build --execution_log_compact_file=/tmp/execution_log.binpb.zst
```

- **Hermetiq must be able to read your remote cache,** because Bazel uploads the
  log there. It uses the same project CAS or ByteStream client as trace profiles.
- **Results appear after the build finishes,** on its Cache tab and in Cache
  Trends. A build without a log shows no cache hits or misses.
- **Choose which logs are read** with *Execution Log Analysis* on the Ingestion
  tab of Project Settings. By default Hermetiq reads every uploaded log. With
  *Opt-in per build* it reads only builds that also set
  `--build_metadata=HERMETIQ_EXEC_LOG=analyze`. *Off* reads none.

Cache views and the MCP cache tools are always on. `app.cacheEventsEnabled` was
removed, so delete it from your values.

Until Hermetiq 1.3.0, cache events came from the Buildbarn chart's
grpc-cache-proxy sidecar. Buildbarn chart 1.3.0 removed it; see
[Moving off grpc-cache-proxy](https://github.com/Hermetiq/hermetiq-k8s/blob/main/charts/buildbarn/README.md#moving-off-grpc-cache-proxy).

### Remove the old cache event streams

Hermetiq 1.2.1 and earlier create NATS streams for the sidecar's events. Each
`CACHE_EVENTS_<i>` reserves 128 MiB of JetStream memory until you delete it, even
if you never ran the sidecar. Once every publisher and subscriber Pod runs 1.3.0
or later, list them and delete each one:

```bash
NATS_BOX=$(kubectl -n hermetiq get pods \
  -l app.kubernetes.io/component=nats-box \
  -o jsonpath='{.items[0].metadata.name}')

kubectl -n hermetiq exec -it "$NATS_BOX" -- nats stream ls
kubectl -n hermetiq exec -it "$NATS_BOX" -- nats stream rm CACHE_EVENTS_0
kubectl -n hermetiq exec -it "$NATS_BOX" -- nats stream rm CACHE_DLQ_STREAM
kubectl -n hermetiq exec -it "$NATS_BOX" -- nats kv del cache_tracking_policy
```

Repeat the `CACHE_EVENTS_0` command for every `CACHE_EVENTS_<i>` in the list.
Keep the `CACHE_ENRICH_<i>` streams, which Hermetiq still uses. If you use your
own [stream configuration](#stream-configuration), you can remove its `cache`
block; Hermetiq ignores it.

## Per-action detail without remote execution

With remote execution, Buildbarn's workers report every action they run. A
build that uses only a remote cache, or none, reports only its failed actions
by default, so the build's action list and Barn Owl's action search return
failed actions only.

The project setting *Store Successful Actions from BEP*,
`storeSuccessfulActionsFromBepEnabled` in a
[declared settings file](#declared-project-settings), stores every action.
Despite its name, it controls two sources, and each needs Bazel flags:

| Source | Bazel flags | Each action row has |
|---|---|---|
| Trace profile | `--experimental_profile_include_target_label` and `--experimental_profile_include_primary_output`; `--noslim_profile` keeps short actions | The action's label, mnemonic, primary output and profile timing. Rows that only the profile reports are recorded as successful. |
| Build events | `--build_event_publish_all_actions` | Bazel's exit code, start and end time, and links to the primary output, stdout and stderr |

The profile route also needs a trace profile that Hermetiq can read, which
means a `bytestream://` profile in a cache the project's CAS or ByteStream
client reaches; see the
[Bazel client settings](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bazel-client-settings.md#features-and-what-they-need).
Bazel leaves the target label and primary output out of the profile unless
both flags are set, and without them the profile yields no action rows, even
with the setting on.

`--build_event_publish_all_actions` makes Bazel send one more build event for
every action, through the publisher and NATS. With the setting off, the
publisher drops the events for successful actions, so the flag alone stores
nothing. With both routes, build event rows get the profile's timing, and
actions that only the profile reports are added.

Either route adds about one row per action of every build to the `actions`
table, and the profile route also to `profile_action_metrics`. They are kept
as long as the rest of the build data. Downloading, parsing and storing a
profile share a two-minute limit, and storing every action adds database
writes to it. A profile too large for the profile memory budget falls back to
the usual bounded set of actions, and the subscriber logs a warning.

A change to the setting applies to new builds without a restart.

## RBE Infrastructure

**Values:** `rbe`, `rbac.rules.rbeFleet`. Commented out in the starter.

The RBE Infrastructure page shows a project's remote-execution fleet. It is
opt-in, separate from Barn Owl, and can run without paid assistant calls.
Enable it for explicit project IDs. The policy keys are Hermetiq project IDs,
not Kubernetes namespace names:

```yaml
rbe:
  enabled: true
  accessPolicy:
    projects:
      "0":
        enabled: true
        minimum_role: viewer
rbac:
  rules:
    rbeFleet: true
victoriaMetrics:
  metricsEnabled: true
  projectLabelEnabled: true
  projectLabel: namespace
```

The example uses the default `bootstrap.projectId: "0"`.

- `rbe.enabled` shows the page and requires a project access policy.
- `rbac.rules.rbeFleet` grants read access for fleet ownership and scaler
  state. It cannot bypass the access policy. Keep the default workload,
  Pod, ConfigMap and RbeWorker reads.
- With the page and fleet reads enabled, the chart also grants permission to
  [request a worker replacement](#drain-and-replace-a-worker) by default.
  Set `rbe.workerReplacement.enabled: false` for read-only fleet access.
- The `victoriaMetrics` settings supply namespace-scoped metrics; see
  [Metrics-backed infrastructure tools](#metrics-backed-infrastructure-tools).
  Unscoped metrics are reported as unavailable.

Every project still passes the server's access policy and role checks.
`minimum_role` accepts `viewer`, `builder`, or `admin`. Authenticated on-prem
readers without stored membership have viewer access. An administrator cannot
bypass a disabled project rule. The page and all live assistant and MCP
infrastructure reads share this policy.

The policy can instead come from an external ConfigMap, selected with
`rbe.accessPolicy.existingConfigMap`, `configMapKey`, and `rolloutChecksum`.
Its JSON is
`{"version":1,"projects":{"0":{"enabled":true,"minimum_role":"viewer"}}}`. Do
not also set inline `projects`. The policy can be mounted without the
assistant, and a change to a chart-managed policy rolls the API Pods
automatically.

Metrics and Kubernetes reads are scoped to the project's saved Buildbarn
namespace. A new install saves the release namespace
(`bootstrap.projectNamespace`); for a database that already has projects,
check the project settings. Missing grants are reported as unavailable or
not permitted. VictoriaLogs and OpenCost remain optional.

To verify, confirm that an allowed project shows RBE Infrastructure and its
fleet data, then that a disabled project or an insufficient role is denied.
With `assistant.enabled` as well, Barn Owl is available from the page and
from its worker-pool views.

### Drain and replace a worker

With the RBE page, fleet reads and a mounted API token, the chart grants
worker replacement access by default. The API keeps its existing Kubernetes
ServiceAccount and cloud identity. Configure the operator's
[scheduler connection and CRDs](../bb-worker-operator/README.md#drain-and-replace-a-worker)
and use compatible operator, API and Dashboard images. **Drain and replace
pod** appears for installation administrators with project write access
and full fleet access when the operator advertises support for the pool.

**Review the grant before upgrading.** A separate Role grants `get`, `list`
and `create` on `rbeworkerreplacements.bb.hermetiq.com` in
`bootstrap.projectNamespace` (the release namespace by default). Check that
this matches the project's saved Buildbarn namespace. For a different
namespace, the Role also grants fleet reads there. The chart renders the
Role independently of the operator's scheduler connection. Only the operator
needs scheduler credentials and pod eviction permission.

Any workload using the same ServiceAccount token, including publishers and
subscribers by default, can submit requests directly to Kubernetes without
going through RBE Ops. Choose the appropriate scope before upgrading.

- Leave `rbe.workerReplacement.enabled` unset or `null` for automatic grants.
  The chart skips them if required reads or the API token are disabled, or
  if the API uses the namespace's `default` account.
- Set `rbe.workerReplacement.enabled: false` to omit the Role and binding.
  Setting it to `true` validates the prerequisites explicitly.
- Set `rbe.workerReplacement.dedicatedServiceAccount: true` to isolate the
  grant on `<release>-rbe-api`. This switches the API account. First configure
  its EKS Pod Identity association or IRSA trust, GKE Workload Identity
  binding or Azure federated credential. The chart copies identity annotations
  and binds the runtime and license Roles. With `serviceAccount.create: false`,
  provision the account yourself. If a prerelease already runs the API as
  `<release>-rbe-api`, set this option to keep that identity on upgrade.

With `rbac.enabled: false`, manage the grants externally. Removing chart
permissions does not revoke external grants. The API checks its actual
Kubernetes permissions before offering replacement.

In RBE Ops, open a pool with a generated configuration, choose **Drain and
replace pod**, select a Ready pod and confirm. The operator stops new work,
waits for active actions to finish, evicts the pod and verifies the new
worker. Check progress in the Dashboard or with
`kubectl -n <worker-namespace> get rbeworkerreplacements`.

## Barn Owl AI assistant

**Values:** `assistant`. Commented out in the starter.

Barn Owl is Hermetiq's AI agent for investigating and optimizing Bazel and
Buildbarn builds. It is optional. Enabling it adds an Anthropic-backed
assistant to the API and a DSPy prompt-runtime sidecar to the API Pod, and
shows Barn Owl in the dashboard.

### Enable Barn Owl

The API and the runtime need outbound HTTPS access to Anthropic or to an
Anthropic-compatible gateway. Create the Secret that both will read, in the
release namespace, from a file that contains only the API key:

```bash
kubectl -n hermetiq create secret generic anthropic-api \
  --from-file=ANTHROPIC_API_KEY=/secure/path/anthropic-api-key
```

Then add this to your values file:

```yaml
assistant:
  enabled: true
  anthropic:
    model: claude-opus-5
    apiKey:
      existingSecret: anthropic-api
      existingSecretKey: ANTHROPIC_API_KEY
  streamTimeoutSeconds: 660
```

`assistant.enabled` (default `false`) controls both the dashboard's Barn Owl
entry and the backend and runtime configuration. Ordinary API chat and
runtime-backed prompts use the same Anthropic model and Secret. Credentials
stay in the API Pod; they are never sent to the browser. BB Config Editor is
not required for build, invocation, or RBE investigations.

The runtime sidecar listens on `127.0.0.1:50097` inside the API Pod and has no
Service or external route. It delegates tool execution to the API, which keeps
the caller's project authorization. Its defaults are:

- Resources: requests of 100m CPU and 400Mi memory, and limits of one CPU and
  1Gi. Change them under `assistant.promptRuntime.resources`. Additional
  scalar environment settings go under `assistant.promptRuntime.env`.
- Security: the chart's security context, with a writable `/tmp` for import
  caches.
- Probes: they execute `bbp health`, because a kubelet network probe cannot
  reach a loopback listener. The startup probe allows up to 10 minutes for
  initialization before restarting the sidecar, and readiness and liveness
  begin after it succeeds. Each probe allows 30 seconds for the health
  command, including its Python imports.

Keep the API Pod's termination grace at 90 seconds or more for its shutdown
drain; that is the default `app.terminationGracePeriodSeconds`.

### Anthropic-compatible gateways

To route both ordinary chat and runtime-backed prompts through an
Anthropic-compatible gateway, set the same base URL in both containers:

```yaml
api:
  env:
    ANTHROPIC_BASE_URL: https://gateway.example.com
assistant:
  promptRuntime:
    env:
      ANTHROPIC_BASE_URL: https://gateway.example.com
```

Use the gateway's base URL without a trailing slash. The gateway must support
the Anthropic Messages API, the configured models, streaming, and API-key
authentication. The Secret above is still required. Verify the gateway
against your configuration before relying on it.

### Policy and budgets

The assistant's embedded limits, pricing, and policy defaults stay in effect.
In particular, enforcement starts in `shadow` mode. To enforce budgets, supply
an overlay:

```yaml
assistant:
  policy:
    data:
      enforcement:
        mode: enforce
        clientOverrides: reject
```

Alternatively, use `assistant.policy.existingConfigMap` with
`configMapKey: policy.json` and a `rolloutChecksum`. Inline `data` and an
existing ConfigMap are mutually exclusive. A chart-managed policy change rolls
the API Pods automatically; for an external policy, change `rolloutChecksum`.

Barn Owl prices usage from the policy's `pricing` table. Each entry is keyed
`claude/direct/<model>` and gives rates in micro-US-dollars per million
tokens, so `3000000` is $3.00 per million. The embedded policy prices the
default `assistant.anthropic.model`. If you set another model, such as the
model name of an Anthropic-compatible gateway, add an entry for it:

```yaml
assistant:
  anthropic:
    model: my-gateway-model
  policy:
    data:
      pricing:
        claude/direct/my-gateway-model:
          inputMicroUSDPerMillion: 3000000
          outputMicroUSDPerMillion: 15000000
          cacheReadInputMicroUSDPerMillion: 300000
          cacheCreationInputMicroUSDPerMillion: 3750000
```

The input and output rates must be greater than zero. An entry replaces a
built-in entry with the same key, so give all four rates. Models that a
policy sets for an agent or a `modelRouting` tier need entries too.

A model without a price does not stop the API from starting. The API logs a
warning that names the key to add and records that model's usage at zero
cost, and the Barn Owl panel shows spend as not fully measured. The 24-hour
token limits still apply to that model, but the cost limit does not cap its
spend.

### Streaming timeout

`assistant.streamTimeoutSeconds` (default 660) allows the default ten-minute
turn deadline plus headroom. It applies to the API gRPC route for Envoy
Gateway, kgateway, Contour, and ingress-nginx, and to the API Service's GKE
backend policy. GKE shares that Service policy across the API ports, including
REST and MCP. Envoy Gateway and kgateway also apply it to the dashboard route
carrying same-origin browser gRPC-web streams. Publisher timeouts are unchanged.

Raise the streaming timeout whenever you raise the assistant's turn deadline,
and check the total response timeout of any external load balancer.

### JEV model routing

JEV can classify a freeform turn and select a model tier. It is optional and
disabled by default; the setup above needs only the Anthropic credential. The
API handles classification. The prompt runtime, the browser, the publisher,
and the subscribers never receive the JEV key.

Create the Secret in the release namespace:

```bash
kubectl -n hermetiq create secret generic jev-api-key \
  --from-file=JEV_API_KEY=/secure/path/jev-api-key
```

Add these settings alongside the Anthropic configuration. This example
observes routing decisions for RBE chat while keeping its usual model:

```yaml
assistant:
  jev:
    enabled: true
    baseUrl: https://api.typesafe.ai
    apiKey:
      existingSecret: jev-api-key
      existingSecretKey: JEV_API_KEY
    rolloutChecksum: "key-version-1"
  policy:
    data:
      agents:
        rbe:
          modelRouting:
            mode: shadow
            router: jev
            jevModel: jev-1.13.0
            timeout: 800ms
            minConfidence: 0.5
            fallbackTier: complex
            tiers:
              simple:
                model: claude-haiku-4-5
              complex:
                model: claude-opus-5
                effort: high
```

`assistant.enabled` and the Anthropic Secret must be configured as well. The
`assistant.jev` values supply only the credentials and the endpoint.
Classifier calls happen when the assistant policy contains an active
`modelRouting` block. Use `mode: enforce` to apply the selected tier, or
`shadow` to record
the classification while keeping the usual model. Routing can be configured
independently for the `rbe`, `invocation`, `project`, and `configset` agents.
The model tiers and pricing must be supported by the application version you
deploy.

The same routing policy can be supplied through
`assistant.policy.existingConfigMap` instead of inline `data`. A policy that
enables routing needs the JEV credential at API startup. No routing policy is
active unless you supply one.

Allow API egress to the configured JEV endpoint. Keep `baseUrl` at the API
root; the client appends `/v1/systemone`. Classification receives the redacted
latest user message. It does not receive conversation history, server
instructions, tool results, or injected page context. Selected catalog
prompts and DSPy program turns keep their existing execution path and bypass
JEV.

When routing is enforced, classifier errors, timeouts, low confidence, and an
open circuit all fall back to `fallbackTier`. Change
`assistant.jev.rolloutChecksum` after rotating the Secret so that the API Pods
restart with the new key. Changes to the Secret reference or the endpoint also
roll the API Pods, and inline policy changes use the assistant policy's own
checksum.

### Verify Barn Owl

After enabling it, check the rollout, the runtime, and both containers' logs:

```bash
kubectl -n hermetiq rollout status deployment/grpc-api
kubectl -n hermetiq exec deployment/grpc-api -c prompt-runtime -- bbp health
kubectl -n hermetiq logs deployment/grpc-api -c prompt-runtime --tail=100
kubectl -n hermetiq logs deployment/grpc-api -c api --tail=100
```

Then sign in to the dashboard, ask Barn Owl a build question, and run a
catalog prompt with real prerequisites. A healthy runtime proves process
connectivity; a completed model-backed turn verifies the credential and the
provider. If something fails:

- For a missing Secret, check its namespace and key.
- For image pull failures, check the release or mirror tag and the
  architecture.
- For turns cut off near five minutes, inspect the effective route timeout and
  any external load balancer's timeout.

To rotate the API key, update the Secret and restart the API Deployment so
that both containers read it again.

## Cost reporting

`app.costReportTickerEnabled` is the single switch for OpenCost-backed cost
reporting. The default, `false`, disables OpenCost reads and the API's cost
report ticker, and hides Cost Reporting, pricing cards, cost columns, and cost
datasets in the dashboard. Remote execution timing and action analytics stay
enabled. Set it to `true` only when the backend can reach the OpenCost API
named by `app.openCostUrl`, which is then required. The chart passes the same
value to both the API and the dashboard.

Worker-pool cost and behavior reporting also discovers the namespaced
`RbeWorker` objects (`bb.hermetiq.com/v1`) managed by bb-worker-operator,
through the `rbac.rules.rbeWorkers` grant. Like the other grants it covers
the release namespace only, and the API needs its ServiceAccount token to use
it; see [ServiceAccount tokens and RBAC](#serviceaccount-tokens-and-rbac).

## Large-scale deployments and high-throughput ingest

For high-concurrency Bazel and RBE environments (thousands of builds per day,
5 to 10 or more Buildbarn storage shards, and large worker fleets), size the
ingest path, NATS JetStream, and PostgreSQL across six areas before go-live.
To work out the numbers from your own workload, start with the
[sizing guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/sizing-guide.md).

1. **Progress logs.** By default, build stdout and stderr chunks are written
   as `BYTEA` rows into `public.progresses`. Under heavy CI concurrency,
   progress rows account for 80–90% of PostgreSQL write throughput, WAL
   volume, and disk I/O. Move them to object storage; see
   [Progress log storage](#progress-log-storage).

2. **Partition count.** Choose `app.streamPartitionCount` before production
   traffic starts; see [Stream partitions](#stream-partitions).

   | Deployment tier | Typical build volume | Buildbarn shards | `app.streamPartitionCount` |
   |---|---|---|---|
   | Starter or small | up to 500 builds/day | 1–3 | `4`, the starter value |
   | Medium production | 500–5,000 builds/day | 3–5 | `8`–`9`; the chart default is `9` |
   | Large scale (10 TiB+ RBE) | 5,000–25,000+ builds/day | 5–10 | `12`–`16` |

   Raise `subscriber.resources` to 1–2 CPU and 2Gi–4Gi of memory when enabling
   large batch coalescing.

3. **NATS memory and disk.** For 8–16 partitions, raise:

   - `container.resources` requests and limits to 2000m–4000m CPU and
     8Gi–16Gi of memory
   - `config.jetstream.fileStore.pvc.size` to 100Gi–250Gi on low-latency SSD
     (`premium-rwo` or `gp3`), so that NATS can buffer 30 minutes of BEP and
     CAL streams during PostgreSQL maintenance windows
   - `config.jetstream.memoryStore.maxSize` to `4Gi`, or `8Gi` at 16
     partitions, while the
     [old cache event streams](#remove-the-old-cache-event-streams) exist. Each
     reserves 128 MiB.

4. **PostgreSQL.**

   - Partitions. More than 30 analytics tables follow
     `bootstrap.partitionInterval`, so a `6 hour` interval creates about 130
     child partitions per day, or about 3,800 child tables over 30 days, which keeps active B-tree indexes compact in memory for
     high-write clusters. For retention windows of 60 to 90 days or more,
     either choose `bootstrap.partitionInterval: 12 hour` or `1 day` before
     the first install, or raise PostgreSQL's `max_locks_per_transaction` to
     256–512 or more. The interval cannot be changed through values later;
     see [Partition policy](#partition-policy).
   - Connections. Every `bep-nats-sub-<i>`, `bep-nats-pub`, and `grpc-api` Pod
     opens a PostgreSQL connection pool. With 12–16 subscribers, 4–10
     publishers, and 4–8 API Pods, total active connections exceed
     PostgreSQL's stock `max_connections = 100`. Configure `max_connections`
     of 300–500 or more.
   - Instance size. A 16 vCPU, 64 GiB instance with SSD storage and 10,000 or
     more write IOPS handles more than 500,000 builds a day when progress logs
     are in object storage.
   - Read replica. Optional, and you can add one later. Point
     `postgres.readReplica.host` at a replica so that dashboard Trends
     aggregations and MCP and Barn Owl analytical queries do not contend with
     subscriber batch inserts on the primary.

5. **Publisher and API.** Enable `autoscaling.publisher.enabled: true`, for
   example with `minReplicas: 4` and `maxReplicas: 12`, so that bursty CI BEP
   streams and Buildbarn worker CAL streams scale horizontally. Keep
   `api.downloadDirSizeLimit` above the largest concurrent target-output
   download; see [Replicas and resources](#replicas-and-resources).

6. **Cache.** Cache-event enrichment (`CACHE_ENRICH`) caches digest metadata in the Redis-compatible cache. For
   5–10 Buildbarn shards, raise DragonflyDB's memory in
   `dragonflydb-values.yaml` or the `Dragonfly` resource from `2000Mi` to
   4Gi–8Gi.

## Security hardening

**Values:** `security`, `dashboard.security`, `networkPolicy`. See also
[ServiceAccount tokens and RBAC](#serviceaccount-tokens-and-rbac) for token
and permission hardening.

### Pod and container security context

Every Pod and container sets the Pod Security Standards `restricted` fields
explicitly, which also covers the securityContext recommendations of the CIS
Kubernetes Benchmark v2.0.1:

- non-root UID and GID 65532
- `seccompProfile: RuntimeDefault`
- `allowPrivilegeEscalation: false` and `privileged: false`
- `readOnlyRootFilesystem: true`
- all capabilities dropped

Workloads that need writable paths get `emptyDir` volumes for them. Every Pod
this chart renders therefore satisfies
`pod-security.kubernetes.io/enforce: restricted`.

Subscribers default `subscriber.env.TMPDIR` to `/tmp/bep-tmp`, their writable
`emptyDir` with a `1Gi` size limit. This lets temporary-file creation work with
the read-only root filesystem. Override `subscriber.env.TMPDIR` only with
another writable directory.

> **Warning:** Buildbarn workloads need more. Worker pools that use FUSE build
> directories or Docker-in-Docker run `privileged` containers, and so does
> Buildbarn storage on `hostPath` block devices. If any of these share the
> Hermetiq namespace, label that namespace
> `pod-security.kubernetes.io/enforce: privileged`. Otherwise deploy Buildbarn
> and its workers in a separate namespace, referenced through
> `bootstrap.projectNamespace`, so that the Hermetiq namespace can enforce
> `restricted`. Then grant the `bep-nats` ServiceAccount the same reads in that
> namespace; see [RBAC rules](#rbac-rules). The Buildbarn and worker operator
> READMEs describe which configurations need which level.

On OpenShift, let the `restricted-v2` SCC assign IDs from the namespace range:

```yaml
security:
  pod:
    runAsUser: null
    runAsGroup: null
    fsGroup: null
dashboard:
  security:
    runAsUser: null
    runAsGroup: null
```

### Network policies

The chart renders no NetworkPolicy by default. `networkPolicy.enabled: true`
adds ingress-only policies that admit each component's Service target ports
and nothing else:

| Component | Ports admitted |
|---|---|
| `grpc-api` | `50081` (gRPC and gRPC-web), `8008` (REST and metrics), `5150` (MCP) |
| `bep-nats-pub` | `50091`, or `50081` when it runs behind a grpc-auth-proxy sidecar; `8008` (metrics) |
| `bep-nats-sub-*` | `8008` (metrics) |
| `web-ui` | `8888` behind oauth2-proxy, or the application port without it |
| `grafana-oauth2-proxy` | `8888` |
| Bootstrap and maintenance Jobs | none |

```yaml
networkPolicy:
  enabled: true
  ingressFrom:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: envoy-gateway-system
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: buildbarn
  metricsFrom:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: monitoring
```

An empty `ingressFrom` admits any source on those ports. When you restrict it,
include every caller:

- your ingress controller or Gateway, which reaches the API, publisher,
  dashboard, and Grafana proxy
- Buildbarn worker Pods, which send completed-action logs to the publisher's
  gRPC Service port, `50091`

`metricsFrom` restricts port `8008` on the publisher and subscribers; leave it
empty to admit any source. The API also serves its REST API on `8008`, so
there the port admits `ingressFrom` plus `metricsFrom`, and any source while
`ingressFrom` is empty.

For egress rules or other selectors, add policies through `extraObjects` or
alongside the release. Select Pods by `app.kubernetes.io/component`: `api`,
`publisher`, `subscriber`, `dashboard`, `grafana-auth-proxy`, `maintenance`,
`bootstrap`, or `admin-roster`.

Egress must reach:

- PostgreSQL, the Redis-compatible cache, NATS, and the OTLP collector
- your OIDC provider
- VictoriaMetrics (`victoriaMetrics.baseUrl`)
- the Kubernetes API server
- the license services: `license.saasUrl` and `https://api.keygen.sh`
- for the optional features you enable: object storage, Anthropic or your
  gateway, the JEV endpoint, VictoriaLogs, and OpenCost

[Outbound connections](#outbound-connections) lists every destination, the
data each one receives and the value that configures or turns it off.

### Outbound connections

Every install connects to the services it is configured with, wherever they
run:

| Destination | Called by | Data sent | Configured by |
|---|---|---|---|
| PostgreSQL | API, publisher, subscribers and the schema bootstrap Job | All build and project data | `postgres.host`, required |
| Redis-compatible cache | API, publisher and subscribers | Cached project lookups, invocations and query results, and Barn Owl rate limits | `redis.host`, required |
| NATS | Publisher and subscribers | Every build event, between ingest and storage | `nats.url`, required |
| OTLP collector | API, publisher and subscribers | Metrics and traces | `otel.endpoint`, required; usually an in-cluster collector |

The next table lists the connections that the chart's workloads and the
dashboard open to destinations outside the cluster on their own. The last
lists the destinations that exist only when you configure them. The licensing
calls honor `HTTPS_PROXY`.

| Destination | Called by, and when | Data sent | Turned off by |
|---|---|---|---|
| Trial issuance: `POST /api/v1/licenses/trial` on `license.saasUrl`, default `https://api.cloud-usc1.hermetiq.io` | API and publisher, on first start without a license key, retried from every 30 seconds up to every 15 minutes until a trial key is issued | `fingerprint`, a SHA-256 hash of the release Namespace's UID; `contactEmail`, from `license.contactEmail`; `fingerprintSource`, `self-namespace-uid`; `appVersion`; `chartVersion`; `kubeVersion`; and `namespace`, the release Namespace's name | A license key, `license.trial.enabled: false`, or `license.airGapped: true` |
| License validation: `https://api.keygen.sh` | API and publisher, about every 4 hours. Machine activation runs when the license has no machine for this installation. | Validation: the license key and the fingerprint. Activation: the fingerprint, platform `kubernetes`, and metadata `fpSource`, `namespace`, `appVersion`, `chartVersion` and `kubeVersion`, authenticated with the license key. | `license.airGapped: true`, with an offline license file |
| Barn Owl model: Anthropic's API, or the gateway in `ANTHROPIC_BASE_URL` | API and its prompt-runtime sidecar, on each Barn Owl turn | The conversation, Barn Owl's instructions, and the results of the tools it runs on the project's build data | `assistant.enabled: false`, the default |
| JEV model routing: `assistant.jev.baseUrl`, default `https://api.typesafe.ai` | API, once per Barn Owl turn while a routing policy that uses JEV is active | The redacted latest user message; see [JEV model routing](#jev-model-routing) | `assistant.jev.enabled: false`, the default, or no routing policy |
| GitHub: `https://api.github.com/users/<username>` | API, when a project administrator invites someone by GitHub username without an email address | The username, without credentials, to look up the user's public email address | No setting. Invite by email address to avoid it. |
| Slack's API | API and publisher, when `slack.botToken` is set | Notices about project invitations and project creation, with the names, IDs, email addresses or GitHub usernames, and project names involved | `slack.botToken` left empty, the default |
| Google Forms: `https://docs.google.com`, from the user's browser | Dashboard, only when a user submits the Feedback form or presses Report on an error | Feedback: the name typed, the feedback text and the signed-in user's email address. Report: the error message, the request URL and request data, and error details such as the gRPC status and stack trace. | No setting. The chart sets the form ID, and nothing is sent unless a user clicks. |

These destinations exist only when you configure them:

| Destination | Called by | Data sent | Configured by |
|---|---|---|---|
| OIDC provider | API, dashboard sign-in proxy and Grafana sign-in proxy | Discovery, key and sign-in requests | `oidc.*` |
| BEP forwarding endpoints | Subscribers | A copy of the project's build events, including build output | The project's `forwardBepEndpoints`, empty by default |
| Remote cache | Subscribers and API | Reads of trace profiles, test logs and output files by digest, with the client's credentials | The project's `casClient` and `bytestreamClient` |
| Object storage | Subscribers write, API reads | Build logs, trace profiles and target graph data, as the project's settings select; with `app.rawBepExportEnabled`, an archive of raw build events | The project's `artifactStorage`; `app.rawBepExportBucket` |
| BigQuery | API | Analytics queries | `olap.bigquery` |
| VictoriaMetrics, VictoriaLogs, OpenCost | API; subscribers also query VictoriaMetrics when `subscriber.workerMetrics` is on | Queries | `victoriaMetrics.baseUrl`, `app.victoriaLogsEnabled`, `app.costReportTickerEnabled` |

BB Config Editor, which stores Buildbarn configuration in a Git repository,
is not part of this chart, so the chart opens no connection to a Git host for
it.

## Operations

Commands in this section pass `-n hermetiq`, so they do not depend on the
current kubectl namespace.

### Inspect Pods and logs

```bash
kubectl -n hermetiq get pods
kubectl -n hermetiq describe pod <pod-name>
kubectl -n hermetiq logs --all-containers --prefix --tail=2000 <pod-name>
```

Collect the core workload logs into one file:

```bash
LOG="hermetiq-logs-$(date +%Y%m%d-%H%M%S).log"

for selector in app=bep-nats-pub app=grpc-api app=web-ui; do
  kubectl -n hermetiq logs -l "$selector" \
    --all-containers --prefix --tail=2000 >> "$LOG" 2>&1
done

for deployment in $(kubectl -n hermetiq get deploy \
  -l app.kubernetes.io/component=subscriber -o name); do
  kubectl -n hermetiq logs "$deployment" \
    --all-containers --prefix --tail=2000 >> "$LOG" 2>&1
done

gzip "$LOG"
```

### Pause and resume subscribers

Pausing subscribers leaves new events queued in JetStream, subject to each
stream's retention limits:

```bash
for deployment in $(kubectl -n hermetiq get deploy \
  -l app.kubernetes.io/component=subscriber -o name); do
  kubectl -n hermetiq scale "$deployment" --replicas=0
done
```

Resume with the configured per-partition replica count, which is one by
default:

```bash
SUBSCRIBER_REPLICAS=1 # set to subscriber.replicas from your values

for deployment in $(kubectl -n hermetiq get deploy \
  -l app.kubernetes.io/component=subscriber -o name); do
  kubectl -n hermetiq scale "$deployment" --replicas="$SUBSCRIBER_REPLICAS"
done
```

A later `helm upgrade` restores the replica count from values.

### Inspect database partitions

In `psql`, inspect table sizes and the `pg_partman` state:

```sql
SELECT relname AS table_name,
       reltuples::bigint AS approximate_rows,
       pg_size_pretty(pg_total_relation_size(c.oid)) AS total_size
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p')
ORDER BY pg_total_relation_size(c.oid) DESC;

SELECT parent_table, control, partition_interval, retention,
       retention_keep_table, premake, maintenance_last_run
FROM public.part_config
ORDER BY parent_table;
```

Check how far ahead each table's partitions reach. `covered_until` is the end
of the newest partition:

```sql
SELECT c.parent_table, c.partition_interval, c.premake,
       max(substring(pg_get_expr(p.relpartbound, p.oid)
                     FROM 'TO \(''([^'']+)''\)')::timestamptz) AS covered_until
FROM public.part_config c
JOIN pg_inherits i ON i.inhparent = to_regclass(c.parent_table)
JOIN pg_class p ON p.oid = i.inhrelid
WHERE pg_get_expr(p.relpartbound, p.oid) <> 'DEFAULT'
GROUP BY c.parent_table, c.partition_interval, c.premake
ORDER BY covered_until;
```

`covered_until` should be about `premake` times `partition_interval` after
now. The tables have no default partition, so a row later than
`covered_until` fails its insert. The BEP Ingest Performance dashboard's DB
Partition Future Coverage panel plots the same measure for every partitioned
table. If `covered_until` is close to now, or a maintenance Job failed,
inspect the maintenance CronJobs immediately:

```bash
kubectl -n hermetiq get cronjob,job | grep -E 'partition|target-trends'
kubectl -n hermetiq get pods | grep partition-maintenance
```

Run maintenance immediately, with unique Job names:

```bash
kubectl -n hermetiq create job \
  "partition-maintenance-$(date +%s)" \
  --from=cronjob/partition-maintenance
kubectl -n hermetiq create job \
  "progresses-partition-maintenance-$(date +%s)" \
  --from=cronjob/progresses-partition-maintenance
```

A `*_default` table that is still present after a maintenance run could not
be dropped within its lock timeout. The Job log shows the sessions that held
the lock, and the next run retries the drop.

#### Bytes per build

The DB Partition Health row of the BEP Ingest Performance dashboard shows how
much disk one build takes:

- **Database Disk per Build** adds up every partitioned table. Use it in the
  sizing guide's [database disk formula](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/sizing-guide.md#hermetiq-ingest-and-database).
- **Database Disk per Build by Table** shows which tables take the most, so
  you can see what shorter retention or build logs in object storage would
  save.

Hermetiq measures this once a day from the last week's closed
partitions, including their indexes, and counts each Bazel invocation as a
build. Read the panels a week after go-live, when a full week of builds is in
the average. They stay empty until a table has a closed partition with builds
in it.

If you use another metrics backend, divide
`hermetiq_db_partition_recent_bytes` by
`hermetiq_db_partition_recent_invocations` for each `parent_table`, and add up
the results.

### Inspect NATS and the dead-letter queue

```bash
NATS_BOX=$(kubectl -n hermetiq get pods \
  -l app.kubernetes.io/component=nats-box \
  -o jsonpath='{.items[0].metadata.name}')

kubectl -n hermetiq exec -it "$NATS_BOX" -- nats stream report
kubectl -n hermetiq exec -it "$NATS_BOX" -- nats stream info BEP_BUILD_TOOL_0
kubectl -n hermetiq exec -it "$NATS_BOX" -- nats stream info BEP_DLQ_STREAM
```

Purge the dead-letter queue only after recording why its messages were
rejected and confirming that they do not need to be replayed:

```bash
kubectl -n hermetiq exec -it "$NATS_BOX" \
  -- nats stream purge BEP_DLQ_STREAM --force
```

### Rotate Secrets

Secrets injected as environment variables take effect only after the workload
restarts. How the restart happens depends on who manages the Secret:

- A Secret value managed by the chart changes the consuming Deployments' Pod
  checksums, so `helm upgrade` rolls them.
- A Secret managed outside the chart is invisible to Helm; an upgrade with
  unchanged values cannot detect the new content. Change a value under
  `commonAnnotations` before upgrading, or restart the affected Deployments
  directly for an immediate rotation.

```yaml
commonAnnotations:
  hermetiq.com/external-secret-revision: "2026-09-30-1"
```

Changing that value rolls the chart's Deployments. Do the same in the
Buildbarn values file when the Browser or another Buildbarn workload uses the
rotated Secret.

[Secrets](#secrets) lists what reads each Secret. After rotating one, restart:

| Secret | Restart after rotation |
|---|---|
| `postgres-db` | `grpc-api`, `bep-nats-pub`, and all `bep-nats-sub-*` Deployments |
| `dragonfly-auth` | DragonflyDB first, then all core Deployments |
| `oauth2-proxy-client` | `web-ui`, `grafana-oauth2-proxy`, `grpc-api` (which derives its audience from the client ID), and the Buildbarn Browser proxy |
| `hermetiq-license` | Nothing for an externally managed key, which is reloaded in place; changing an inline Helm key rolls the Pods |
| `anthropic-api` | `grpc-api` |
| `jev-api-key` | `grpc-api`, by changing `assistant.jev.rolloutChecksum` |

Update a Secret without writing its value to disk or shell history:

```bash
read -rs DB_PASSWORD
kubectl -n hermetiq create secret generic postgres-db \
  --from-literal=password="$DB_PASSWORD" \
  --dry-run=client -o yaml | kubectl apply -f -
unset DB_PASSWORD
```

Coordinate database and cache credential changes with the corresponding
external service. Rotating `OAUTH2_PROXY_COOKIE_SECRET` invalidates active UI
sessions.

### Temporary image overrides

For short-lived diagnosis, patch the running Deployments with
`kubectl set image`:

```bash
CORE_IMAGE=us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bep-nats:<tag>
WEB_IMAGE=us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/hermetiq-web-ui:<tag>

kubectl -n hermetiq set image deployment/grpc-api api="$CORE_IMAGE"
kubectl -n hermetiq set image deployment/bep-nats-pub bep-nats="$CORE_IMAGE"
kubectl -n hermetiq set image deployment/web-ui prepare-dashboard-html="$WEB_IMAGE" web-ui="$WEB_IMAGE"

for deployment in $(kubectl -n hermetiq get deploy \
  -l app.kubernetes.io/component=subscriber -o name); do
  kubectl -n hermetiq set image "$deployment" bep-nats-sub="$CORE_IMAGE"
done
```

These changes drift from Helm state and the next upgrade reverts them. Put
long-lived image changes under `images.*` in values. The repository's
[shared chart conventions](https://github.com/Hermetiq/hermetiq-k8s#shared-chart-conventions)
cover private registries, digest pinning, and the other settings this chart
shares with the Buildbarn chart, such as `global.imageRegistry`,
`imagePullSecrets`, `commonLabels`, and `extraObjects`.

### Upgrade and uninstall

An upgrade is the [install command](#run-the-install) with the new chart
version. The repository guide's
[Upgrading](https://github.com/Hermetiq/hermetiq-k8s#upgrading) section gives
the order across charts and shows how to compare defaults between versions,
and [Uninstalling](https://github.com/Hermetiq/hermetiq-k8s#uninstalling)
lists what Helm leaves behind. An installation on a chart older than `1.0.0`
follows the
[Hermetiq migration guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/migrate-to-1.0.0-hermetiq.md)
instead. Two points are specific to this chart:

- The schema bootstrap hook runs on every upgrade and applies migrations
  before the workloads roll. Back up PostgreSQL first.
- `helm upgrade --wait` blocks while Pods are unready, which includes a
  lapsed license; see [Status and expiry](#status-and-expiry).
- Upgrading from 1.0.x to 1.1.0 replaces the trend rollup tables and adds
  partitioned tables, so the schema hook can run much longer than Helm's
  default five-minute `--timeout`. Follow the
  [PostgreSQL upgrade guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/database-upgrade-from-1.0.4.md)
  and pass a `--timeout` that covers the hook.
- With the BigQuery analytics store, upgrade Hermetiq first, then apply the
  module from the 1.1.0 release; see
  [Upgrading from contract 1.1.0 (Hermetiq 1.0.4) to 2.1.0](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#operations).
- From 1.2.0, analytics indexes are built after the upgrade by the
  `database-index-provisioning-<revision>` Job; omit `--wait-for-jobs` so the
  upgrade doesn't wait for it. See
  [Background analytics indexes](#background-analytics-indexes).

## Troubleshooting

Start with the Pod status and logs; see
[Inspect Pods and logs](#inspect-pods-and-logs). The table lists failures this
README describes, by symptom.

| Symptom | Likely cause | See |
|---|---|---|
| `helm template` or the install stops with a validation message | A required value is missing, or two settings conflict. The message names the value. | [Configure your values file](#configure-your-values-file) |
| Install fails with `no matches for kind "VMPodScrape"` | The VictoriaMetrics operator CRDs are not installed | [Dashboards and scrape objects](#dashboards-and-scrape-objects) |
| Install fails on unknown kinds such as `BackendTrafficPolicy`, `SecurityPolicy` or `TrafficPolicy` | `gateway.policies` names an implementation that is not installed | Set `gateway.policies` to match your Gateway; see [Gateway policies](#gateway-policies) |
| The schema bootstrap hook fails | The `postgres-db` Secret did not exist before the install, or the database prerequisites are not met | [PostgreSQL](#postgresql), [Bootstrap job](#bootstrap-job) |
| `helm upgrade` times out while `database-schema-bootstrap` is still running | Helm's `--timeout` is shorter than the migrations | [Bootstrap job](#bootstrap-job), [PostgreSQL upgrade guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/database-upgrade-from-1.0.4.md) |
| Trends are empty or cover a short window just after upgrading to 1.1.0 | The new rollups start at the next whole UTC hour, and the refresh job fills retained history over its next runs | [PostgreSQL upgrade guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/database-upgrade-from-1.0.4.md) |
| Hermetiq Pods stay `Pending` | The default node selector requires amd64 Linux nodes | [Node scheduling](#node-scheduling) |
| NATS Pods stay `Pending` | The JetStream PVCs are unbound because the StorageClass does not exist | [NATS JetStream](#nats-jetstream) |
| Subscribers fail at startup and no builds appear | A single-server NATS cannot place the three-replica build stream | [Stream configuration](#stream-configuration) |
| Builds appear, but remote-execution action data is missing | `publisher.trustedCalCidrs` is empty or does not cover the workers, so their calls are rejected with `UNAUTHENTICATED` | [Completed Action Logger trust](#completed-action-logger-trust) |
| The application exits at startup over the contact email | `license.contactEmail` is still an `example.com` address | [Agreement and contact email](#agreement-and-contact-email) |
| `grpc-api` and `bep-nats-pub` report 0/N ready on the `license` check, and restarted Pods crash-loop | The license lapsed, or the Pods cannot reach the license services | [Status and expiry](#status-and-expiry) |
| `grpc-api` and `bep-nats-pub` exit at startup with `Hermetiq has no license` | There is no license key, and `license.trial.enabled` is `false` | [Installs without a license](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#installs-without-a-license) |
| `grpc-api` and `bep-nats-pub` go unready on the `license` check a day after the install, and the dashboard shows gateway errors | There is no license key, and the trial cannot reach `license.saasUrl` | [Installs without a license](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#installs-without-a-license) |
| The license status is `invalid` after a move to a new Namespace or cluster | The license is still held by the old installation | [Moving a license to a new namespace or cluster](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/licensing.md#moving-a-license-to-a-new-namespace-or-cluster) |
| CI jobs exit 38 or 45 | The build event upload failed, and Bazel replaced the build's own exit code | [CI jobs](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/bazel-client-settings.md#ci-jobs) |
| A build without remote execution lists only failed actions | Store Successful Actions from BEP is off, or the Bazel flags are missing | [Per-action detail without remote execution](#per-action-detail-without-remote-execution) |
| `helm upgrade --wait` never returns | Pods are unready, often for the license reason above | [Status and expiry](#status-and-expiry) |
| A BES upload fails at the end of an otherwise successful build | A route timeout shorter than the publisher's drain | [Route timeouts](#route-timeouts) |
| Bazel exits with code 38 after a successful build, and the publisher logs `timeout waiting for ack` or `JetStream async publish capacity unavailable` | JetStream is slow to store events, and `--bes_timeout` is shorter than the backlog | [Build event backpressure](#build-event-backpressure) |
| Long BES uploads or API queries are cut after 15 seconds on a Gateway that is not Envoy Gateway | The implementation's default route timeout applies | [kgateway](#kgateway), [Other Gateway API implementations](#other-gateway-api-implementations) |
| `413 request_payload_too_large` through Envoy Gateway | Buffer limit or HTTP/2 windows too small for the upload | [Client connection tuning](#client-connection-tuning-for-high-rtt-clients) |
| Build History fails with `RESOURCE_EXHAUSTED: trying to send message larger than max` | The API response exceeds the application send limit | [API gRPC response size](#api-grpc-response-size) |
| MCP clients are refused, for example with Auth0's `Service not found` | The IdP's resource identifier does not match `https://mcp.<domainBase>/mcp` exactly | [MCP authentication](#mcp-authentication) |
| Signing out of the dashboard signs the user straight back in | `backendLogoutUrl` is not set | [Dashboard sign-in](#dashboard-sign-in) |
| Dashboard API calls return HTTP 505 while `/auth/me` succeeds | Envoy translated gRPC-web before the dashboard's HTTP/1.1 BFF | [Dashboard gRPC-web forwarding](#dashboard-grpc-web-forwarding); verify the patch-policy extension, listener names, and `Programmed` status |
| Subscriber logs show `no partition of relation "..." found for row` | No partition covers the row's time, usually because partition maintenance is failing and the premade partitions ran out | [Inspect database partitions](#inspect-database-partitions) |
| The schema bootstrap hook fails after `olap.cdc` was set | The Datastream role doesn't exist, can read tables that aren't replicated, or its password Secret is missing | [BigQuery setup guide: Troubleshooting](https://github.com/Hermetiq/hermetiq-k8s/blob/main/iac/gcp-analytics/README.md#troubleshooting) |
| `partition-maintenance` fails with `not caught up` or `has no replication slot` | A Datastream stream is paused, stalled, not started or removed while `olap.cdc.publicationPrefix` is set | [Partition retention with replication](#partition-retention-with-replication) |
| Targets or Test Analytics report analytics as unavailable with BigQuery on | The refresh marker is missing or older than 45 minutes | [Freshness alerts](#freshness-alerts) |
| Cache views are empty | The builds upload no execution log, Execution Log Analysis is off for the project, or Hermetiq is older than 1.3.0 | [Cache-event analytics](#cache-event-analytics) |
| A completed build's logs are empty | The build is older than its project's log retention | [Progress log storage](#progress-log-storage) |
| The RBE Infrastructure page is missing or has no fleet data | No access policy for the project, `rbac.rules.rbeFleet` is off, or metrics are not namespace-scoped | [RBE Infrastructure](#rbe-infrastructure) |
| Barn Owl turns stop near five minutes | A route or load-balancer timeout below the streaming timeout | [Streaming timeout](#streaming-timeout) |

To report a problem, see
[Getting help](https://github.com/Hermetiq/hermetiq-k8s#getting-help) for what
to include and what to redact.

## Local chart development

OCI releases are the supported installation path for customers. Contributors
can render and install the checked-out chart from the copied values
directory:

```bash
helm lint ../charts/hermetiq \
  --values ../charts/hermetiq/ci-values/ci.yaml

helm template hmq ../charts/hermetiq \
  --namespace hermetiq \
  --values ../charts/hermetiq/ci-values/ci.yaml > /tmp/hermetiq-render.yaml

helm upgrade --install --namespace hermetiq hmq ../charts/hermetiq \
  --values hermetiq-values.yaml
```

Before installing locally, read the repository's
[shared chart conventions](https://github.com/Hermetiq/hermetiq-k8s#shared-chart-conventions)
for private registries, digest pinning, common metadata, `extraObjects`, and
templated pass-through values.

### Maintain PromQL and dashboards

The chart packages its default PromQL queries in `files/config/promql.json`
and Grafana dashboards in `files/dashboards/`. Keep query and dashboard
changes consistent with the metrics exposed by the deployed services.

When updating these JSON files, preserve Helm's datasource, namespace, and
project substitutions and check that every datasource reference is declared.
Render the chart and run its dashboard and query tests before publishing
updated assets. Installation-specific queries can use the `promqlQueries`
overrides described above.

## License

The chart source in this package is licensed under the Apache License 2.0; see
the packaged `LICENSE` file. The Hermetiq container images it deploys are
proprietary software distributed under the
[Hermetiq Software License Agreement](https://github.com/Hermetiq/hermetiq-k8s/blob/main/charts/hermetiq/SOFTWARE-LICENSE-AGREEMENT.md),
packaged with this chart as `SOFTWARE-LICENSE-AGREEMENT.md`. Setting
`license.agreement.accepted: true` confirms acceptance, and running Hermetiq
requires a trial or purchased license key, as described in
[Licensing and trials](#licensing-and-trials).
