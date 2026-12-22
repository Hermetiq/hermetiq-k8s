# BB Worker Operator

This [Apache 2.0](LICENSE) Go module manages Buildbarn worker pools on Kubernetes.
For installation and upgrades, use the [Helm chart guide](../../charts/bb-worker-operator/README.md).
The [samples](config/samples/) show how to configure a pool.

## Development

Run these commands from `operators/bb-worker-operator` with the Go version in
[`go.mod`](go.mod). Make installs the build tools and Kubernetes test binaries
in `bin/`. Unit tests use a local API server and etcd through envtest.

```sh
make lint-config lint
make check-crd
make test
make build
```

The controller binary is written to `bin/manager`. Run
`make test-runner-network-kernel` with Docker to exercise the Linux network
rules. For end-to-end tests, add the `e2e` label to an operator pull request.
Buildkite creates and removes a dedicated Kind cluster.

### Updating the RbeWorker API

Edit the Go types and Kubebuilder markers under [api/v1](api/v1/). Regenerate
the manifests and DeepCopy methods, then copy the generated CRD into the
chart. Commit both copies together.

```sh
make manifests generate
cp config/crd/bases/bb.hermetiq.com_rbeworkers.yaml ../../charts/bb-worker-operator/crds/
make check-crd
```

`make check-crd` generates a fresh schema in a temporary directory and compares
it with both checked-in copies. It leaves the working tree untouched.

