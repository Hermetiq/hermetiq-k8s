# Hermetiq on Kubernetes

This repository is the source for Hermetiq's Kubernetes deployment artifacts:

- Helm charts for Hermetiq, Buildbarn, and Hermetiq's RBE worker operator
- [Go source for the worker operator](operators/bb-worker-operator/) and its runner network installer
- starter values for the charts and their external dependencies
- example `RbeWorker` pools and Bazel integrations
- operational and architecture runbooks

The Helm charts, operator source, starter values, examples, tools, and runbooks
in this repository are licensed under Apache-2.0. The Hermetiq application container
images deployed by the charts are commercial software distributed under the
[Hermetiq Software License Agreement](charts/hermetiq/SOFTWARE-LICENSE-AGREEMENT.md); see [License](#license).

Customer installations should use the versioned OCI charts published at
`oci://ghcr.io/hermetiq/`. The chart sources under [`charts/`](charts/) are for
development, review, and pre-release testing.

The examples are tailored for GKE, but the Helm charts work on any conformant
Kubernetes 1.32+ cluster. EKS, AKS, and other environments need equivalent
PostgreSQL, storage, workload identity, Gateway/Ingress, DNS, and TLS
configuration. For Amazon EKS, follow [Install on Amazon EKS](docs/eks.md)
alongside this guide.

**Installing with an AI assistant.** This repository includes install skills
for [GKE](.claude/skills/on-prem-gke-install/SKILL.md) and
[Amazon EKS](.claude/skills/on-prem-eks-install/SKILL.md). Claude Code loads
them automatically when you run it in your clone; with another assistant, point
it at the skill file. Check out the Hermetiq chart's release tag from the
[Supported chart bundle](#supported-chart-bundle) (`hermetiq-v<version>`, from
`hermetiq-v1.3.0`) so the skills, guides and starter values match the charts.

## Contents

- [Key features](#key-features)
  - [Hermetiq chart](#hermetiq-chart)
  - [Buildbarn chart](#buildbarn-chart)
  - [BB Worker Operator chart](#bb-worker-operator-chart)
- [Repository layout](#repository-layout)
- [Architecture](#architecture)
- [Prerequisites](#prerequisites)
- [Supported chart bundle](#supported-chart-bundle)
  - [Migration guides](#migration-guides)
- [Installation](#installation)
  - [Prepare custom values](#prepare-custom-values)
  - [Create the namespace](#create-the-namespace)
  - [Prepare routing, DNS, and TLS](#prepare-routing-dns-and-tls)
  - [Provision shared services](#provision-shared-services)
  - [Install Hermetiq](#install-hermetiq)
  - [Install the worker operator](#install-the-worker-operator)
  - [Install Buildbarn and worker pools](#install-buildbarn-and-worker-pools)
- [Verify the stack](#verify-the-stack)
- [Post-installation configuration](#post-installation-configuration)
- [Examples and runbooks](#examples-and-runbooks)
  - [Chromium (Siso)](examples/README.md#chromium-siso): Build Chromium remotely with Siso and report builds to Hermetiq.
  - [macOS Workers](examples/README.md#macos-workers): Run macOS and Xcode actions remotely on Apple Silicon Macs outside the cluster.
  - [CI exit codes](examples/README.md#ci-exit-codes): Keep the build's own exit code when only the build event upload fails.
  - [Testcontainers](examples/README.md#testcontainers): Run Bazel/Go container tests on Docker-capable workers.
  - [rules_itest](examples/README.md#rules_itest): Run integration tests with their own Redis and PostgreSQL, without a Docker daemon.
  - [Sysbox Runner Image](examples/README.md#sysbox-runner-image): Run Docker inside a Buildbarn runner using Sysbox.
  - [Drake Runner Image](examples/README.md#drake-runner-image): Ubuntu 24.04 runner with CMake, GCC, and Clang for Drake.
  - [abseil-cpp](examples/README.md#abseil-cpp): Configure C++ remote builds with a hermetic toolchain.
  - [bazel-examples](examples/README.md#bazel-examples): Remote execution setup notes for the Go and Rust tutorials.
  - [codex](examples/README.md#codex): Bazel test, remote cache, and remote execution configuration for OpenAI Codex.
  - [dagger (persistent workers)](examples/README.md#dagger-persistent-workers): Build Kotlin with compilers that stay running between remote actions.
  - [drake](examples/README.md#drake): Configure remote execution; full-build validation remains incomplete.
  - [envoy](examples/README.md#envoy): Build Envoy with its remote execution platform and matching worker pool.
- [Shared chart conventions](#shared-chart-conventions)
- [Upgrading](#upgrading)
- [Uninstalling](#uninstalling)
- [Getting help](#getting-help)
- [License](#license)

## Key features

### Hermetiq chart

**Your build got slow. Hermetiq knows why.** It takes apart every Bazel build you
send it, down to the action, the worker and the header file that set off a
thousand rebuilds. It all runs in your own cluster.

**Try it in the cloud:** [Sign up for Hermetiq Cloud](https://dashboard.hermetiq.io/)
to explore Hermetiq and Managed Buildbarn before deploying the Helm stack.

- **Hunt cache misses down to the source.** A hit rate tells you it hurts.
  Hermetiq tells you where. Add one Bazel flag, and it tears through the
  [compact execution log](charts/hermetiq/README.md#cache-event-analytics) of
  every build, diffs it against the last good one, and chases generated files
  back to where the change began: a source file, an external repository, an
  environment variable or a flag. Thousands of misses collapse into a short
  ranked list, with the actions and run time behind each entry.
- **Put any two builds head to head.** Diff their execution logs and their Bazel
  options side by side. "It was cached on my machine" is now a question with an
  answer.
- **Corner the action that's holding everyone up.** Follow every remote action
  through queueing, input fetching, execution and upload, by worker and platform,
  then see which ones sit on the critical path.
- **Make every change answer for its build.** Change Impact holds the work CI
  re-ran against what the change can actually reach in the build graph. An
  expensive change and a cold cache can't pass for each other anymore.
- **Put slow and flaky tests on notice.** Rank them by cost, track their timing
  and failures over time, and slice by your own Bazel tags.
- **Send in the owl.**
  [Barn Owl](charts/hermetiq/README.md#barn-owl-ai-assistant), the optional AI
  agent, investigates slow builds, failures and worker pools, and shows the
  evidence behind its answers. Prefer your own assistant? The built-in MCP server
  arms it with the same build, Buildbarn and cost data.
- **Shrug off CI rush hour.** Partitioned NATS JetStream streams spread the load
  and keep each build's events in order. The publisher scales with traffic, and a
  dead-letter queue pulls bad events out of the way.
- **Lock it down your way.** Your OIDC provider covers the dashboard, Grafana,
  Buildbarn Browser and Bazel uploads, with group-based admin access. For CI
  systems that can't get a token, turn on [API keys](docs/api-keys.md) for build
  events, the remote cache and remote execution.
- **Own your data.** Choose
  [how long PostgreSQL keeps each large table](charts/hermetiq/README.md#retention-per-table),
  keep build logs, execution logs and Change Impact data in your own bucket, and
  send long-range trends to BigQuery or
  [ClickHouse](charts/hermetiq/README.md#clickhouse-analytics-preview) (preview).
- **One Helm release, the whole arsenal.** API, dashboard, ingestion, MCP server
  and Grafana dashboards come up together, database migrations included, and each
  project gets the exact Bazel settings to use. Provide a contact email to get a
  30-day trial on first boot.

### Buildbarn chart

Give Bazel a shared remote cache and execution backend that keeps working while
you upgrade it, lose a pod or drain a node.

- **Lose a storage pod, not your builds.**
  [Storage high availability](docs/buildbarn-storage-high-availability.md) keeps two
  copies of every cached item by default, in different zones where possible. In tests, builds
  kept passing while storage pods restarted, crashed and lost their disks, and
  missed writes were handed back when a pod returned.
- **Upgrade the scheduler while builds run.** On by default,
  [scheduler handover](docs/scheduler-handover.md) passes the live queue and all
  running actions to the new Pod. On a cluster with about 200 actions in flight, it
  took 2 to 4 seconds, and every action finished without a retry. A standby takes
  over when a node is drained, and queues and routing can change without a restart.
- **Compile at full speed with persistent workers** (experimental). Stop paying
  for a cold compiler on every remote action. Java, Kotlin and Scala compilers stay
  warm from one action to the next, and from one build of a project to the next.
  With warm compilers,
  [Dagger's Kotlin tests](examples/dagger-persistent-workers.md) built in 3 minutes
  instead of 28. One Bazel flag turns it on, and only actions that can benefit go to
  the [persistent worker pools](charts/buildbarn/docs/persistent-workers.md).
- **Let the scheduler pick the worker size.** With small and large workers in one
  queue, it learns from earlier runs where each action fits. A small action
  doesn't tie up a large worker, and one that fails on a small worker is retried
  on the largest.
  [Background learning](docs/iscc-size-classes.md#background-learning) keeps
  testing smaller sizes without making a build wait.
- **Decide who can read, write and execute.** Verify your identity provider's
  tokens, accept Hermetiq [API keys](docs/api-keys.md), or
  [ask a service of your own](charts/buildbarn/README.md#authentication-with-your-own-service),
  with separate rules for reading the cache, writing to it and running actions.
- **Scale frontends for the work they carry.** Cache traffic and long-running
  execution streams can
  [scale separately](charts/buildbarn/README.md#frontend-autoscaling), and warm
  frontend caches can stay up between builds.
- **Run Docker-dependent tests remotely.** Optional Docker-in-Docker and Sysbox
  fleets support Testcontainers suites, with image preloading and registry
  mirrors to reduce startup overhead.
- **Choose storage for your workload.** Run sharded caches on persistent disks,
  local SSDs, or raw NVMe. Optional sizing checks catch invalid storage
  configurations before deployment.
- **Catch cache problems early.** Cache-hit completeness checks verify that
  outputs are available. Storage health metrics and retention alerts expose
  problems that disk-usage graphs miss.
- **See every remote action in Hermetiq.** Workers report each action they
  complete, and metrics are scoped by namespace, so each team can follow its own
  performance and cache health.
- **Run our images, or upstream's.** The chart defaults to Hermetiq's signed
  builds of Buildbarn, which storage high availability, scheduler handover and
  persistent workers need. [Upstream's images](charts/buildbarn/README.md#images)
  run everything else.

### BB Worker Operator chart

Describe a worker pool in one Kubernetes resource, and let the operator run it,
scale it and replace its workers. The [operator source](operators/bb-worker-operator/)
is in this repository under Apache-2.0.

- **One resource per pool.** Each `RbeWorker` sets the runner image, resources,
  storage and scheduling for one kind of build environment. The operator creates
  the Deployment, the Buildbarn configuration and the KEDA `ScaledObject`.
- **Pay for workers when there is work.** Pools can scale from zero as actions
  queue up, keep a minimum during working hours, and mix small and large workers.
  They [keep their size](charts/bb-worker-operator/README.md#when-metrics-stop-arriving)
  when metrics stop arriving.
- **Scale down without cutting off actions.** Opt-in
  [scale-down protection](charts/bb-worker-operator/README.md#protect-busy-pods-during-scale-down)
  removes idle workers first and keeps enough replicas for the busy ones.
- **Replace a bad worker safely.** Ask for one pod to be
  [drained and replaced](charts/bb-worker-operator/README.md#drain-and-replace-a-worker),
  from Hermetiq's RBE Ops page or with `kubectl`. The operator stops new work,
  lets running actions finish, and checks that the new worker is ready.
- **Keep actions off the network.** One setting
  [limits a pool's actions to localhost](charts/bb-worker-operator/README.md#action-networking-localhost-only),
  so a test that quietly depends on the internet fails instead of passing by luck.
- **Share pools, or reserve them for one tenant.** One setting makes a pool
  private. Another gives it
  [persistent workers](charts/bb-worker-operator/README.md#persistent-workers)
  (experimental). Combine them as you like.
- **Choose the operator's scope.** Run it within the Buildbarn namespace or
  manage pools across namespaces with cluster-scoped RBAC.

## Repository layout

| Path | Purpose |
|---|---|
| [`charts/hermetiq/`](charts/hermetiq/) | Hermetiq API, MCP server, BEP ingestion, dashboard, and database maintenance |
| [`charts/buildbarn/`](charts/buildbarn/) | Buildbarn cache, remote execution, Browser, portal, storage, and routing |
| [`charts/bb-worker-operator/`](charts/bb-worker-operator/) | Helm chart for the controller and both worker CRDs |
| [`operators/bb-worker-operator/`](operators/bb-worker-operator/) | Go controller, API types, runner network installer, and [development instructions](operators/bb-worker-operator/README.md#development) |
| [`custom-values/`](custom-values/) | Starter overrides for the supported stack and its dependencies |
| [`custom-values/rbeworkers/`](custom-values/rbeworkers/) | Sample `RbeWorker` pools to apply after Buildbarn |
| [`examples/`](examples/) | Bazel integrations, runner images, and validation projects |
| [`tools/siso-bep/`](tools/siso-bep/) | Reports Siso (Chromium) builds to Hermetiq as Build Event Protocol events |
| [`tools/buck2-bep/`](tools/buck2-bep/) | Reports Buck2 builds to Hermetiq as Build Event Protocol events (experimental) |
| [`iac/gcp-analytics/`](iac/gcp-analytics/) | Optional OpenTofu module for the BigQuery analytics store, with its contract in [`iac/bundle/`](iac/bundle/). The bundle is generated with each Hermetiq release; don't edit it here |
| [`docs/`](docs/) | Focused architecture and operational runbooks |

The component READMEs are the canonical references for chart-specific values
and operations:

- [Hermetiq chart reference](charts/hermetiq/README.md)
- [Buildbarn chart reference](charts/buildbarn/README.md)
- [BB Worker Operator reference](charts/bb-worker-operator/README.md)

To build and test the operator locally, install the Go version in its
[`go.mod`](operators/bb-worker-operator/go.mod) and run the following from
the repository root.

```sh
make -C operators/bb-worker-operator check-crd test build
```

## Architecture

Each diagram numbers the main path and explains every step underneath it.
The SVG sources are in [`docs/diagrams/`](docs/diagrams/).

![Hermetiq platform: how build events get in and how people and AI assistants read them](hermetiq-gke-deployment.png)

![BEP ingest: JetStream partitions, subscribers and time-partitioned PostgreSQL tables](hermetiq-nats-db-ingest.png)

![Buildbarn remote execution: the path of one action from Bazel to a worker and back](hermetiq-buildbarn-diagram.png)

| Component | Responsibility |
|---|---|
| Hermetiq dashboard (`web-ui`) | Project settings, build exploration, trends, analytics, and Quickstart instructions |
| Hermetiq API (`grpc-api`) | Dashboard, query, MCP, CAS, and bytestream-facing APIs |
| BEP publisher (`bep-nats-pub`) | Authenticates Bazel BEP/CAL traffic and publishes events to NATS JetStream |
| BEP subscribers (`bep-nats-sub-*`) | Consume partitioned event streams and persist build analytics |
| PostgreSQL | Hermetiq's system of record |
| NATS JetStream | Durable buffer between BEP ingestion and subscribers |
| DragonflyDB | Redis-compatible application cache |
| Buildbarn | Remote cache and remote execution services |
| BB Worker Operator | Reconciles `RbeWorker` resources into worker Deployments and KEDA scalers |
| VictoriaMetrics and Grafana | Metrics storage, alerting, and dashboards |
| OpenTelemetry Collector | Receives OTLP telemetry and forwards it to VictoriaMetrics |
| Gateway or Ingress | Exposes dashboard, API, MCP, BEP, Browser, portal, and Buildbarn gRPC endpoints |

## Prerequisites

You need:

- Kubernetes 1.32 or newer and namespace-administrator access
- Helm 3.8 or newer for OCI support
- `kubectl` configured for the target cluster
- a Gateway API, Contour, or Ingress controller
- DNS and a TLS certificate for the external hosts
- cert-manager installed and a configured issuer (`ClusterIssuer` by default)
  if the charts manage TLS certificates for Contour or Ingress (also required
  by optional TopoLVM)
- PostgreSQL 16 or newer with `pg_partman`
- an OIDC identity provider
- persistent storage suitable for NATS and, when selected, Buildbarn

The Hermetiq chart defaults to namespace RBAC, including permission to read
its own Namespace UID for license identity. It creates no ClusterRole or
ClusterRoleBinding in that mode. The bb-worker-operator chart
defaults to cluster RBAC; for a namespace-scoped operator installation, set
`rbac.mode=namespace` and `metrics.secure=false`. See the
[Hermetiq RBAC settings](charts/hermetiq/README.md#serviceaccount-tokens-and-rbac)
and [operator RBAC settings](charts/bb-worker-operator/README.md#rbac-scope).
For a namespace-scoped operator installation, a cluster administrator must
install both operator CRDs separately.

Verify the basics before starting:

```bash
helm version
kubectl version
```

This guide assumes familiarity with Kubernetes and your cloud provider. Apply
your organization's networking, identity, backup, secret-management, and
change-control policies to every example.

## Supported chart bundle

This guide uses the following chart bundle:

| Chart | Chart version | Application version |
|---|--------------:|--------------------:|
| Hermetiq |       `1.3.0` |             `1.3.0` |
| Buildbarn |       `1.3.0` |            `v1.3.1` |
| BB Worker Operator |       `1.2.0` |            `v1.2.0` |

Buildbarn `v1.3.1` is built from Hermetiq's forks of
[bb-remote-execution](https://github.com/Hermetiq/bb-remote-execution) and
[bb-storage](https://github.com/Hermetiq/bb-storage), which add persistent
workers, storage high availability and scheduler handover. We're working to
contribute these changes upstream. The chart also runs upstream Buildbarn's
images, without those features; see
[Images](charts/buildbarn/README.md#images).

For the full stack, run these three chart versions together. Hermetiq reads
the configuration the Buildbarn chart renders, and the BB Worker Operator
generates worker configuration for the same Buildbarn release, so mixing in
another version of any one chart is not supported.

Each chart lists its user-visible changes in the `artifacthub.io/changes`
annotation of its `Chart.yaml`, and each release has notes on the repository's
GitHub Releases page. This guide documents the supported current state, not a
cumulative release history.

### Migration guides

> [!IMPORTANT]
> **Upgrading an existing installation from a chart version earlier than 1.0.0?**
> Start with the [migration overview](docs/migrate-to-1.0.0.md), then follow the
> [Hermetiq](docs/migrate-to-1.0.0-hermetiq.md),
> [Buildbarn](docs/migrate-to-1.0.0-buildbarn.md), and
> [BB Worker Operator](docs/migrate-to-1.0.0-bb-worker-operator.md) migration guides
> to coordinate the upgrade in one maintenance window.
>
> For staging replacement storage with Buildbarn chart 1.0.1, see the
> [optional blue-green storage procedure](docs/migrate-to-1.0.0-buildbarn.md#optional-blue-green-storage-with-chart-101).

Upgrading Hermetiq from 1.0.x runs one-time database migrations; follow
the [PostgreSQL upgrade guide](docs/database-upgrade-from-1.0.4.md). From 1.2.0,
analytics indexes are built in a background Job after the upgrade. See
[Upgrading](#upgrading) for both and for the BigQuery analytics module.

## Installation

Already have a remote cache? Follow
[Bring your own remote cache](docs/bring-your-own-remote-cache.md) to install
Hermetiq and keep your existing cache and executor.

Install in this order:

1. Prepare the namespace, routing, DNS, TLS, and shared services below. Follow
   the [Hermetiq prerequisite guide](charts/hermetiq/README.md#install-prerequisites)
   to provision PostgreSQL, NATS JetStream, and DragonflyDB.
2. Install [Hermetiq](charts/hermetiq/README.md#contents). It creates the shared
   dashboard OAuth configuration used by the optional Grafana and Buildbarn
   Browser proxies.
3. Install the [BB Worker Operator](charts/bb-worker-operator/README.md#contents).
4. Install [Buildbarn](charts/buildbarn/README.md#contents).
5. Apply the `RbeWorker` pools appropriate for the cluster, starting from the
   [sample worker pools](custom-values/rbeworkers/README.md).

### Prepare custom values

Clone this repository and copy the starter values into an environment-specific
directory so future updates do not overwrite your configuration:

```bash
git clone https://github.com/Hermetiq/hermetiq-k8s.git
cd hermetiq-k8s
cp -R custom-values my-custom-values
cd my-custom-values
```

`my-custom-values/` is ignored by Git, as is any directory whose name ends in
`-custom-values`, so a more descriptive name such as
`gke-production-custom-values` also stays out of version control.
If you use another name, enter that directory instead. The installation and
upgrade commands below assume your shell is in the copied values directory.

The files in `custom-values/` are starter overrides, not copies of every chart
setting. Each values file points to the chart's full `values.yaml` (or the
`helm show values` command for an upstream chart) when you need advanced options.

Helm deep-merges maps and replaces lists wholesale. When overriding a list,
repeat every entry that should remain. Multiple `-f` arguments are applied
left-to-right, with the rightmost value winning.

### Create the namespace

```bash
kubectl create namespace hermetiq
kubectl config set-context --current --namespace=hermetiq
kubectl auth can-i '*' '*' -n hermetiq
```

### Prepare routing, DNS, and TLS

Most organizations already have a Kubernetes platform solution for ingress,
DNS, and certificates. The Hermetiq and Buildbarn charts do not install a
routing controller or manage public DNS. They attach application routes to the
platform you choose, so use the Gateway, Contour, or Ingress setup your cluster
already supports. For kgateway, follow the [kgateway installation guide](docs/kgateway.md)
to create the HTTPS Gateway, configure both releases, and verify traffic before pointing DNS at it.
On EKS, put the Gateway behind a Network Load Balancer as described in
[The Gateway on a Network Load Balancer](docs/eks.md#the-gateway-on-a-network-load-balancer).

Before installing the application charts, make sure the external hostnames
resolve to your controller and have valid TLS certificates. Set
`routing.provider` to match it: `gateway` for a `GRPCRoute`-capable Gateway,
`gateway-httproute-only` for an HTTPRoute-only Gateway such as GKE Gateway,
`contour` for `HTTPProxy`, `ingress` for classic Ingress, or `none` if another
system owns the routes. Gateway listeners terminate TLS; for Contour and
Ingress, the charts can use existing TLS Secrets or cert-manager Certificates.
Review the chart references for certificate settings and any policies specific
to your routing controller.

The exact Hermetiq routing values are documented in the
[Hermetiq chart reference](charts/hermetiq/README.md#routing). Buildbarn routing
is documented in the
[Buildbarn chart reference](charts/buildbarn/README.md#routing-and-tls).

### Provision shared services

These services support multiple parts of the stack. Install them before the
application charts, then follow the
[Hermetiq prerequisite guide](charts/hermetiq/README.md#install-prerequisites)
for its PostgreSQL, NATS JetStream, and DragonflyDB setup.

If the cluster already hosts another Hermetiq installation, check for
cluster-scoped singleton operators before installing another copy. KEDA, the
DragonflyDB operator, and an unscoped BB Worker Operator commonly watch every
namespace and should not be duplicated without explicit namespace scoping.

| Service | Used by |
| --- | --- |
| OIDC identity provider | Hermetiq dashboard and authenticated BEP/API traffic; Buildbarn Browser and Grafana can share the dashboard sign-in. |
| VictoriaMetrics and Grafana | Hermetiq and Buildbarn dashboards, metrics, and alert rules; Buildbarn frontend and operator-managed worker autoscaling query VictoriaMetrics. |
| OpenTelemetry Collector | Receives Hermetiq telemetry and optional operator/Buildbarn telemetry, then exports metrics to VictoriaMetrics. |
| KEDA | Reconciles `ScaledObject` resources for operator-managed `RbeWorker` pools and optional Buildbarn frontend scaling. |

#### Identity provider

Use your organization's OIDC provider when available. For
[Cloudflare Access](charts/hermetiq/README.md#cloudflare-access), register
one web application for browser sign-in and use [Hermetiq API keys](docs/api-keys.md)
for Bazel and CI. This path doesn't require a machine-to-machine OIDC client.
For Microsoft Entra ID, follow
[Microsoft Entra ID](docs/entra-id.md): it covers the dashboard, builds, CI,
Buildbarn and MCP clients, and replaces the two-application setup below. Its
Buildbarn settings require chart 1.2.0 or later. For Okta, follow
[Okta](docs/okta.md): it covers the dashboard and builds; MCP is not yet
covered. For CI that can't get a token from your provider, see
[API keys](docs/api-keys.md). For a
test or evaluation deployment when a corporate IdP is not ready yet, create a
free Auth0 developer tenant and follow the
[Auth0 setup runbook](docs/mcp-auth0-runbook.md).

If you use OIDC for both Bazel and browser sign-in, prepare two applications.
For optional MCP access, see [MCP authentication](docs/mcp-authentication.md).

- A regular web application using Authorization Code flow for the dashboard.
  Register callback URLs for every enabled UI, for example
  `https://dashboard.<your-domain>/oauth2/callback`,
  `https://grafana.<your-domain>/oauth2/callback`, and
  `https://browser.<your-domain>/oauth2/callback`.
- A machine-to-machine application for authenticated Bazel BEP and remote-cache
  traffic. Register the expected API audiences and authorize the client for
  those audiences.

Create the shared dashboard OAuth Secret:

```bash
kubectl -n hermetiq create secret generic oauth2-proxy-client \
  --from-literal=OAUTH2_PROXY_CLIENT_ID='<client-id>' \
  --from-literal=OAUTH2_PROXY_CLIENT_SECRET='<client-secret>' \
  --from-literal=OAUTH2_PROXY_COOKIE_SECRET="$(openssl rand -base64 32 | tr -- '+/' '-_')"
```

The Hermetiq, Grafana, and Buildbarn Browser proxies can share this Secret and
the ConfigMap rendered by the Hermetiq chart. Configure issuer, audiences,
groups, and the Buildbarn CAL trust boundary using the
[Hermetiq authentication reference](charts/hermetiq/README.md#authentication-and-sso).

#### VictoriaMetrics and OpenTelemetry

Create the Grafana administrator Secret and install the metrics stack:

```bash
kubectl -n hermetiq create secret generic grafana-admin \
  --from-literal=admin-user=admin \
  --from-literal=admin-password="$(openssl rand -base64 24)"

helm repo add vm https://victoriametrics.github.io/helm-charts/
helm repo add open-telemetry https://open-telemetry.github.io/opentelemetry-helm-charts
helm repo update

helm upgrade --install --namespace hermetiq vmks \
  vm/victoria-metrics-k8s-stack \
  --version 0.100.2 \
  --values victoriametrics-values.yaml

helm upgrade --install --namespace hermetiq otel \
  open-telemetry/opentelemetry-collector \
  --version 0.185.0 \
  --values otel-collector-values.yaml
```

Confirm the VictoriaMetrics insert endpoint and Grafana domain in the starter
values before installation. Hermetiq and Buildbarn render dashboards, scrape
objects, and recording rules consumed by this stack. The operator's worker
autoscaling and Buildbarn's optional scalers query VictoriaMetrics; configure
their Prometheus-compatible server addresses to match the installation.

#### KEDA

KEDA reconciles `ScaledObject` resources for operator-managed Buildbarn
workers and, when enabled in Buildbarn values, the frontend:

```bash
helm repo add kedacore https://kedacore.github.io/charts
helm repo update
helm upgrade --install --namespace hermetiq keda kedacore/keda --version 2.21.2
```

Check the shared services installed so far. Confirm their Helm releases appear
and inspect any Pods that are not Running or Completed before continuing:

```bash
helm list -n hermetiq
kubectl -n hermetiq get pods
```

### Install Hermetiq

Start at the [Hermetiq install prerequisites](charts/hermetiq/README.md#install-prerequisites)
and work through the required inputs and readiness checks before reaching the
installation command.

### Install the worker operator

Follow the [worker operator install instructions](charts/bb-worker-operator/README.md#install),
including both CRDs and the [RBAC scope](charts/bb-worker-operator/README.md#rbac-scope)
steps.

### Install Buildbarn and worker pools

Follow the [Buildbarn chart prerequisites checklist and install instructions](charts/buildbarn/README.md#install-prerequisites)
(including [large-scale 10 TiB / 5–10 shard sizing](charts/buildbarn/README.md#large-scale-deployments-10-tib-cache--510-shards)
and deciding on `iscc`/`fsac` before your first PVC-backed install), then follow
the [RBE worker pool instructions](custom-values/rbeworkers/README.md)
to apply and tailor the worker manifests.

## Verify the stack

Check Helm releases and workload readiness:

```bash
helm list -n hermetiq
kubectl -n hermetiq get deploy,statefulset
kubectl -n hermetiq get rbeworkers,scaledobjects
kubectl -n hermetiq get pods
```

The release list should contain `hmq`, `buildbarn`, `bb-worker-operator`, NATS,
VictoriaMetrics, OpenTelemetry, KEDA, and either a Dragonfly Helm release or an
operator-managed Dragonfly resource.

Verify service endpoints and the active routing resources:

```bash
kubectl -n hermetiq get endpoints \
  grpc-api web-ui bep-nats-pub frontend-grpc browser scheduler storage
kubectl -n hermetiq get httproute,grpcroute,httpproxy,ingress 2>/dev/null
```

It is normal for worker pools with `minReplicas: 0` to show zero ready replicas
until KEDA observes queued work. Verify the operator and KEDA objects rather
than assuming a zero-replica pool is unhealthy.

Finally:

1. Open `https://dashboard.<your-domain>` and complete an OIDC login.
2. Confirm the Hermetiq, Buildbarn, NATS, and Kubernetes dashboards appear in
   Grafana.
3. Run a small Bazel build with the configured BEP and remote cache endpoints.
4. Confirm the invocation appears in Hermetiq and the action/cache data is
   visible through Buildbarn.

## Post-installation configuration

Sign in as an administrator and review **Project Settings** for each project:

- user-facing project name and description
- managed Buildbarn namespace and Browser/Grafana URLs
- successful-action, completed-action-log, and output-file processing settings
- analytics and MCP access
- cloud object storage for progress logs and its lifecycle policy
- CAS and bytestream endpoints, instance names, aliases, TLS, and metadata

Project settings are stored in Hermetiq's database. For most installs, configure
them in the UI after installation. No `project-settings.json` file or settings
ConfigMap is required for the initial install.

If you want to automate this configuration instead of entering it manually in
the UI, you can opt in to `bootstrap.projectSettings`. It applies a JSON file
from a ConfigMap on each install and upgrade, and makes the declared settings
read-only in the UI. This option is disabled by default; see
[Declared project settings](charts/hermetiq/README.md#declared-project-settings)
and the [optional starter JSON](custom-values/project-settings.json).

Review settings after adding a Buildbarn namespace or changing public
endpoints. Several settings depend on cluster configuration:

- **Completed Action Log** only receives data when the publisher admits
  Buildbarn workers through `publisher.trustedCalCidrs`; see
  [gRPC authentication](charts/hermetiq/README.md#grpc-authentication) in the
  Hermetiq reference.
- **Execution Log Analysis** decides which builds' cache hits and misses are
  recorded. Builds must upload an execution log; see
  [cache-event analytics](charts/hermetiq/README.md#cache-event-analytics) in the
  Hermetiq reference.
- **Store compressed invocation logs in cloud object storage** needs workload
  identity for the subscriber and API pods (or, for S3-compatible stores,
  access keys from a Secret), egress from those pods to the storage endpoint, and a bucket lifecycle rule you own; see
  [progress log storage](charts/hermetiq/README.md#progress-log-storage).
- **Bytestream URI Host Aliases** in the CAS and bytestream client settings
  must include the external Buildbarn frontend host, for example
  `bb.<your-domain>:443`, on Gateway installs. Hermetiq reads trace profiles,
  test logs, and output files from bytestream URIs that carry the public host
  rather than an internal Service name.
  New installs set this from `hosts.domainBase` when Buildbarn runs in the
  `hermetiq` namespace; see `bootstrap.namespaceBytestreamHostAliases` in the
  [chart reference](charts/hermetiq/README.md#hosts). For other namespaces and
  existing installs, set it in the UI.

For Bazel client examples, start with [`examples/README.md`](examples/README.md).

## Examples and runbooks

| Document | Purpose |
|---|---|
| [`examples/README.md`](examples/README.md) | Bazel integration and runnable project examples |
| [`docs/bazel-client-settings.md`](docs/bazel-client-settings.md) | Sample `.bazelrc` files, the build metadata Hermetiq reads, the flags each feature needs, Bazel retry, timeout, keepalive and build event upload flags, and CI exit codes |
| [`docs/licensing.md`](docs/licensing.md) | Installs without a license, how long an install keeps serving without one, air-gapped licenses, license identity, and moving a license |
| [`docs/sizing-guide.md`](docs/sizing-guide.md) | From workload numbers to starting values for storage, workers, ingest and PostgreSQL |
| [`docs/buildbarn-storage-model.md`](docs/buildbarn-storage-model.md) | Storage sizing, sharding, and eviction model |
| [`docs/buildbarn-storage-operations.md`](docs/buildbarn-storage-operations.md) | Buildbarn storage lifecycle and runbooks |
| [`docs/buildbarn-block-storage.md`](docs/buildbarn-block-storage.md) | Raw block-device deployment guidance |
| [`docs/buildbarn-storage-high-availability.md`](docs/buildbarn-storage-high-availability.md) | Buildbarn storage replication, how clients use surviving copies during a shard outage, and what readiness checks during a rolling restart |
| [`docs/scheduler-handover.md`](docs/scheduler-handover.md) | Upgrading the Buildbarn scheduler without losing its queue, and changing queues and routing without a restart |
| [`docs/how-actions-reach-workers.md`](docs/how-actions-reach-workers.md) | How Buildbarn picks a worker for each remote action, from the basics: platform properties, instance names, size classes and persistent workers |
| [`docs/iscc-size-classes.md`](docs/iscc-size-classes.md) | Initial Size Class Cache design and operations |
| [`docs/bb-clientd.md`](docs/bb-clientd.md) | bb_clientd local cache and lazy Bazel outputs on developer machines |
| [`docs/mcp-authentication.md`](docs/mcp-authentication.md) | MCP chart authentication, resource audiences, and IdP requirements |
| [`docs/mcp-auth0-runbook.md`](docs/mcp-auth0-runbook.md) | Auth0 setup and MCP authentication troubleshooting |
| [`docs/image-integrity.md`](docs/image-integrity.md) | Public signing keys and Cosign verification for charts and container images |
| [`docs/database-upgrade-from-1.0.4.md`](docs/database-upgrade-from-1.0.4.md) | Database migrations, lock waits and post-upgrade checks when upgrading Hermetiq from 1.0.x to 1.1.0 |
| [`docs/migrate-to-1.0.0.md`](docs/migrate-to-1.0.0.md) | Moving an installation from an earlier release to the `1.0.0` chart bundle |

## Shared chart conventions

Hermetiq and Buildbarn expose a common set of deployment controls. Use the
individual chart defaults as the exact contract.

- `global.imageRegistry` rewrites the registry host for images deployed by that
  chart. It does not rewrite third-party dependency charts or `RbeWorker`
  runner images.
- `global.imagePullSecrets` is combined with chart-level `imagePullSecrets`.
- Image `digest` values pin immutable content while retaining readable tags.
- Each newly published chart contains `image-digests.yaml`, an inventory of the
  chart's default images and their registry manifest digests at publication.
  To inspect it, run `helm pull oci://ghcr.io/hermetiq/<chart> --version <version>
  --untar` and open `<chart>/image-digests.yaml`. The inventory includes
  optional images, but excludes dependency charts, worker images and images
  supplied through custom values. Chart publication also sets these digests in
  the packaged default values, so default deployments pull immutable content.
  To use a different image, set its repository, tag and digest together. For a
  tag-only override, explicitly clear its digest, because Kubernetes pulls by
  digest when both are set. Registry mirrors must preserve the pinned digest.
  See [image integrity](docs/image-integrity.md) for verification guidance.
- `commonLabels` and `commonAnnotations` add organizational metadata without
  changing immutable workload selectors.
- `standardLabels.appVersion` opts into the standard application-version label.
- `extraObjects` renders customer-owned Kubernetes objects in the chart's Helm
  context. NetworkPolicy rules remain environment-specific and should be
  reviewed with `helm template`, `kubectl diff`, and server-side dry-run.
- Template expressions are supported only by the values explicitly documented
  as templated. Do not put template expressions in `hosts.*`; several consumers
  use host values verbatim.

For private-registry or air-gapped installations, enumerate and mirror images
from every application and dependency chart plus every worker manifest. Do not
assume `global.imageRegistry` covers the entire stack.

## Upgrading

An installation on a release older than `1.0.0` follows
[Migrating to 1.0.0](docs/migrate-to-1.0.0.md) instead of this section.

When a new chart version is released:

1. Read the release notes on the GitHub Releases page and the chart's
   `artifacthub.io/changes` (`helm show chart oci://ghcr.io/hermetiq/<chart> --version <new-version>`).
2. Compare the new defaults with the version currently deployed.
3. Back up PostgreSQL and assess whether Buildbarn storage changes imply a cold
   cache; see
   [Changes That Flush the Cache](docs/buildbarn-storage-operations.md#changes-that-flush-the-cache).
   Enabling or disabling a PVC-backed store (`iscc`, `fsac`) or changing a
   store's `size`, `storageClassName` or `backend` requires recreating the
   storage StatefulSet; see the
   [storage operations runbook](docs/buildbarn-storage-operations.md#recreate-the-storage-statefulset).
4. Apply both BB Worker Operator CRDs first, then upgrade the operator, Hermetiq,
   and Buildbarn using a tested version combination.
5. Reuse the same custom values files, passed with `--values`, and verify
   every rollout before continuing. Do not use `--reuse-values` to change
   chart version: Helm then drops the new chart's defaults.

**From Hermetiq 1.0.x to 1.1.0.** The Hermetiq upgrade runs one-time database
migrations. Before you start, follow the
[PostgreSQL upgrade guide](docs/database-upgrade-from-1.0.4.md): backup,
partition check, a Helm `--timeout` that covers the schema hook, and the
checks to run afterwards. With the optional BigQuery analytics store, upgrade
Hermetiq first, then apply the module from `hermetiq-v1.1.0` as described in
[Upgrading from contract 1.1.0 (Hermetiq 1.0.4) to 2.1.0](iac/gcp-analytics/README.md#operations).
The Buildbarn chart moves to 1.2.0 and the BB Worker Operator chart to 1.1.0. Apply the
operator's updated CRD before you upgrade it.

**From Hermetiq 1.1.0 to 1.2.0.** The schema hook builds only the indexes the
services need to start. The `database-index-provisioning-<revision>` Job then
builds the analytics indexes in the background; omit `--wait-for-jobs` so the
upgrade doesn't wait for it. See
[Background analytics indexes](charts/hermetiq/README.md#background-analytics-indexes).
If you pin `images.bepNats.bootstrapTag` or `bootstrapDigest`, move it to a
1.2.0 image. ClickHouse analytics is new and off by default. The BigQuery
analytics module is unchanged.

**From Hermetiq 1.2.0 to 1.2.1.** With no license key and
`license.trial.enabled: false`, the API and publisher now exit at startup, so
install a key first; see [Licensing](docs/licensing.md). Upgrading Buildbarn to
1.2.1 restarts every Buildbarn component once, for its new images and Go memory
limits. Storage pods restart one at a time and keep their data. If your values
pin image tags or digests from 1.2.0, remove them.

**From Hermetiq 1.2.1 to 1.3.0.** Cache hits and misses now come from Bazel's
execution log, so builds have to upload one; see
[Cache-event analytics](charts/hermetiq/README.md#cache-event-analytics). If you
upgrade with `--reuse-values`, switch to `--reset-then-reuse-values`, or the
upgrade stops. If your values pin image tags or digests from 1.2.1, remove them.

**From BB Worker Operator 1.1.0 to 1.2.0.** [Apply both CRDs](charts/bb-worker-operator/README.md#crd-lifecycle)
before upgrading. The default local CAS index grows from 200 MiB to 1 GiB.
Check worker storage capacity and plan for generated-config pools to roll.

**From Buildbarn 1.2.1 to 1.3.0.** Upgrading restarts the Buildbarn storage,
scheduler, frontend and worker pods once, for their new images. Storage pods
restart one at a time and keep their data. If your values pin image tags or
digests from 1.2.1, remove them.

If your values turn on `frontend.grpcCacheProxy`, the upgrade stops, because
1.3.0 removed that sidecar. Read
[Moving off grpc-cache-proxy](charts/buildbarn/README.md#moving-off-grpc-cache-proxy)
first: it covers cache analytics, which need Hermetiq 1.3.0, and sign-in.

The upgrade also turns on three features, unless your values set them:
[two copies of every cached item](docs/buildbarn-storage-high-availability.md),
[scheduler handover](docs/scheduler-handover.md) with a second scheduler pod,
and [background learning](docs/iscc-size-classes.md#background-learning) for
worker queues with several size classes. They are easiest to turn on now,
because this upgrade restarts these pods anyway.

- **Upgrade while no builds are running.** The old scheduler can't pass on its
  queue, and items have only one copy while storage restarts.
- **Allow time for storage.** Each storage pod takes at least 40 seconds to
  report ready. With `--wait`, use a `--timeout` that covers all of them, such
  as `20m` for eight.
- **Plan for disk.** The same disks keep items for about half as long. To keep
  today's retention, double the disks or the shards. Items already stored get
  their second copy as builds use them.
- **Let the clients wait for storage.** Clients that send keepalive pings to a
  storage pod that hasn't restarted yet lose their connections. If builds must
  run during the upgrade, add `storage.grpcClient.keepalive: false`, and remove
  it in a second upgrade once every storage pod has restarted.
- **To stay as you are,** set these before you upgrade:

  ```yaml
  storage:
    replication:
      enabled: false
  scheduler:
    handover:
      enabled: false
    sizeClassAnalysis:
      enabled: false # leave this line out if your values turn it on
      maximumQueuedBackgroundLearningOperations: 0
  ```

Releases that can't run a feature keep it off, and the install notes say why:
upstream Buildbarn's images, a single storage pod, storage in a separate
release, `configOverrides` of a file the feature is configured in, or in-cluster
mTLS. The upgrade stops if an `RbeWorker` pins upstream's `bb-worker` image,
which can't use two copies. `helm upgrade --reuse-values` keeps the old
defaults; use `--reset-then-reuse-values` to get the new ones.

Example defaults comparison:

```bash
helm show values oci://ghcr.io/hermetiq/hermetiq \
  --version '<deployed-version>' > /tmp/hermetiq-old-values.yaml
helm show values oci://ghcr.io/hermetiq/hermetiq \
  --version '<new-version>' > /tmp/hermetiq-new-values.yaml
diff -u /tmp/hermetiq-old-values.yaml /tmp/hermetiq-new-values.yaml
```

Hermetiq schema migrations run through the chart's bootstrap job. Consult the
chart README and release notes before changing bootstrap or hook behavior.

## Uninstalling

Uninstall in reverse application order:

```bash
helm -n hermetiq uninstall buildbarn bb-worker-operator hmq
helm -n hermetiq uninstall keda otel vmks nats dragonfly
```

If Dragonfly is operator-managed, delete the `Dragonfly` resource instead of a
nonexistent Helm release.

Helm intentionally leaves external and stateful data behind. Review before
deleting:

- `RbeWorker` objects and the `rbeworkers.bb.hermetiq.com` CRD
- NATS, Buildbarn, and Dragonfly PVCs
- manually created Secrets and externally managed ConfigMaps
- PostgreSQL instances, databases, backups, object-storage buckets, DNS, TLS,
  and Gateway infrastructure

Deleting Buildbarn or NATS PVCs is destructive. PostgreSQL and object storage
are not removed by these commands.

## Getting help

Open an [installation issue](https://github.com/Hermetiq/hermetiq-k8s/issues/new/choose)
with:

- the failing command
- the relevant `helm status`, `kubectl describe`, and container logs
- the chart versions from `helm list -n hermetiq`
- a redacted copy of the applicable values file

Do not include passwords, tokens, license keys, private certificates, or
unredacted Kubernetes Secrets.

## License

- **This repository.** The worker operator and runner network installer source,
  Helm charts, starter values, examples, tools, and runbooks are licensed under
  the [Apache License 2.0](LICENSE).
- **Hermetiq container images.** The Hermetiq application and the prebuilt Buildbarn worker operator image
  are proprietary software distributed under the
  [Hermetiq Software License Agreement](charts/hermetiq/SOFTWARE-LICENSE-AGREEMENT.md),
  packaged with the chart. Installing the
  `hermetiq` chart requires `license.agreement.accepted: true` and a trial or
  purchased
  license key.
- **Buildbarn images.** The upstream Buildbarn components pulled from
  `ghcr.io/buildbarn` are Apache-2.0 open source maintained by the Buildbarn
  project.
