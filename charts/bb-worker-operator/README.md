# BB Worker Operator Helm Chart

Installs the Buildbarn worker operator and the `RbeWorker` and
`RbeWorkerReplacement` custom resource definitions (CRDs).
Use the repository's
[installation guide](https://github.com/Hermetiq/hermetiq-k8s#readme) for the
supported full-stack deployment order. The
[operator source](https://github.com/Hermetiq/hermetiq-k8s/tree/main/operators/bb-worker-operator)
includes the Go controller, API types, and runner network installer.

## Contents

- [Migration guides](#migration-guides)
- [Install](#install)
- [Verify](#verify)
- [CRD Lifecycle](#crd-lifecycle)
  - [Replacing the CRD from scratch](#replacing-the-crd-from-scratch)
- [RbeWorker Pools](#rbeworker-pools)
  - [Configuration modes](#configuration-modes)
  - [Worker images](#worker-images)
  - [Completed-action logger address](#completed-action-logger-address)
  - [FUSE build directories](#fuse-build-directories)
  - [Action networking: localhost only](#action-networking-localhost-only)
  - [Draining actions on termination](#draining-actions-on-termination)
  - [Drain and replace a worker](#drain-and-replace-a-worker)
  - [Docker-capable workers](#docker-capable-workers)
- [KEDA Autoscaling](#keda-autoscaling)
  - [Private pools](#private-pools)
  - [Persistent workers](#persistent-workers) (experimental)
  - [Pausing a pool](#pausing-a-pool)
  - [Scaling to zero](#scaling-to-zero)
  - [Protect busy pods during scale-down](#protect-busy-pods-during-scale-down)
  - [Tuning generated autoscaling](#tuning-generated-autoscaling)
  - [When metrics stop arriving](#when-metrics-stop-arriving)
  - [Diagnose a pool that does not scale](#diagnose-a-pool-that-does-not-scale)
- [Security Context](#security-context)
- [RbeWorker Spec Policy](#rbeworker-spec-policy)
  - [When the operator stops reconciling a pool](#when-the-operator-stops-reconciling-a-pool)
  - [Install-time check](#install-time-check)
- [RBAC Scope](#rbac-scope)
- [Observability](#observability)
- [Local chart development](#local-chart-development)
- [License](#license)

## Migration guides

> [!IMPORTANT]
> For upgrades from a chart version earlier than `1.0.0`, follow the
> [BB Worker Operator migration guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/migrate-to-1.0.0-bb-worker-operator.md)
> before upgrading. It covers CRD updates, worker image changes, and the
> coordinated CDC cutover with worker pools paused.

## Install

The Buildbarn release and its `RbeWorker` pools must share a namespace. FUSE
workers need privileged containers, so if Pod Security Admission enforces a
restrictive policy, allow privileged Pods in that namespace before applying
the worker pools:

```bash
kubectl label namespace hermetiq pod-security.kubernetes.io/enforce=privileged --overwrite
```

Use dedicated worker nodes. A Hermetiq release installed in a separate
namespace can retain `restricted` admission there. Install the
namespace-scoped operator alongside Buildbarn so it reconciles their shared
worker pools.

Start with the
[operator starter values](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/bb-worker-operator-values.yaml),
copied as described in the
[repository setup guide](https://github.com/Hermetiq/hermetiq-k8s#prepare-custom-values).
Run the commands below from inside your copied values directory.

Inspect this release's packaged documentation and defaults before editing the
operator values:

```bash
helm show readme oci://ghcr.io/hermetiq/bb-worker-operator --version 1.1.0
helm show values oci://ghcr.io/hermetiq/bb-worker-operator --version 1.1.0
```

For a namespace-scoped install, set `rbac.mode=namespace` and
`metrics.secure=false` in the values file. Have a cluster administrator apply
the CRDs from the matching release tag. The pinned release below contains
only `RbeWorker`. For [manual replacement](#drain-and-replace-a-worker),
apply both CRDs from a chart that supports it.

```bash
kubectl apply --server-side -f \
  https://raw.githubusercontent.com/Hermetiq/hermetiq-k8s/bb-worker-operator-v1.1.0/charts/bb-worker-operator/crds/bb.hermetiq.com_rbeworkers.yaml
kubectl wait --for=condition=Established crd/rbeworkers.bb.hermetiq.com --timeout=60s
```

Then install the controller in the namespace:

```bash
helm upgrade --install --namespace hermetiq bb-worker-operator \
  oci://ghcr.io/hermetiq/bb-worker-operator \
  --version 1.1.0 \
  --skip-crds \
  --values bb-worker-operator-values.yaml
```

See [RBAC Scope](#rbac-scope) for the remaining namespace-mode requirements.
If the Helm installer can create cluster-scoped resources, the separate CRD
step is optional: omit `--skip-crds` and Helm installs the CRD on the first
install. For later upgrades, apply the updated CRD separately before upgrading
the chart.

Keep the CRD and controller image on the same release. Leave `image.tag` empty
so the image follows the chart's `appVersion`: the CRD is what accepts a field
and the controller is what acts on it, so a controller older than the CRD
silently ignores fields it does not know.

The default image is pinned to its SHA-256 manifest digest, and `image.digest`
takes precedence over `image.tag`. If you override `image.tag`, also set
`image.digest` to that image's digest, or clear it with
`--set-string image.digest=`. See
[image integrity](../../docs/image-integrity.md).

## Verify

```bash
kubectl wait --for=condition=Established crd/rbeworkers.bb.hermetiq.com --timeout=60s
kubectl -n hermetiq rollout status deployment/bb-worker-operator --timeout=120s
kubectl -n hermetiq get rbeworkers
```

`kubectl get rbeworkers` is empty until you apply worker pools, which depend on
the `buildbarn-worker-config` ConfigMap rendered by the Buildbarn chart. Start
from the
[sample worker pools](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/rbeworkers/README.md)
under `rbeworkers/` in your copied values directory. Once pools exist, each
`RbeWorker` reports the Deployment, ConfigMap, and KEDA `ScaledObject` it
manages in its status.

When `podDisruptionBudget.enabled=true`, the chart sets
`unhealthyPodEvictionPolicy: AlwaysAllow`. Node drains can evict an unready
operator Pod even when its healthy Pod budget is exhausted.

Once the CRD is established and the operator Deployment is ready, continue with
[installing Buildbarn and its worker pools](../../README.md#install-buildbarn-and-worker-pools).

## CRD Lifecycle

Both CRDs are cluster-wide even when the operator watches only one namespace.
The chart packages them in its `crds/` directory.

```text
charts/bb-worker-operator/crds/bb.hermetiq.com_rbeworkers.yaml
charts/bb-worker-operator/crds/bb.hermetiq.com_rbeworkerreplacements.yaml
```

For a checkout of the target release, run these commands from the repository
root before upgrading the chart or using `--skip-crds`.

```bash
kubectl apply --server-side -f charts/bb-worker-operator/crds/
kubectl wait --for=condition=Established --timeout=60s \
  crd/rbeworkers.bb.hermetiq.com crd/rbeworkerreplacements.bb.hermetiq.com
```

The following example applies only the `RbeWorker` CRD from release 1.1.0,
which predates worker replacement.

```bash
kubectl apply --server-side -f \
  https://raw.githubusercontent.com/Hermetiq/hermetiq-k8s/bb-worker-operator-v1.1.0/charts/bb-worker-operator/crds/bb.hermetiq.com_rbeworkers.yaml
kubectl wait --for=condition=Established crd/rbeworkers.bb.hermetiq.com --timeout=60s
```

On a **first install**, Helm installs the packaged CRDs before the controller if you omit
`--skip-crds` and the installer has cluster-wide permissions. The
namespace-scoped path in [Install](#install) instead has a cluster administrator
apply the CRDs, then installs the controller with `--skip-crds`.

On an **upgrade**, apply all CRDs from the target chart before upgrading the
controller or applying `RbeWorker` manifests that use new fields. Helm does not upgrade CRDs in
`crds/` during `helm upgrade`, even when the chart contains a newer schema.
If Helm created the CRD on the first install, `kubectl` can stop with a
conflict against the `helm` field manager on `.spec.versions`. The new schema
is meant to replace the old one, so run the same command again with
`--force-conflicts` added.
Keep the chart and CRD at the same version, and leave `image.tag` empty so the
controller follows the chart's `appVersion`. A newer CRD may accept fields
that an older controller cannot act on.

On **uninstall**, Helm leaves the CRD in place. Deleting that CRD also deletes
all `RbeWorker` objects in the cluster, so remove it only when you intend to
retire the API and those worker pools.

A new operator release can change the worker configuration it generates. Each
generated-config pool is then rolled as soon as the new operator reconciles
it, on every pool at once; actions that outlast the pod's termination grace
period are killed (see
[Draining actions on termination](#draining-actions-on-termination)). A pool
with `spec.config.rolloutOnChange: false` is not rolled and picks the new
configuration up when its Pods next restart.

An installation on a chart older than 1.0.0 follows the
[operator migration guide](https://github.com/Hermetiq/hermetiq-k8s/blob/main/docs/migrate-to-1.0.0-bb-worker-operator.md)
instead.

For a rendered install bundle, pass `--include-crds` to `helm template` as shown
in [Local chart development](#local-chart-development); Helm omits CRDs from
its default template output.

### Replacing the CRD from scratch

Updating the CRD in place, as above, is the normal path. To replace it from
scratch instead, delete it and apply the new one. **Deleting the CRD deletes
every `RbeWorker` in the cluster**, and Kubernetes then garbage-collects each
pool's Deployment, generated ConfigMap, and `ScaledObject`, so keep your
`RbeWorker` manifests to re-apply afterward.

```bash
# 1. Stop the controller so it does not react while the API disappears.
kubectl -n hermetiq scale deployment/bb-worker-operator --replicas=0

# 2. Delete the old CRD. This deletes existing RbeWorker objects too.
kubectl delete crd rbeworkers.bb.hermetiq.com --wait=true --ignore-not-found

# 3. Apply the CRD from the release you are installing, and wait for it.
kubectl apply --server-side -f \
  https://raw.githubusercontent.com/Hermetiq/hermetiq-k8s/bb-worker-operator-v1.1.0/charts/bb-worker-operator/crds/bb.hermetiq.com_rbeworkers.yaml
kubectl wait --for=condition=Established crd/rbeworkers.bb.hermetiq.com --timeout=60s

# 4. Upgrade or restart the controller on the same release.
helm upgrade --install --namespace hermetiq bb-worker-operator \
  oci://ghcr.io/hermetiq/bb-worker-operator \
  --version 1.1.0 \
  --skip-crds \
  --values bb-worker-operator-values.yaml
```

Then re-apply your `RbeWorker` manifests.

## RbeWorker Pools

Each `RbeWorker` describes one Buildbarn worker pool. The operator creates an
owned `Deployment`, an owned generated ConfigMap when you use generated config,
and, when autoscaling is enabled, a KEDA `ScaledObject`. The Buildbarn chart's
[sample worker pools](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/rbeworkers/README.md)
are complete `RbeWorker` manifests to copy from, with notes on pod scheduling,
memory sizing, and environment overlays.

### Configuration modes

A pool takes its Buildbarn config in one of two modes:

- `spec.config.generated`: you provide common pool settings such as
  `platformProperties`, `concurrency`, action environment, the virtual build
  directory, and runner user settings, and the operator renders the standard
  worker and runner Jsonnet files.
- `spec.config.files`: for expert use, you provide a ConfigMap that holds the
  complete Jsonnet files and choose `workerConfigPath` and `runnerConfigPath`.

Generated config imports `common.libsonnet` from a same-namespace ConfigMap named
by `spec.config.generated.commonConfigMapName`. That file stays the place for
cluster-wide Buildbarn settings such as storage, the browser URL, message size,
tracing, and diagnostics. The Buildbarn chart renders it as
`buildbarn-worker-config`.

The generated configuration is written for the Buildbarn release in the same
[supported chart bundle](https://github.com/Hermetiq/hermetiq-k8s#supported-chart-bundle),
so run the operator with that Buildbarn chart.

### Worker images

`spec.images.worker` and `spec.images.runnerInstaller` are optional. When they
are unset, the operator uses the `workerImage` and `runnerInstallerImage` keys
of the referenced config ConfigMap. The Buildbarn chart publishes both in
`buildbarn-worker-config`, so worker images follow the Buildbarn release. A
pool that sets neither field reports `SpecInvalid` while that ConfigMap does
not carry the keys. Set the two fields only to run a different build, and
update them in the same change as every Buildbarn upgrade.

### Completed-action logger address

For generated config, set `spec.config.generated.completedActionLoggerAddress`
to the publisher's full address, for example
`bep-nats-pub.hermetiq.svc.cluster.local:50091`. The operator passes it to the
worker container as `BBCAL_ADDRESS`, which the generated Jsonnet reads with
`std.extVar('BBCAL_ADDRESS')`, so the generated Jsonnet carries no
environment-specific endpoint.

An explicit `spec.worker.env` entry named `BBCAL_ADDRESS` takes precedence over
that field and can use `value` or `valueFrom`:

```yaml
spec:
  worker:
    env:
      - name: BBCAL_ADDRESS
        valueFrom:
          configMapKeyRef:
            name: worker-endpoints
            key: completed-action-logger
```

When neither is set, the operator supplies an empty `BBCAL_ADDRESS`, which
disables completed-action logging. Use `spec.worker.env` for the override: the
generated default takes precedence over entries supplied by `envFrom`. Changing
the address in the `RbeWorker` updates the Deployment's pod environment and
triggers a rollout even when `spec.config.rolloutOnChange` is false. If the
address comes from a referenced ConfigMap or Secret, restart the worker Pods
after changing that external value so they receive the new environment.

For `spec.config.files`, the logger configuration and environment stay under
your control. A custom `worker-common.libsonnet` used with generated config
still receives `config.completedActionLoggerAddress` as a string.

### FUSE build directories

A pool that sets `spec.config.generated.virtualBuildDirectory` and
`spec.storage.fuse` runs its build directory on a FUSE mount, which needs the
privileged containers described under [Security Context](#security-context).

#### Cleanup on termination

FUSE-backed workers enable `spec.storage.fuse.cleanupOnTermination` by default.
The operator adds a Kubernetes-native sidecar that stays alive until the worker
and runner containers stop, then lazily unmounts `<workerMountPath>/build`
through a bidirectional mount. This avoids leaving a dead FUSE mount that
prevents kubelet from deleting the worker `emptyDir` and Pod. No sidecar is
added when `spec.storage.fuse` is absent. Set the field to `false` to opt out:

```yaml
spec:
  storage:
    fuse:
      cleanupOnTermination: false
```

The sidecar uses `spec.images.volumeInit` (or the operator's BusyBox default),
runs privileged so the bidirectional unmount reaches the node, and requires
Kubernetes 1.29 or newer. Keep enough pod termination grace time for the main
containers to stop and the sidecar's termination handler to run. Cleanup runs on
the sidecar's termination signal, never in `preStop`, because that hook can
execute before the main containers have stopped. The sidecar logs each cleanup
attempt and any failure.

#### Kernel tunables

A pool with a virtual build directory serves every concurrent action in a Pod
from one FUSE mount, and the Linux defaults for that mount are sized for light
use. Two optional fields under `virtualBuildDirectory.fuse` raise those limits.
The operator leaves both unset by default. The [example FUSE pools](../../custom-values/rbeworkers/README.md#fuse-kernel-tuning)
set both explicitly and document the node prerequisites and how to opt out.

```yaml
spec:
  config:
    generated:
      virtualBuildDirectory:
        # filePoolPath, filePoolSizeBytes, ... as usual
        fuse:
          maximumBackgroundTasks: 1664
          linuxBackingDevInfoTunables:
            max_ratio: "10"
            strict_limit: "0"
```

- `maximumBackgroundTasks` sets the FUSE `max_background` limit: how many
  asynchronous requests, mostly readahead and writeback, the kernel keeps in
  flight for the mount. The kernel default is 12, and once three quarters of the
  limit is queued the kernel throttles further async requests, so a mount shared
  by many concurrent actions stalls reads. The
  [Meroton FUSE worker guidance](https://meroton.com/blog/fuse-guidance/)
  suggests 128 per runner vCPU, so a 13 vCPU runner would use 1664. Buildbarn's
  own documentation of the option suggests roughly 128 per worker thread, which
  here is `concurrency`. Start from whichever is larger, and tune upward if reads
  still stall under sustained concurrency.
- `linuxBackingDevInfoTunables` writes the listed files under the mount's
  `/sys/class/bdi/<major>:<minor>/` directory. `max_ratio: "10"` with
  `strict_limit: "0"` enlarges the mount's share of the kernel write-back cache
  and speeds up random-access writes on large runners.

Before enabling them:

- `strict_limit` exists only on Linux 6.2 and newer. Check the kernel version of
  the nodes that run the pool, for example with
  `kubectl get nodes -o custom-columns=NODE:.metadata.name,KERNEL:.status.nodeInfo.kernelVersion`.
- The worker container must be able to write `/sys`. A privileged worker
  container normally can. Otherwise you can mount the host's `/sys` with
  `spec.pod.extraVolumes` and `spec.worker.extraVolumeMounts`, though Kubernetes
  may still make it read-only depending on the other containers in the Pod. A
  `hostPath` for `/sys` must be allowed by `specPolicy.allowedHostPathPrefixes`
  (see [RbeWorker Spec Policy](#rbeworker-spec-policy)).
- `bb_worker` exits at startup if it cannot write one of the listed files, and
  Kubernetes then restarts it in a crash loop. The operator cannot check the
  node's kernel or `/sys` access. It rejects only names that are not plain sysfs
  file names (lowercase letters, digits, and underscores) and values that are not
  unsigned integers, with reason `SpecInvalid`. Roll the change out to one pool
  first and confirm its workers start and stay healthy.
- The installed CRD must match the chart. Check it with
  `kubectl explain rbeworker.spec.config.generated.virtualBuildDirectory.fuse`:
  if the two fields are not listed, the CRD is behind the controller, so update
  it as described in [CRD Lifecycle](#crd-lifecycle) before applying them.

Setting or changing either field changes the generated worker config and the
Deployment's `bb.hermetiq.com/config-hash` annotation, so that pool's Pods roll
to pick it up.

### Action networking: localhost only

Set `spec.runner.actionNetwork.mode` to `loopback-only` to stop a pool's actions
from opening connections outside the pod. The runner and worker daemons keep
their network access.

```yaml
spec:
  runner:
    actionNetwork:
      mode: loopback-only
  config:
    generated:
      commonConfigMapName: buildbarn-worker-config
      # Keep the pool's other generated settings here.
  images:
    runnerInstaller: us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-runner-network-installer:v1.1.1-<upstream tag>
    # Keep the pool's existing runner image.
```

The default mode, `unrestricted`, leaves the pod exactly as before. Removing the
field or setting `unrestricted` restores the pool's configured behavior.

The field needs the CRD of chart 1.1.0 or later. An older CRD silently prunes the
unknown field and leaves the pool unrestricted, so upgrade the CRD first, as
described under [CRD Lifecycle](#crd-lifecycle), then check that
`kubectl get rbeworker NAME -o jsonpath='{.spec.runner.actionNetwork.mode}'`
prints `loopback-only` and that the `ActionNetworkIsolated` condition appears.

#### Installer image

The upstream installer does not include the launcher, so isolation needs the
variant that each operator release publishes as
`us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-runner-network-installer:vX.Y.Z-<upstream tag>`.
Choose an installer whose runner revision matches the pool's `bb-worker`.
Set `spec.images.runnerInstaller` to the image pinned by index digest. If you
manage the common ConfigMap yourself, you can supply `runnerNetworkInstallerImage`
there as a default. The per-pool setting takes precedence.

Isolated pools never use the ordinary `runnerInstallerImage` key. If neither
source supplies a network installer, the operator reports `ConfigReady=False`
with reason `SpecInvalid` and leaves the Deployment unchanged. An image without
`bb_runner_network` prevents the runner from starting.

#### Requirements

The API server rejects `loopback-only` unless:

- the pool uses `spec.config.generated`, not `spec.config.files`;
- `spec.runner.installerEnabled` is not false;
- `spec.runner.command` and `spec.runner.args` are empty;
- `spec.docker.mode` is `disabled`;
- `spec.pod.hostUsers` is not false, since a user namespace would remap the
  action UID that the rule matches.

The operator repeats those checks, for API servers that still serve an older
CRD, and adds the ones a CRD cannot express. A spec that fails them gets
`ConfigReady=False` with reason `SpecInvalid`, and the Deployment keeps its
current template:

- `spec.config.generated.commonItems` must not replace `worker-common.libsonnet`;
- the action UID must be between 1 and 4294967294, the action GID between 0 and
  4294967294, and the worker container must not run as the action UID;
- `spec.runner.securityContext` must not set `privileged` or
  `allowPrivilegeEscalation` to true, or add capabilities beyond the runner's
  bootstrap set;
- `spec.runner.extraVolumeMounts` must not mount the `bb` volume a second time
  or shadow `/bb` or `/config`;
- `spec.pod.annotations` must not set `bb.hermetiq.com/action-network`. The
  operator sets it on isolated pods so audits can find them.

Pools that wrap the runner command themselves, for example with iptables and
`setpriv` installed by an extra init container, must drop that wrapper when they
switch to this field.

#### How it works

Actions run as `spec.config.generated.runner.runCommandsAs`, or as UID 65534 and
GID 0 when that is unset. The operator writes the credentials into the generated
runner config either way, because without them `bb_runner` would start actions
as its own UID 0, which the rule does not match.

The runner container starts `bb_runner_network` as UID and GID 0 with only
`NET_ADMIN`, `SETPCAP`, `SETUID`, `SETGID` and `KILL`. The operator replaces the
user, group and capabilities in `spec.runner.securityContext` and keeps its other
settings, such as `readOnlyRootFilesystem` and `seccompProfile`. The launcher
then:

1. installs one atomic nftables transaction for IPv4 and IPv6 that rejects every
   packet from a socket the action UID owns unless it leaves through the
   loopback interface. Because it matches the socket owner, it covers TCP, UDP
   and ICMP alike;
2. drops `NET_ADMIN` and `SETPCAP`, clears ambient capabilities and securebits,
   and sets `no_new_privs`;
3. logs `bb_runner_network: rejecting non-loopback egress from UID 65534` and
   execs `bb_runner`, which keeps only `SETUID`, `SETGID` and `KILL` to start
   and cancel actions. Actions have no capabilities.

Missing nftables support, missing setup privileges or a failed rule installation
stop the runner before it accepts work. A container restart replaces only the
launcher's own nftables table.

Actions still reach localhost services and Unix sockets, but not DNS, public
services, cluster services or cloud metadata. A refused UDP or ICMP send fails
at once with `EPERM`, and an IPv4 TCP connect fails at once with
`EHOSTUNREACH`. An IPv6 TCP connect fails with `EACCES` after about a second, at
its first SYN retransmit. The runner keeps DNS and OpenTelemetry under its own
UID. Concurrent actions share the pod's localhost network: this is a pool
policy, not a per-action reading of the Bazel `network` execution property.

#### Status

Changing the mode changes the pod template, so it rolls the pods even when
`spec.config.rolloutOnChange` is false. While isolation is on, the operator sets
the `ActionNetworkIsolated` condition:

- `True`, reason `Isolated`, once the Deployment controller has observed the
  current template and every pod runs it;
- `False`, reason `RolloutInProgress`, while pods from an earlier template
  remain, since they may still run actions without the rule;
- `False`, reason `RolloutFailed`, when old pods remain and the Deployment
  reports `ProgressDeadlineExceeded` or a replica failure.

Until `ActionNetworkIsolated` is `True`, `Ready` is `False` with the same reason
(or `WaitingForReplicas` when the pool has no available replicas). New pods that
are still starting do not hold isolation back, since they cannot run actions
before the launcher has installed the rule, so autoscaler scale-ups leave the
condition `True`. Turning isolation off removes the condition; check that the
Deployment rollout has finished before relying on unrestricted networking.

#### Limits

- Anything listening on the pod's loopback interface, including sidecars, is
  reachable, and so is whatever those services forward to outside the pod.
- The rule filters outgoing packets only. Outside hosts can still tell whether
  an action has opened a listening port, because the port stops answering with
  a reset. Pair isolated pools with a NetworkPolicy that denies ingress.
- Pod Security Admission's `baseline` and `restricted` levels forbid
  `NET_ADMIN`, so isolated pools need a namespace at the `privileged` level or
  an exemption.
- gVisor (GKE Sandbox) does not support nftables. The launcher fails closed
  there: the runner never starts.
- `kubectl exec` sessions and exec probes in the runner container get the
  container's bootstrap capabilities, including `NET_ADMIN`. Restrict
  `pods/exec` on isolated pools.
- The rule applies to the whole pod's network namespace, so extra containers
  that run as the action UID lose egress too.
- The runner daemon stays root, with only `SETUID`, `SETGID` and `KILL`. Set
  `readOnlyRootFilesystem: true` in `spec.runner.securityContext` to limit what
  a compromised daemon could change.

### Draining actions on termination

When a worker Pod is deleted, by a scale-down, a rollout or a node drain,
Kubernetes sends SIGTERM to `bb_worker` and `bb_runner` at the same time.
`bb_worker` then stops asking the scheduler for work, keeps reporting on the
actions it is running, and exits once they finish; an idle worker exits within
seconds. The generated runner config sets `stopGracefully: true`, so
`bb_runner` lets the in-flight action finish instead of aborting it. A custom
`worker-common.libsonnet` supplied through `commonItems` should set it in its
`runnerConfig` too. The FUSE cleanup sidecar waits until both containers have
stopped.

`spec.pod.terminationGracePeriodSeconds`, 60 seconds by default, is what ends
a running action: when it runs out, Kubernetes kills both containers. About a
minute later the scheduler completes the action with `UNAVAILABLE: Worker ...
disappeared while task was executing`, and Bazel retries it. To let actions
finish:

- Set `terminationGracePeriodSeconds` above the longest action you want to
  protect. When Bazel sends no timeout, the scheduler's
  `defaultExecutionTimeout` applies, 1800 seconds in the Buildbarn chart; for
  tests Bazel sends the test's timeout, up to 3600 seconds for `eternal`. A
  long grace period keeps only Pods that are still running something. The
  [sample pools](../../custom-values/rbeworkers/README.md) use 1860 seconds.
- On Karpenter nodes, make the worker NodePools' `terminationGracePeriod` at
  least as long, or node drains cut the grace period short.
- To keep Karpenter consolidation off busy workers altogether, add
  `karpenter.sh/do-not-disrupt: "true"` to `spec.pod.annotations`. KEDA still
  scales the pool down.
- A preStop hook isn't needed. A hook that sleeps only delays the SIGTERM that
  starts the drain, and `bb_worker` tells the scheduler itself that it is
  leaving.

One exception: a terminating worker that cannot reach the scheduler for about
a minute exits even with an action running.

### Drain and replace a worker

Set `scaleDownProtection.schedulerAddress` to the trusted BuildQueueState
endpoint for the pools this operator manages. This makes manual replacement
available automatically for reconciled pools using `spec.config.generated`.
It does not initiate drains or require KEDA, a metrics scrape or
`scaleDownProtection.enabled`. The latter controls
[busy pod protection](#protect-busy-pods-during-scale-down) independently.

```yaml
scaleDownProtection:
  schedulerAddress: scheduler:8984
  # tlsSecretName: operator-scheduler-client
```

Apply [both CRDs](#crd-lifecycle) and use an operator image that supports
replacement before configuring the endpoint. The pinned v1.1.1 image
predates it. For an unreleased build, set `image.tag` and the matching
`image.digest`, or clear the digest. Allow the operator to reach TCP 8984.
For mutual TLS, supply a Secret in the operator namespace containing
`ca.crt`, `tls.crt` and `tls.key`. The scheduler certificate must cover the
configured host. Without a Secret the connection uses plaintext.

**Review the manager's [RBAC scope](#rbac-scope) before upgrading.** A
configured address adds pod eviction permission throughout that scope,
including all namespaces with the default cluster binding. The operator
needs `get` and `list` on pods, `list` on ReplicaSets, `create` on
`pods/eviction`, `get`, `list`, `watch` and `delete` on `rbeworkerreplacements`
and `get`, `patch` and `update` on their status. Supply these permissions
when managing RBAC externally. Restrict request creation to trusted
administrators and workloads. The [RBE Ops API](../hermetiq/README.md#drain-and-replace-a-worker)
uses the shared application ServiceAccount by default.

To replace a single Ready pod, use RBE Ops or submit a namespaced request.
To start a drain, the pool needs two or more desired replicas and a free
scheduler slot on a Ready peer. The operator checks a single scheduler
snapshot, so the queue can have at most 1,024 registered threads. Set `ns`,
`pool` and `pod` to the inspected target.

```bash
ns=buildbarn
pool=worker-linux
kubectl -n "$ns" get pods -l "bb.hermetiq.com/worker=$pool"
pod='<selected-pod-name>'
kubectl -n "$ns" wait --for=condition=WorkerReplacementAvailable "rbeworker/$pool"
worker_uid=$(kubectl -n "$ns" get rbeworker "$pool" -o jsonpath='{.metadata.uid}')
pod_uid=$(kubectl -n "$ns" get pod "$pod" -o jsonpath='{.metadata.uid}')
kubectl -n "$ns" create -f - <<EOF
apiVersion: bb.hermetiq.com/v1
kind: RbeWorkerReplacement
metadata:
  generateName: replace-worker-
spec:
  workerName: "$pool"
  workerUID: "$worker_uid"
  podName: "$pod"
  podUID: "$pod_uid"
EOF
kubectl -n "$ns" get rbeworkerreplacements --watch
```

Keep `leaderElection.enabled: true` (the default). The operator allows one
active replacement per namespace. It rejects competing requests and requests
it could not claim within two minutes. Each request times out after 45
minutes. The operator retains the final status for 24 hours.

The operator verifies ownership and capacity, checks the disruption budget
and asks the scheduler to stop assigning actions to the selected pod.
If a thread reconnects and can take work again, the operator rechecks
capacity and the disruption budget before repeating the drain. It waits
for a complete registration on the expected node and for running actions
to finish. Once all threads are drained and idle, the operator requests
eviction even if the pool has scaled down or the other workers are busy.
Kubernetes still enforces the disruption budget. Success requires a new
Ready pod to register with the scheduler.

If eviction stays blocked until the request times out, the pod can remain
Ready but drained. Check the disruption budget and `status.message`. If the
same pod is still present, submit a new request with its original UID using
the command above. The operator recognizes a fully drained pod, waits for
any remaining actions to finish and retries eviction without starting
another drain. This also works when only one replica remains.

### Docker-capable workers

Docker-capable Bazel actions, such as Testcontainers tests, use
`spec.docker.mode`:

- `dind` adds a privileged Docker-in-Docker sidecar, a shared
  `/var/run/docker.sock`, registry mirrors, and image preloading. It is a
  Kubernetes-native sidecar, so on termination dockerd stops only after the
  runner has drained, and the worker starts once dockerd is ready and images are
  preloaded.
- `sysbox` assumes the runner image starts Docker under a Sysbox runtime and
  already contains `/bb/bb_runner`; the runner installer is disabled by default.
  The nodes need Sysbox installed and the `sysbox-runc` RuntimeClass.

The `testcontainers` and `testcontainers-sysbox` components in the
[sample worker pools](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/rbeworkers/README.md)
are ready-made pools for each mode. Advertise a pool property such as
`pool=testcontainers` or `pool=testcontainers-sysbox`, then route Bazel targets
with matching `exec_properties`.

Bazel test processes should set the Docker environment directly on the test rule,
because Bazel's test wrapper may not preserve worker-injected action environment:

```python
go_test(
    name = "redis_test",
    env = {
        "DOCKER_HOST": "unix:///var/run/docker.sock",
        "TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE": "/var/run/docker.sock",
        "TESTCONTAINERS_HOST_OVERRIDE": "localhost",
    },
    exec_properties = {"pool": "testcontainers"},
)
```

## KEDA Autoscaling

The bundled CRD supports the operator's generated Prometheus scaler plus
additional KEDA features such as cron windows, arbitrary extra triggers,
ScaledObject annotations, fallback behavior, HPA behavior overrides, and scaling
modifiers.

KEDA cron triggers enforce a replica floor during a time window. For example,
this keeps at least eight workers online on weekdays from 6:00 AM to 9:00 AM in
Denver time while still allowing the Prometheus queue-depth trigger to scale
higher when needed:

```yaml
spec:
  replicas: 0
  autoscaling:
    enabled: true
    minReplicas: 0
    maxReplicas: 20
    cooldownPeriodSeconds: 300
    prometheus:
      serverAddress: http://victoriametrics:8428
      instanceNamePrefix: remote-execution
    cron:
      - name: weekday-morning-floor
        timezone: America/Denver
        start: "0 6 * * 1-5"
        end: "0 9 * * 1-5"
        desiredReplicas: 8
```

Keep `start` and `end` distinct. For scale-to-zero outside the window, set
`minReplicas: 0` and use a positive `desiredReplicas` in the cron trigger.

The generated query watches the scheduler queue for the pool's
`config.generated.sizeClass` and `config.generated.instanceNamePrefix`. Set
`autoscaling.prometheus.sizeClass` or `autoscaling.prometheus.instanceNamePrefix`
only to watch a different queue.

For a fully custom KEDA `ScaledObject`, disable operator-managed autoscaling and
replica management:

```yaml
spec:
  manageReplicas: false
```

Omit the `spec.autoscaling` block entirely. The CRD requires
`autoscaling.prometheus` whenever `autoscaling` is present, so
`autoscaling: {enabled: false}` on its own is rejected — if you want to keep the
block for documentation, keep its `prometheus` section too.

With that setting, the operator still manages the worker Deployment template and
config, but it preserves `Deployment.spec.replicas` for an external HPA or KEDA
`ScaledObject`.

### Private pools

A pool serves a single tenant when its workers register under that tenant's
instance name:

```yaml
spec:
  config:
    generated:
      instanceNamePrefix: 3f6c1d2e-8b4a-4c7e-9a1d-5e2f7b9c0a14
      platformProperties:
        - name: pool
          value: private-linux-x86-64
```

`bb_worker` then receives only operations whose instance name starts with the
prefix, compared as whole `/`-separated components. The empty default serves
every instance name. The operator rejects a prefix `bb_worker` would refuse: a
leading, trailing, or repeated `/`, or a component that REv2 reserves (`blobs`,
`uploads`, `compressed-blobs`, `actions`, `actionResults`, `operations`,
`capabilities`). Predeclare the queue in the Buildbarn scheduler with the same
prefix, platform, and size classes, as described under
[Scaling to zero](#scaling-to-zero). A custom `worker-common.libsonnet` supplied
through `commonItems` must copy `config.instanceNamePrefix` onto its runners
itself.

### Persistent workers

> **Experimental.** These fields may change in a future release.

Bazel can keep compilers and other build tools running between actions, which it
calls [persistent workers](https://bazel.build/remote/persistent). A pool does
the same for remote actions when it sets `persistentWorkers`:

```yaml
spec:
  config:
    generated:
      platformProperties:
        - name: pool
          value: persistent-workers
      concurrency: 8
      persistentWorkers: {}
```

It is otherwise a pool like any other. `platformProperties` select its actions,
`instanceNamePrefix` makes it [private](#private-pools), and the generated
queue-depth query scales it.

| Field | Default | |
|---|---|---|
| `maximumCount` | twice the `concurrency` | Persistent workers a pod keeps, busy and idle together. Each tool needs its own. When an action needs one that isn't running, the one that has been idle longest is stopped. |
| `maximumMemorySizeBytes` | no limit | Stops idle persistent workers when all of them together use more memory. Busy ones are never stopped, so keep it below the runner's memory limit. |
| `sessionLeaseDuration` | `60s` | How long persistent workers outlive a `bb_worker` that crashed. At least `10s`. |

They run in the runner container, so size its memory for `maximumCount` of them.

Two things have to be in place outside the RbeWorker:

- **Images.** `bb_worker` and `bb_runner` need to be built from
  [Hermetiq's fork of bb-remote-execution](https://github.com/Hermetiq/bb-remote-execution).
  Upstream's reject the configuration, so the operator reports `SpecInvalid` for
  `buildbarn/bb-worker` and `buildbarn/bb-runner-installer` instead of starting
  Pods that would crash. Use a release that includes
  [bb-remote-execution#49](https://github.com/Hermetiq/bb-remote-execution/pull/49).
  With older ones, actions that are running in a persistent worker fail when
  their Pod is replaced or removed. The released `bb-runner-network-installer`
  contains upstream's `bb_runner`. To combine persistent workers with
  `loopback-only`, [build the network installer](https://github.com/Hermetiq/hermetiq-k8s/tree/main/operators/bb-worker-operator#runner-network-installer)
  with `UPSTREAM_RUNNER_INSTALLER` set to the matching fork's installer.
- **Routing.** Bazel's `--experimental_remote_mark_tool_inputs` adds the platform
  property `persistentWorkerKey` to actions that can use a persistent worker. Its
  value differs between tools, so a pool can't advertise it. The Buildbarn
  chart's `persistentWorkers.enabled` makes the scheduler send these actions to
  `pool=persistent-workers`. Predeclare that queue, with the pool's
  `instanceNamePrefix` if it has one.

A custom `worker-common.libsonnet` supplied through `commonItems` must handle
`config.persistentWorkers` and `runner.persistentWorkers` itself.

The Buildbarn chart's [persistent workers guide](../buildbarn/docs/persistent-workers.md)
covers the whole setup, including the Bazel flags.

### Pausing a pool

Pause a pool on its `RbeWorker`. While `spec.autoscaling.enabled` is true,
`spec.replicas` is ignored: the operator leaves the Deployment's replica count
to KEDA. A pause annotation set directly on the `ScaledObject` does not last
either, because the operator replaces that object's annotations with
`spec.autoscaling.scaledObjectAnnotations` on every reconcile. Set KEDA's
pause annotation there, and remove it again to resume:

```yaml
spec:
  autoscaling:
    scaledObjectAnnotations:
      autoscaling.keda.sh/paused-replicas: "0"
```

A pool without autoscaling stops with `spec.replicas: 0`. With
`spec.manageReplicas: false` the operator sets neither, and you scale the
Deployment or its external scaler yourself.

### Scaling to zero

`minReplicas: 0` (or `idleReplicas: 0`) needs a matching entry in the Buildbarn
scheduler's `predeclaredPlatformQueues`, with the same instance name prefix,
platform properties, and size classes as the pool. Without one, the scheduler
removes the pool's platform queue after the last worker leaves, once
`platformQueueWithNoWorkersTimeout` elapses (15 minutes by default). From then
on it rejects every action for that platform with `No workers exist` before
counting it, so the queue-depth query stays at zero and KEDA never scales the
pool back up. A cron window only restores capacity during the window. Either
predeclare the queue or keep `minReplicas` at 1 or more. The
[sample worker pools](https://github.com/Hermetiq/hermetiq-k8s/blob/main/custom-values/rbeworkers/README.md#scale-up-from-zero)
show the Buildbarn values and how to match them to each pool.

### Protect busy pods during scale-down

A pool with ten running actions might have one busy pod or ten. The queue
trigger sees the same demand in either case. Enable scale-down protection
to keep enough replicas for the pods already running actions and to give
Kubernetes a preference for deleting idle pods first. Both features are off
by default.

#### Enable the operator

Apply the [updated CRD](#crd-lifecycle) and use an operator image built with
this feature. The pinned v1.1.1 image predates the new flags. When testing
an unreleased image, set `image.tag` and its matching `image.digest`, or
clear the digest to use the tag.

Merge these operator chart values into your release. The example uses the
scheduler in the operator's namespace and VictoriaMetrics.

```yaml
scaleDownProtection:
  enabled: true
  schedulerAddress: scheduler:8984
  # tlsSecretName: operator-scheduler-client
metrics:
  vmServiceScrape:
    enabled: true
    interval: 15s
```

- Use the scheduler's **BuildQueueState** endpoint. All opted-in pools
  under one operator must use that scheduler. If the Buildbarn scheduler
  NetworkPolicy is enabled, allow the operator to reach TCP 8984. The chart's
  `scheduler.networkPolicy.additionalClientPeers` also admits clients on
  8982. Use a separate ingress rule if only 8984 should be reachable.
- For mutual TLS, set `tlsSecretName` to a Secret in the operator namespace
  containing `ca.crt`, `tls.crt` and `tls.key`. The certificate presented by
  the scheduler must cover the host in `schedulerAddress`. Restart the
  operator when rotating the Secret. Without a Secret the connection uses
  plaintext. Restrict access to trusted clients.
- In addition to the [worker replacement permissions](#drain-and-replace-a-worker)
  that come with the scheduler address, scale-down protection requires
  `patch` on pods for deletion costs. Supply this permission separately for
  external RBAC or Kustomize. Worker pods need no Kubernetes credentials.
- Scrape the operator's `/metrics` into the **same Prometheus-compatible
  backend and tenant** as the KEDA queue trigger. For Prometheus Operator
  use `metrics.serviceMonitor` in place of `metrics.vmServiceScrape`.
  See [Observability](#observability) for scrape authorization. Verify the
  target is up before enabling a pool. OTLP export alone is insufficient.

#### Enable a pool

Merge this field into an existing autoscaled `RbeWorker` that uses
`spec.config.generated`. Keep its Prometheus settings and platform properties.

```yaml
spec:
  autoscaling:
    enabled: true
    scaleDownProtection: true
```

The operator polls BuildQueueState every 15 seconds. It checks each pod's
Deployment and ReplicaSet ownership and groups scheduler threads by pod and
node. After all expected threads have been idle for 30 seconds, it sets
`controller.kubernetes.io/pod-deletion-cost` to `-100` on that pod. A
running action or incomplete observation restores `100` on the next poll.
A scheduler error protects all observed pods. Custom worker configuration
must preserve the generated pod, node and thread identifiers. Leave deletion
costs out of the pod template.

A second KEDA Prometheus trigger requests one replica per protected pod
(`AverageValue` threshold `1`). The HPA uses the largest recommendation
across triggers, subject to its configured limits and stabilization.
Unscheduled, terminating and completed pods do not count. The floor cannot
exceed the Deployment's desired size, so temporary rollout surges do not
drive scale-up. A pool at zero exports zero. Missing samples for 90 seconds
raise a scaler error. If using [fallback](#when-metrics-stop-arriving),
choose `currentReplicas` or `currentReplicasIfHigher`. Composite
`scalingModifiers` replace independent triggers and are incompatible.

Check that `bb_worker_operator_busy_pods{pool_namespace="buildbarn",pool="worker-linux"}`
returns a value in the pool's metrics backend, substituting your namespace
and pool. The trigger selects the pool UID to isolate recreated pools.
Inspect the costs and the KEDA trigger with these commands.

```sh
kubectl -n buildbarn get pods -l bb.hermetiq.com/worker=worker-linux \
  -o 'custom-columns=NAME:.metadata.name,COST:.metadata.annotations.controller\.kubernetes\.io/pod-deletion-cost'
kubectl -n buildbarn describe scaledobject worker-linux
```

[Kubernetes deletion costs](https://kubernetes.io/docs/concepts/workloads/controllers/replicaset/#pod-deletion-cost)
are a preference within a ReplicaSet. Assignments can change between polls,
and pod readiness affects deletion order. Rollouts, node drains, explicit
deletions and forced scaling can still interrupt work. Keep the
[termination grace period](#draining-actions-on-termination) long enough for
actions to finish.

To turn this off, remove `spec.autoscaling.scaleDownProtection` from each
pool first. Wait for the extra trigger and operator-managed pod annotations
to disappear before disabling the chart setting. The operator leaves
manually assigned deletion costs alone.

### Tuning generated autoscaling

Each `RbeWorker` with `autoscaling.enabled: true` gets a KEDA `ScaledObject`
whose Prometheus trigger measures queued-or-executing tasks for that pool's
platform:

```text
tasks_scheduled_total - tasks_executing_duration_seconds_count
```

Set `prometheus.threshold` to the pool's
`config.generated.concurrency`: the metric is work items and the threshold is
work items per replica. The generated query smooths the result with
`avg_over_time(...[queryWindow:queryResolution])`.

| Setting | Controls | Use it when |
|---|---|---|
| `prometheus.queryWindow` | Signal smoothing and therefore the target size seen by HPA | The queue is noisy and some underestimation is acceptable |
| `prometheus.queryResolution` | Subquery step within the smoothing window | The window needs more or fewer samples |
| `advanced...scaleUp.stabilizationWindowSeconds` | Minimum recommendation observed during the window | Short spikes should be ignored entirely |
| `advanced...scaleUp.policies` | Rate at which replicas may be added | The pool should climb more gradually |
| `advanced...scaleUp.selectPolicy` | Whether the larger or smaller policy wins | Normally `Max` for responsive scale-up |
| `pollingIntervalSeconds` | KEDA query frequency | Faster reaction is worth more query load |

To slow the climb without changing the eventual replica target, tune
`scaleUp.policies`. Increasing `queryWindow` is not a pure throttle: averaging
a sudden queue spike understates the backlog and can make HPA converge on too
few workers. A nonzero scale-up stabilization window delays all scale-up after
an idle recommendation because HPA chooses the minimum recommendation in that
window.

The defaults intentionally favor fast scale-up and conservative
scale-down:

| Setting | Default |
|---|---|
| `queryWindow` | `1m` |
| `queryResolution` | `15s` |
| `scaleUp.stabilizationWindowSeconds` | `0` |
| `scaleUp.selectPolicy` | `Max` |
| `scaleUp.policies` | 8 pods/15s and 100%/15s |
| `pollingIntervalSeconds` | `30` |
| scale-down | cooldown plus `Min` of 2 pods or 50% per 60s |

Queued tasks already block a client, while an early scale-up costs only the
additional pods until conservative scale-down reclaims them. Preserve that
asymmetry unless node or license capacity requires stricter pacing.

Example rate-limited scale-up:

```yaml
spec:
  autoscaling:
    pollingIntervalSeconds: 10
    prometheus:
      threshold: "11" # match config.generated.concurrency
      queryWindow: 1m
    advanced:
      horizontalPodAutoscalerConfig:
        behavior:
          scaleUp:
            stabilizationWindowSeconds: 0
            selectPolicy: Max
            policies:
              - type: Pods
                value: 4
                periodSeconds: 30
              - type: Percent
                value: 50
                periodSeconds: 30
          scaleDown:
            stabilizationWindowSeconds: 900
            selectPolicy: Min
            policies:
              - type: Pods
                value: 2
                periodSeconds: 60
```

With `Max`, the absolute policy governs small pools and the percentage policy
allows larger pools to grow faster. Remove the percentage policy for a hard
replica-per-period cap. Before pacing more aggressively, check whether pending
Pods are actually waiting for cluster autoscaler node provisioning; HPA cannot
remove that bottleneck.

### When metrics stop arriving

The generated query returns no data, rather than zero, when the scheduler's
counters for the pool's queue are missing. The Buildbarn scheduler creates
those counters at zero when it creates the queue, at startup for a
predeclared queue and otherwise when the pool's first worker registers, and
keeps them until it restarts. Missing counters therefore mean that the metrics
store is not receiving the scheduler's metrics, for example because its disk
is full or read-only, or that the queue does not exist yet. The generated
trigger sets KEDA's `ignoreNullValues: "false"`, so KEDA counts no data as a
scaler error instead of an empty queue, and does not scale the pool down.
Without a fallback the pool keeps its current size. With
`autoscaling.fallback`, once more than `failureThreshold` reads in a row have
failed, KEDA scales the pool to the fallback size. From KEDA 2.19 on, that
includes a pool at zero:

```yaml
spec:
  autoscaling:
    fallback:
      failureThreshold: 3
      replicas: 20
      behavior: currentReplicasIfHigher
```

`behavior` needs KEDA 2.17 or later. With `currentReplicasIfHigher`, a pool
that is already larger than `replicas` keeps its size. KEDA's default,
`static`, sets the pool to exactly `replicas`, and can shrink a busy pool
while metrics are missing. The fallback ends at the first read that returns
data.

After a scheduler restart, a pool at zero whose queue is not predeclared has
no counters until a worker registers. With a fallback set and KEDA 2.19 or
later, KEDA starts `replicas` workers for it. The first one to register
creates the queue, the query reads zero again, and the pool returns to zero
after `cooldownPeriodSeconds`. Predeclare the queue, as described under
[Scaling to zero](#scaling-to-zero), or keep `replicas` small for such pools.

Set `autoscaling.prometheus.extraMetadata.ignoreNullValues: "true"` to restore
KEDA's default for a pool. A custom `autoscaling.prometheus.query` keeps KEDA's
default unless `extraMetadata` sets it.

### Diagnose a pool that does not scale

```bash
kubectl -n hermetiq get hpa
kubectl -n hermetiq describe scaledobject <worker-name>
kubectl -n hermetiq get scaledobject <worker-name> \
  -o jsonpath='{.spec.triggers[0].metadata.query}'
```

If the HPA target is above threshold but replicas stay flat, inspect scale-up
stabilization and `selectPolicy`. If the target itself remains unexpectedly
low, run the generated query both with and without `avg_over_time(...)`; a
large difference means the smoothing window is hiding the backlog.

If the `ScaledObject` reports `Fallback` as `True`, or events show
`KEDAScalerFailed` with an empty result, the generated query returned no data.
Run it against the metrics store: an empty answer means the scheduler's
counters are not arriving. See
[When metrics stop arriving](#when-metrics-stop-arriving).

## Security Context

The manager pod meets the Pod Security Standards `restricted` profile and the
CIS Kubernetes Benchmark v2.0.1 securityContext recommendations:
- UID/GID 65532, the image's distroless nonroot user
- `seccompProfile: RuntimeDefault`
- `allowPrivilegeEscalation: false` and `privileged: false`
- `readOnlyRootFilesystem: true`
- all capabilities dropped

On OpenShift, set `podSecurityContext.runAsUser` and
`podSecurityContext.runAsGroup` to `null` so the `restricted-v2` SCC can assign
them.

The worker pods the operator creates are configured on each `RbeWorker`. FUSE
build directories and Docker-in-Docker need privileged containers, while the
manager Pod keeps its restricted security context. The shared ConfigMap,
scheduler address, and generated queue query assume workers run in the
Buildbarn namespace, as described in [Install](#install).

## RbeWorker Spec Policy

The operator creates worker Deployments and `ScaledObject`s with its own
credentials, so anyone who can edit an `RbeWorker` could otherwise use them to
run pods with privileges they do not have. An `RbeWorker` whose spec goes
beyond `specPolicy` gets `Ready=False` with reason `SpecInvalid`.

These are always allowed: privileged worker and runner containers, FUSE at
`/dev/fuse`, and the operator's own volume-init, fuse-cleanup and Docker
containers. Use namespace Pod Security admission to limit those further. An
`RbeWorker` can never run as the operator's own ServiceAccount, and `hostPath`
paths containing `..` are always refused.

| Value | Default | Allows |
| --- | --- | --- |
| `specPolicy.allowedPodServiceAccounts` | `[]` | `spec.pod.serviceAccountName` values besides `default`. Mounting a ServiceAccount token, with `automountServiceAccountToken: true` or a projected `serviceAccountToken` volume, also needs the pod's ServiceAccount listed, including `default`. `"*"` allows any. |
| `specPolicy.allowPrivilegedExtraContainers` | `false` | `privileged: true`, `capabilities.add`, or a non-default `procMount` in `spec.pod.extraContainers` and `extraInitContainers`. |
| `specPolicy.allowedHostPathPrefixes` | `[/mnt/stateful_partition/kube-ephemeral-ssd]` | Node paths for `hostPath` volumes in `spec.pod.extraVolumes`, `spec.storage.workerVolume`, `spec.storage.casVolume` and `spec.docker.dind.storageVolume`, and a `spec.storage.fuse` device other than a `CharDevice` at `/dev/fuse`. A prefix matches itself and the paths below it, by whole path components. |
| `specPolicy.allowedClusterTriggerAuthentications` | `[]` | KEDA `ClusterTriggerAuthentication` names that `spec.autoscaling.prometheus.authenticationRef` and `additionalTriggers[].authenticationRef` may reference. `"*"` allows any. Namespaced `TriggerAuthentication` references are always allowed. |
| `specPolicy.checkExistingRbeWorkers` | `true` | Fails `helm install` and `helm upgrade` when existing `RbeWorker` objects would stop reconciling. See [Install-time check](#install-time-check). |

The default `hostPath` prefix is where GKE mounts ephemeral local SSDs, which
pools use for a node-local CAS cache. Set it to `[]` to refuse every
`hostPath`, or replace it with your own node layout:

```yaml
specPolicy:
  allowedHostPathPrefixes:
    - /mnt/disks/ssd0
```

The chart passes these settings to the manager as environment variables
(`ALLOWED_POD_SERVICE_ACCOUNTS`, `ALLOW_PRIVILEGED_EXTRA_CONTAINERS`,
`ALLOWED_HOST_PATH_PREFIXES`, `ALLOWED_CLUSTER_TRIGGER_AUTHENTICATIONS`) rather
than flags, and sets `POD_SERVICE_ACCOUNT` so the operator knows its own
ServiceAccount.

To size the policy, list what your pools actually use and narrow each value to
that:

```bash
kubectl get rbeworkers -A -o json | jq -r '.items[] |
  "\(.metadata.namespace)/\(.metadata.name)\tsa=\(.spec.pod.serviceAccountName // "default")\thostPaths=\([.spec.storage.casVolume, .spec.storage.workerVolume, .spec.docker.dind.storageVolume, (.spec.pod.extraVolumes // [])[]] | map(select(. != null) | .hostPath.path // empty) | join(","))"'
```

### When the operator stops reconciling a pool

The operator stops reconciling an `RbeWorker` in two cases. It sets
`Ready=False` and leaves that pool's existing Deployment and `ScaledObject` as
they are, so running workers keep running and autoscaling, but changes to the
`RbeWorker` do not reach them:

- **`SpecInvalid`**: the spec asks for something the policy above does not
  allow, such as a `hostPath` CAS volume outside the allowed prefixes.
- **`NameConflict`**: a Deployment, generated ConfigMap or `ScaledObject` with
  the pool's name exists but is not controlled by this `RbeWorker`, or
  `spec.config.generated.commonConfigMapName` is `<name>-config`. Objects the
  operator created already carry the right owner reference. A conflict usually
  means the `RbeWorker` was deleted with `--cascade=orphan` and recreated.

### Install-time check

To catch both before they happen, `helm install` and `helm upgrade` list the
`RbeWorker` objects the operator watches and fail with each problem and the
fix, for example:

```text
Error: execution error at (bb-worker-operator/templates/validate.yaml:31:4): bb-worker-operator would stop reconciling these existing RbeWorkers:
  - buildbarn/worker-cas: spec.storage.casVolume.hostPath.path "/mnt/disks/ssd0/cas" needs a covering entry in specPolicy.allowedHostPathPrefixes
```

Widen `specPolicy` or fix the `RbeWorker` objects, then rerun the command. To
see the result without changing anything, render against the cluster first:

```bash
helm template bb-worker-operator oci://ghcr.io/hermetiq/bb-worker-operator \
  --version 1.1.0 --namespace hermetiq --dry-run=server \
  --values bb-worker-operator-values.yaml > /dev/null
```

The check reads the cluster through Helm's `lookup`, so it needs permission to
list `RbeWorker` objects in the watched scope and to get Deployments,
ConfigMaps and `ScaledObject`s in their namespaces. It does nothing under
`helm template` without `--dry-run=server`, or under GitOps tools that render
charts client-side, such as Argo CD. In those setups run the command above from
a workstation before syncing. Set `specPolicy.checkExistingRbeWorkers=false` to
skip it.

## RBAC Scope

By default, the operator watches all namespaces and uses a manager
`ClusterRole` and `ClusterRoleBinding`:

```yaml
rbac:
  mode: cluster
```

For an install managed entirely within one namespace, use:

```yaml
rbac:
  mode: namespace
metrics:
  secure: false
```

This renders a manager `Role`/`RoleBinding`, a leader-election
`Role`/`RoleBinding`, and namespaced RbeWorker admin/editor/viewer Roles. It
omits all ClusterRoles and ClusterRoleBindings. The manager automatically
watches only the release namespace (honoring `namespaceOverride`); an explicit
`watchNamespace` must match. Secure metrics uses the cluster-scoped
`TokenReview` and `SubjectAccessReview` APIs, so namespace mode requires
`metrics.secure=false` or disabling the metrics endpoint. To disable it, set
`metrics.enabled=false` and `metrics.service.enabled=false`, plus any enabled
scrape resources. With HTTP metrics, control access through your cluster's
network policy or monitoring setup.

`watchNamespace` renders as `--watch-namespace`, which the chart's default
image accepts. An image selected through `image.tag` and `image.digest` must
accept it too, or the manager exits with `flag provided but not defined`.

`rbac.managerBindingMode` applies in cluster mode. Its `namespace` option binds a **ClusterRole** within one namespace and still
creates other cluster-scoped RBAC resources. Use `rbac.mode=namespace` when
the installer cannot create ClusterRoles. In cluster mode, setting
`watchNamespace` narrows the watch without narrowing the grant.

To manage `RbeWorker` resources across several namespaces, keep
`rbac.mode=cluster`, `rbac.managerBindingMode=cluster`, and `watchNamespace`
empty. The operator watches one namespace or all namespaces, not an arbitrary
list of namespaces. Each `RbeWorker` must still share a namespace with the
Buildbarn installation it uses.

Switching an existing release to namespace mode removes its old ClusterRoles
and ClusterRoleBindings, so that upgrade requires permission to delete them.
Both CRDs need cluster-level installation. A platform team can install them
separately before a namespace-scoped chart install.

To manage all RBAC outside the chart, set `rbac.create=false` and supply
`serviceAccount.name`.

## Observability

The controller exposes secure controller-runtime metrics on port `8443` by
default and can export operator-owned metrics and logs with OTLP:

```yaml
otel:
  metrics:
    enabled: true
  logs:
    enabled: true
  endpoint: otel-collector.observability.svc.cluster.local:4317
  insecure: true
  resourceAttributes: service.namespace=buildbarn,deployment.environment=prod
```

`otel.serviceName` sets the exported service name and defaults to the Helm
fullname.

With OTLP metrics enabled, `bb_worker_operator_pool_min_replicas` reports the
configured `minReplicas` for each successfully reconciled, autoscaled pool
using generated configuration. It excludes cron floors. A zero is an explicit
minimum of zero. Treat a missing series as unknown. This gauge is available
only through OTLP.

`metrics.serviceMonitor.enabled` and `metrics.vmServiceScrape.enabled` are
available for clusters that install the Prometheus Operator or VictoriaMetrics
Operator CRDs.

The chart does not create ConfigMaps or Secrets consumed by the controller.
If `metrics.cert.existingSecret` or another externally supplied Secret changes,
change a value under `podAnnotations` in the operator values file on the next
Helm upgrade to restart the controller, for example:

```yaml
podAnnotations:
  hermetiq.com/external-secret-revision: "2026-09-30-1"
```

With `metrics.secure=true`, the default, the metrics endpoint rejects
unauthenticated scrapes with `401`. Both scrape objects therefore send the
scraping pod's ServiceAccount token by default through
`metrics.<scrape>.bearerTokenFile`, and that ServiceAccount must be bound to
the ClusterRole created by `rbac.metricsReader.create`. Use
`metrics.<scrape>.authorization` to supply a different credential, or set
`bearerTokenFile: ""` to scrape without one.

## Local chart development

OCI releases are the supported customer path. From the repository root,
contributors can render the checked-out chart, including its CRD, with:

```bash
helm lint ./charts/bb-worker-operator
helm template bb-worker-operator ./charts/bb-worker-operator \
  --namespace hermetiq \
  --include-crds
```

## License

The chart and operator source are licensed under Apache 2.0. See the packaged
`LICENSE` file. The prebuilt operator image pinned by this chart is proprietary
software distributed under the
[Hermetiq Software License Agreement](https://github.com/Hermetiq/hermetiq-k8s/blob/main/charts/hermetiq/SOFTWARE-LICENSE-AGREEMENT.md).