The [ScaledObject test fixture](config/test/keda_scaledobjects.yaml) comes
from the [KEDA 2.19.0 chart](https://github.com/kedacore/charts/tree/v2.19.0/keda)
under [Apache 2.0](https://github.com/kedacore/charts/blob/v2.19.0/LICENSE).
The fixture omits Helm template directives so envtest can load it directly.

## Release image digests

The [operator chart](../../charts/bb-worker-operator/values.yaml) pins the
controller image by digest. For pools using `loopback-only`, set
`spec.images.runnerInstaller` to the [launcher-enabled installer](#installer-image).
Use the signed image index digest so the runtime can select the right architecture.

## RbeWorker CRD

`RbeWorker` manages one Buildbarn worker pool per custom resource. The operator
creates an owned `Deployment`, an owned generated ConfigMap when using generated
config, and an optional KEDA `ScaledObject`.

These objects take their names from the RbeWorker: Deployment `<name>`,
ConfigMap `<name>-config` and ScaledObject `<name>`. The operator changes an
existing object with one of those names only when this RbeWorker is its
controller owner. Otherwise it leaves the object untouched and sets
`Ready=False` with reason `NameConflict`; rename the RbeWorker or remove the
other object. Objects the operator created already carry that owner reference,
so in-place operator upgrades need no action. Deleting an `RbeWorker` with
`--cascade=orphan` and recreating it gives the new CR a different `UID`, so
those orphaned objects will hit `NameConflict` until they are deleted or their
controller `ownerReferences` are updated.

Config has two modes:

- `spec.config.generated`: users provide common pool settings such as
  `platformProperties`, `concurrency`, action environment, virtual build
  directory, and runner user settings. The operator renders standard worker and
  runner Jsonnet files.
- `spec.config.files`: expert users provide a ConfigMap containing the full
  Jsonnet files and choose `workerConfigPath` and `runnerConfigPath`.

Generated config imports `common.libsonnet` from a same-namespace ConfigMap
referenced by `spec.config.generated.commonConfigMapName`. That file remains the
right place for cluster-wide Buildbarn settings such as storage, browser URL,
message size, tracing, and diagnostics.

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
    # Optional: overrides the common ConfigMap's runnerNetworkInstallerImage.
    runnerInstaller: REGISTRY/bb-runner-network-installer:VERSION@sha256:DIGEST
    # Keep the pool's existing runner image.
```

The default mode, `unrestricted`, leaves the pod exactly as before. Removing the
field or setting `unrestricted` restores the pool's configured behavior.

The field needs the CRD from this release. An older CRD silently prunes the
unknown field and leaves the pool unrestricted, so upgrade the CRD first (for
the on-prem Helm chart, its copy of the CRD), then check that
`kubectl get rbeworker NAME -o jsonpath='{.spec.runner.actionNetwork.mode}'`
prints `loopback-only` and that the `ActionNetworkIsolated` condition appears.

#### Installer image

The upstream installer does not include the launcher, so isolation needs the
variant built from `Dockerfile.runner-installer`. Each operator release
publishes it as
`us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-runner-network-installer:vX.Y.Z-<upstream tag>`;
use the one whose upstream tag matches the pool's `bb-worker`. The operator uses
`spec.images.runnerInstaller` when it is set, and otherwise the common
ConfigMap's `runnerNetworkInstallerImage` key. It never falls back to
`runnerInstallerImage`: when neither is set it reports `ConfigReady=False` with
reason `SpecInvalid` and leaves the Deployment unchanged. The operator does not
pull or inspect the image. An image without `bb_runner_network` stops the runner
from starting, so the pool never becomes Ready.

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

#### Build the compatible installer

The variant preserves the upstream `bb_runner` binary: its Go wrapper invokes
the original upstream installer into a private staging directory, adds the static
launcher, and publishes the `installed` marker only after both executables are
in place. Installation runs as UID/GID 65534 with all capabilities dropped and a
read-only root filesystem, just like the existing installer init container.

The installer must carry the same upstream runner revision as the worker fleet,
because changing it also changes `bb_runner` and its worker/scheduler protocol
version. `Dockerfile.runner-installer` pins that upstream as
`UPSTREAM_RUNNER_INSTALLER`, by tag and image index digest. When using a different
runner build, override this pin to match the worker. The Makefile checks that
the upstream image has both a tag and a digest. The image records the upstream reference and the
operator commit in its `org.opencontainers.image.base.name` and
`org.opencontainers.image.revision` labels.

Releases publish the installer automatically (see
[Release image digests](#release-image-digests)). Each architecture is built on
its own, then the two images are combined into one index, which is copied to
the public registry by digest and signed. No RUN step executes on the target
platform, so this needs neither emulation nor a multi-platform builder. To build
it yourself:

```bash
# Compile both static binaries for Linux amd64 and arm64 without building images.
make runner-network-build
# RUNNER_NETWORK_ARCHES can select additional Go Linux architectures.

# Build and load one architecture for local qualification.
make runner-installer-image \
  RUNNER_INSTALLER_IMG=bb-runner-network-installer:local-test \
  RUNNER_INSTALLER_PLATFORM=linux/amd64

# Push both Linux architectures to another registry, for example a mirror.
make runner-installer-image-push \
  RUNNER_INSTALLER_IMG=REGISTRY/bb-runner-network-installer:VERSION
```

`UPSTREAM_RUNNER_INSTALLER=<repository>:<tag>@sha256:<index digest>` overrides
the pin for a one-off build, such as a fleet still on an older Buildbarn
release. Use an upstream image index that contains every requested platform; an
architecture-specific digest cannot supply another architecture. Use the
published image's index digest in the RbeWorker or in the common ConfigMap's
`runnerNetworkInstallerImage` key.

The kernel tests check the launcher's nftables rule, capability drop and packet
behavior: actions are refused over TCP, UDP and ICMP to IPv4 and IPv6 hosts in
another network namespace, while the daemon reaches the same hosts and actions
reach loopback. They run in throwaway Docker containers and a throwaway internal
network, and Buildkite runs them on operator changes.

```bash
make test-runner-network-kernel
```

Set `RUNNER_NETWORK_KERNEL_TEST_IPV6=0` where the Docker host has no IPv6.

The local smoke test exercises the real installer and runner, including IPv4/IPv6
TCP/UDP isolation, localhost access, daemon connectivity, repeated startup,
deadline cancellation, and actual OTLP span export. It uses an isolated internal
Docker network and does not contact a Kubernetes cluster:

```bash
python3 test/runnernetwork/smoke.py \
  --installer-image bb-runner-network-installer:local-test \
  --runner-image RUNNER_IMAGE_AT_DIGEST
```

Repeat `--runner-image` to qualify multiple runner images. Test each image
architecture on a compatible local Docker runtime before deploying it; the
smoke test defaults to `--platform linux/amd64` and also accepts `linux/arm64`.

### Completed-action logger address

For generated config, set `spec.config.generated.completedActionLoggerAddress`
to the publisher's full address, for example
`bep-nats-pub.hermetiq.svc.cluster.local:50091`. The operator supplies this value
to the worker container as `BBCAL_ADDRESS`; generated Jsonnet reads it with
`std.extVar('BBCAL_ADDRESS')`. Existing manifests keep working, and generated
Jsonnet no longer contains the environment-specific endpoint.

When upgrading from an operator that embeds the address, first add
`BBCAL_ADDRESS` to `spec.worker.env` with the current address (or an empty value
for disabled logging), and let that pod rollout finish before upgrading the
operator. Generated ConfigMaps are updated in place; this staging ensures an
old pod can still restart successfully after its Jsonnet starts reading the
environment. After the upgrade, the explicit entry can be removed to use the
existing `completedActionLoggerAddress` field again.

An explicit `spec.worker.env` entry named `BBCAL_ADDRESS` takes precedence over
that field and can use either `value` or `valueFrom`:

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
disables completed-action logging. Use `spec.worker.env` for this override;
the generated default takes precedence over entries supplied by `envFrom`.
Changing the address in the CR updates the Deployment's pod environment and
triggers a rollout even when `spec.config.rolloutOnChange` is false. If the
address comes from a referenced ConfigMap or Secret, restart the worker pods
after changing that external value so they receive the new environment.

For `spec.config.files`, the operator leaves the logger configuration and
environment under your control. Custom `worker-common.libsonnet` implementations
used with generated config still receive `config.completedActionLoggerAddress`
as a string.

### FUSE cleanup on termination

FUSE-backed workers enable `spec.storage.fuse.cleanupOnTermination` by default.
The operator adds a Kubernetes-native sidecar that stays alive until the worker
and runner containers stop, then lazily unmounts `<workerMountPath>/build`
through a bidirectional mount. This avoids leaving a dead FUSE mount that
prevents kubelet from deleting the worker `emptyDir` and Pod. No sidecar is
added when `spec.storage.fuse` is absent.

Set the field to `false` to opt out:

```yaml
spec:
  storage:
    fuse:
      cleanupOnTermination: false
```

The cleanup sidecar uses `spec.images.volumeInit` (or the operator's BusyBox
default), runs privileged so the bidirectional unmount reaches the node, and
requires Kubernetes 1.29 or newer. Keep enough pod termination grace time for
the main containers to stop and the sidecar's termination handler to run.
Cleanup runs on the sidecar's termination signal, never in `preStop`, because
that hook can execute before the main containers have stopped. Cleanup attempts
and failures are logged by the sidecar.

### FUSE kernel tunables

A worker with `spec.config.generated.virtualBuildDirectory` serves every
concurrent action from one FUSE mount, and the Linux defaults for that mount are
sized for light use. Two optional fields under
`virtualBuildDirectory.fuse` raise those limits. Both are omitted by default, so
pools that don't set them render the same worker config as before.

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
  asynchronous requests (mostly readahead and writeback) the kernel keeps in
  flight for the mount. The kernel default is 12, and once three quarters of the
  limit is queued the kernel throttles further async requests. The
  [Meroton FUSE worker guidance](https://meroton.com/blog/fuse-guidance/)
  suggests 128 per runner vCPU, so a 13 vCPU runner would use 1664. Buildbarn's
  own documentation of the option suggests roughly 128 per worker thread, which
  for this operator is `concurrency`, so use whichever is larger as a starting
  point. Tune upward if reads still stall under sustained concurrency.
- `linuxBackingDevInfoTunables` writes the listed files under the mount's
  `/sys/class/bdi/<major>:<minor>/` directory. `max_ratio: "10"` with
  `strict_limit: "0"` enlarges the mount's share of the kernel write-back cache
  and speeds up random-access writes on large runners.

`strict_limit` exists only on Linux 6.2 and newer, so enable the tunables on
node pools whose kernel supports them. The worker container also needs write
access to `/sys`. A privileged worker container normally has it, and otherwise
you can mount the host's `/sys` with `spec.pod.extraVolumes` and
`spec.worker.extraVolumeMounts` (when using a `hostPath` volume, allow `/sys`
with `--allowed-host-path-prefixes`; see
[RbeWorker Pod Policy](#rbeworker-pod-policy)); Kubernetes may still make it
read-only depending on the other containers in the pod. Tunable names must be
sysfs file
names and values unsigned integers, and the operator rejects anything else with
reason `SpecInvalid` instead of letting `bb_worker` fail at startup. The
operator cannot check the node's kernel or `/sys` access, so roll the change out
to one pool first and confirm its workers start and stay healthy.

Setting or changing either field changes the generated worker config and its
`bb.hermetiq.com/config-hash` annotation, so that pool's pods roll to pick it up.

### Draining actions on termination

Kubernetes sends SIGTERM to bb_worker and bb_runner at the same time. The
generated runner config sets `stopGracefully: true`, so bb_runner lets the
in-flight action finish instead of aborting it. A custom
`worker-common.libsonnet` supplied through `commonItems` should set it in its
`runnerConfig` too. Kubernetes still kills both containers when
`spec.pod.terminationGracePeriodSeconds` (60s by default) runs out, so raise it
for pools whose actions run longer.

## KEDA Autoscaling

When `spec.autoscaling.enabled` is true, the operator creates a KEDA
`ScaledObject` with a generated Prometheus trigger. The autoscaling spec can also
append KEDA cron windows and additional triggers, set ScaledObject annotations,
configure fallback behavior, and override the KEDA `advanced` block.
The generated queue-depth query filters metrics by the RbeWorker's namespace.
Trigger `authenticationRef`s may name a namespaced `TriggerAuthentication`; a
`ClusterTriggerAuthentication` must be listed in
`--allowed-cluster-trigger-authentications` (see
[RbeWorker Pod Policy](#rbeworker-pod-policy)).

For predictable morning demand, use a cron window as a dynamic replica floor:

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

KEDA cron `start` and `end` values are Linux-format cron expressions and must be
different. To scale to zero outside the window, keep `minReplicas: 0` and set a
positive `desiredReplicas` for the cron trigger.

The generated query watches the scheduler queue for the pool's
`config.generated.sizeClass` and `config.generated.instanceNamePrefix`. Set
`prometheus.sizeClass` or `prometheus.instanceNamePrefix` only to watch a
different queue.

### When metrics stop arriving

The generated query returns no data, rather than zero, when the scheduler's
counters for the pool's queue are missing. bb_scheduler creates those counters
at zero when it creates the queue, at startup for a predeclared queue and
otherwise when the pool's first worker registers, and keeps them until it
restarts. Missing counters therefore mean that the metrics store is not
receiving the scheduler's metrics, for example because its disk is full or
read-only, or that the queue does not exist yet. The generated trigger sets
KEDA's `ignoreNullValues: "false"`, so KEDA counts no data as a scaler error
instead of an empty queue, and does not scale the pool down. Without a
fallback the pool keeps its current size. With `autoscaling.fallback`, once
more than `failureThreshold` reads in a row have failed, KEDA scales the pool
to the fallback size. From KEDA 2.19 on, that includes a pool at zero:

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

Set `prometheus.extraMetadata.ignoreNullValues: "true"` to restore KEDA's
default for a pool. A custom `prometheus.query` keeps KEDA's default unless
`extraMetadata` sets it.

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

bb_worker then only receives operations whose instance name starts with the
prefix, compared as whole `/`-separated components. The empty default serves
every instance name. The operator rejects a prefix bb_worker would refuse: a
leading, trailing or repeated `/`, or a component REv2 reserves (`blobs`,
`uploads`, `compressed-blobs`, `actions`, `actionResults`, `operations`,
`capabilities`). Predeclare the queue in bb_scheduler with the same prefix,
platform and size classes, as for scaling to zero below. A custom
`worker-common.libsonnet` supplied through `commonItems` must copy
`config.instanceNamePrefix` onto its runners itself.

### Persistent workers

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
  their Pod is replaced or removed. `maximumMemorySizeBytes` needs at least
  [bb-remote-execution#46](https://github.com/Hermetiq/bb-remote-execution/pull/46).
  The same goes for the installer that `spec.runner.actionNetwork.mode:
  loopback-only` uses: the released one contains upstream's `bb_runner`, which
  the operator can't tell from its name. Build it with `UPSTREAM_RUNNER_INSTALLER`
  set to the fork's `bb-runner-installer` to use both features in one pool.
- **Routing.** Bazel's `--experimental_remote_mark_tool_inputs` adds the platform
  property `persistentWorkerKey` to actions that can use a persistent worker. Its
  value differs between tools, so a pool can't advertise it. bb_scheduler's
  `platformPropertyPresence` action router has to send these actions to the
  platform that the pool does advertise. The Buildbarn chart configures this
  with `persistentWorkers.enabled`.

A custom `worker-common.libsonnet` supplied through `commonItems` must handle
`config.persistentWorkers` and `runner.persistentWorkers` itself.

### Scaling to zero

`minReplicas: 0` (or `idleReplicas: 0`) needs a matching entry in bb_scheduler's
`predeclaredPlatformQueues`, with the same instance name prefix, platform
properties and size classes as the pool. Without one, the scheduler removes
the pool's platform queue `platformQueueWithNoWorkersTimeout` (15 minutes by
default) after the last worker leaves. From then on it rejects every action for
that platform with `No workers exist` before counting it, so the queue-depth
query stays at zero and KEDA never scales the pool back up. A cron window only
restores capacity during the window. Either predeclare the queue or keep
`minReplicas` at 1 or more.

For a fully custom KEDA `ScaledObject`, disable operator-managed autoscaling and
replica management:

```yaml
spec:
  manageReplicas: false
  autoscaling:
    enabled: false
```

With that setting, the operator still manages the worker Deployment template and
config, but it preserves `Deployment.spec.replicas` for an external HPA or KEDA
`ScaledObject`.

## RbeWorker Pod Policy

The operator writes worker Deployments and ScaledObjects with its own
credentials, so it limits what an RbeWorker may ask for. A spec outside these
limits gets `Ready=False` with reason `SpecInvalid`, and the operator leaves the
existing Deployment and ScaledObject unchanged. The defaults keep the samples
in `config/samples/` working: privileged worker and runner containers, FUSE at
`/dev/fuse`, and the operator's own volume-init, fuse-cleanup and dind
containers are always allowed. Use namespace Pod Security admission to limit
those further.

| Flag | Environment variable | Default | Allows |
| --- | --- | --- | --- |
| `--operator-service-account` | `POD_SERVICE_ACCOUNT` | read from the operator's mounted token | Names the operator's ServiceAccount. `spec.pod.serviceAccountName` may never be it, in the operator's namespace (`--operator-namespace`, `POD_NAMESPACE`). |
| `--allowed-pod-service-accounts` | `ALLOWED_POD_SERVICE_ACCOUNTS` | empty | Comma-separated `spec.pod.serviceAccountName` values besides `default`. `automountServiceAccountToken: true`, or a `projected` volume with a `serviceAccountToken` source in any RbeWorker volume field, also needs the pod's ServiceAccount, including `default`, in this list. `*` allows any. |
| `--allow-privileged-extra-containers` | `ALLOW_PRIVILEGED_EXTRA_CONTAINERS` | `false` | `privileged: true`, `capabilities.add`, or a non-default `procMount` in `spec.pod.extraContainers` and `extraInitContainers`. |
| `--allowed-host-path-prefixes` | `ALLOWED_HOST_PATH_PREFIXES` | empty | Comma-separated absolute node paths for `hostPath` volumes in `spec.pod.extraVolumes`, `spec.storage.workerVolume`, `spec.storage.casVolume` and `spec.docker.dind.storageVolume`, and for `spec.storage.fuse` when `path` is not `/dev/fuse` or `type` is not `CharDevice`. A prefix matches itself and paths below it; `..` path segments are always rejected. |
| `--allowed-cluster-trigger-authentications` | `ALLOWED_CLUSTER_TRIGGER_AUTHENTICATIONS` | empty | Comma-separated KEDA `ClusterTriggerAuthentication` names that `spec.autoscaling.prometheus.authenticationRef` and `additionalTriggers[].authenticationRef` may reference. `*` allows any. Namespaced `TriggerAuthentication` references are always allowed. |

Pools that keep their local CAS on a node SSD through a `hostPath`
`casVolume` need that path allowed before upgrading, for example:

```sh
--allowed-host-path-prefixes=/mnt/stateful_partition/kube-ephemeral-ssd
```

## Watch Scope

The manager watches all namespaces by default. To restrict its cache and all
controller watches to one namespace, start it with:

```sh
--watch-namespace=buildbarn
```

`WATCH_NAMESPACE=buildbarn` is equivalent. A namespaced deployment can inject
its own namespace through the downward API and pass
`--watch-namespace=$(POD_NAMESPACE)`. In this mode, the manager only needs its
worker-management `ClusterRole` bound by a `RoleBinding` in that namespace.
Cluster-scoped mode remains the default when the flag and environment variable
are empty.

## Testcontainers Workers

Docker-capable Bazel actions can use `spec.docker.mode`:

- `dind`: adds a privileged Docker-in-Docker sidecar, shared
  `/var/run/docker.sock`, registry mirrors, and image preloading. It is a
  Kubernetes-native sidecar, so on termination dockerd stops only after the
  runner has drained, and the worker starts once dockerd is ready and images
  are preloaded.
- `sysbox`: assumes the runner image starts Docker under a Sysbox runtime and
  already contains `/bb/bb_runner`; the runner installer is disabled by default.

Advertise a pool property such as `pool=testcontainers` or
`pool=testcontainers-sysbox`, then route Bazel targets with matching
`exec_properties`.

Bazel test processes should set Docker env directly on the test rule because
Bazel's test wrapper may not preserve worker-injected action environment:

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

See `config/samples/` for normal, DinD, and Sysbox worker pool examples.

## Operator Observability

The controller keeps the Kubebuilder `/metrics` endpoint. It can also export
operator-owned metrics and optional logs through OTLP gRPC:

```sh
--otel-metrics-enabled=true
--otel-logs-enabled=false
--otel-endpoint=otel-collector:4317
--otel-insecure=true
--otel-service-name=bb-worker-operator
--otel-resource-attributes=service.namespace=buildbarn,deployment.environment=prod
```

Equivalent environment variables are supported for the common cases:
`OTEL_METRICS_ENABLED`, `OTEL_LOGS_ENABLED`, `OTEL_EXPORTER_OTLP_ENDPOINT`,
`OTEL_EXPORTER_OTLP_INSECURE`, `OTEL_SERVICE_NAME`, and
`OTEL_RESOURCE_ATTRIBUTES`.

With OTLP metrics enabled, `bb_worker_operator_pool_min_replicas` is a unitless
gauge for each generated pool with a validated, applied autoscaling configuration.
Its value is the configured `minReplicas` (including an explicit zero), excluding
cron floors. Labels are `namespace`, `pool`, `pool_uid`, `instance_name_prefix`,
`platform` in the scheduler's canonical JSON, and `size_class`. These identify
the generated worker queue; a custom KEDA query does not change that identity.
Files-mode pools have no inferred queue and are omitted. Deletion, disabled
autoscaling, and configuration read/validation/apply errors remove the exported snapshot. Replacing
a pool or changing its queue replaces the old label set.

Read this gauge through OTLP. The controller-runtime `/metrics` endpoint does
not expose it. When checking for idle pools, join the gauge with scheduler
counters and treat missing data as unknown.
