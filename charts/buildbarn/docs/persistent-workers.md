# Persistent workers

With remote execution, every action starts its compiler or other build tool from
scratch. On a workstation, Bazel can avoid that with
[persistent workers](https://bazel.build/remote/persistent): it keeps the tool
running and sends it one action after another. Worker pools with
`persistentWorkers` do the same for remote execution. Such a pool can be shared by
all tenants or private to one.

It works with any Bazel rules that support persistent workers, whatever the
language. The [Dagger example](../../../examples/dagger-persistent-workers.md)
has measured build times for a Kotlin build.

> **Experimental.** This feature is off by default. Its values, worker pool
> manifest and behavior may change in a future release. Only builds that pass
> `--experimental_remote_mark_tool_inputs` use it, so try it with one of them
> first.

The worker support isn't in upstream Buildbarn yet. It builds on Mauricio
Galindo's work; see [Where the worker support comes
from](#where-the-worker-support-comes-from).

## Which builds gain from it

Two things decide it:

- **The tool is slow to start.** What matters is how the build tool itself runs,
  not the language it compiles. A tool on a virtual machine, such as the JVM or
  Node.js, has to start the VM, load its own code, and run slowly until that code
  has been optimized. The Java, Kotlin and Scala compilers are like this. A
  persistent worker pays that cost once instead of for every action, so builds
  with many small actions gain the most.
- **The Bazel rules support persistent workers.** They mark their actions with
  the `supports-workers` execution requirement. Actions without it run as usual.

C++ and Go builds gain little or nothing. Clang, GCC and the Go compiler are
native programs that start in milliseconds. Their time goes into the work for
each action, such as parsing headers and optimizing code, and keeping the process
running doesn't avoid that. Bazel's C++ rules and `rules_go` don't mark their
compile actions for persistent workers either. A C++ or Go repository can still
gain on other steps, such as a code generator that runs on the JVM.

## How it works

### Bazel marks the actions that can share a tool

A remote action is a command and a set of files. Nothing in it says that its rule
supports persistent workers, or which files are the tool and which are your
sources. Without that, `bb_worker` has to start the tool again for every action.

Bazel does know, and `--experimental_remote_mark_tool_inputs` makes it say so. For
each action that can use a persistent worker, it adds:

- **A mark on each input file that belongs to the tool.** `bb_worker` starts the
  tool from these files and keeps them in place between actions.
- **A platform property named `persistentWorkerKey`.** It is a hash of the tool's
  files, startup arguments and environment. Actions with the same key can run in
  the same persistent worker.

The flag is off by default in Bazel. If you leave it out, the build still works,
but no action uses a persistent worker.

### The scheduler sends those actions to a dedicated pool

The scheduler looks for `persistentWorkerKey` in an action's platform properties.
Actions that have it go to `pool=persistent-workers`, or to
[the pool you set up for their container image](#give-a-container-image-its-own-pool).
All others, such as C++ compiles, tests and genrules, go to your other pools as
before, through `scheduler.actionRouter`.

Only the presence of the property counts. Each tool has its own key, which
changes when the tool does, so no pool could list the keys. That is also why
these actions can't go to your other pools: the scheduler compares platform
properties exactly, and no other pool has this one.

### Pools are shared or private, like any other

Whether a pool has persistent workers and who may use it are separate settings of
its `RbeWorker`:

| `spec.config.generated` | Shared by all tenants | Private to a tenant |
|---|---|---|
| **Ordinary pool** | neither | `instanceNamePrefix` |
| **Persistent worker pool** | `persistentWorkers` | `persistentWorkers` and `instanceNamePrefix` |

If a tenant has a private persistent worker pool, its actions go there. Otherwise
they go to the shared one. If there is neither, they fail with `No workers exist`.

> A tenant with a private ordinary pool needs a private persistent worker pool
> too before it uses the Bazel flag. Otherwise, its actions that can use a
> persistent worker run in the shared pool.

### Slots share the pod's persistent workers

A pod has `concurrency` slots, 8 in the example pool. Each slot runs one
action at a time, and so does each persistent worker.

Persistent workers belong to the pod, not to a slot. When a slot gets an action
with a key, it takes the first of these that is possible:

1. Use an idle persistent worker with the same key.
2. Start a new one, if the pod has fewer than
   `persistentWorkers.maximumCount`, 16 in the example pool.
3. Stop the one that has been idle longest, and start a new one in its place.

When the action finishes, the persistent worker stays running, and any slot in the
pod can use it next. If the action times out, its persistent worker is stopped.
An action without a key runs in its slot as usual, in a new process.

In the example pool, up to 8 persistent workers are busy and the others wait for an
action with their key. Pods don't share them, so a new pod starts with none. When
several slots are free, the scheduler picks one that last ran an action with the
same key and instance name, because its pod is likely to have that persistent
worker running.

### Tenants share pods, not persistent workers

A persistent worker only runs actions of one instance name. Two tenants that use
the same compiler each get their own, even on the same pod. In a shared pool they
do share the pod's slots, memory and `maximumCount`.

## Requirements

- Scheduler, worker and runner installer images built from
  [Hermetiq's fork of bb-remote-execution](https://github.com/Hermetiq/bb-remote-execution),
  v1.2.0-beta.1 or later. They are the chart's defaults. If your values override
  `images.scheduler`, `images.worker` or `images.runnerInstaller`, remove those
  overrides, or point them at a Hermetiq release. Upstream's images reject these
  settings, so the chart and the operator refuse them.
- [bb-worker-operator](../../bb-worker-operator/README.md) chart 1.1.0 or later, with its
  CRD.
- The same node requirements as the starter FUSE pools; see
  [FUSE kernel tuning](../../../custom-values/rbeworkers/README.md#fuse-kernel-tuning).
- Another pool for the actions that can't use a persistent worker, such as one of
  the [starter pools](../../../custom-values/rbeworkers/README.md). Most builds
  have some.

## Enable it

Add this to your Buildbarn values and upgrade the release.

```yaml
persistentWorkers:
  enabled: true

scheduler:
  predeclaredPlatformQueues:
    - platform:
        - { name: pool, value: persistent-workers }
      sizeClasses: [0]
```

Add the queue to the ones you already have. `images.worker` and
`images.runnerInstaller` apply to all your pools. To leave the other pools on the
upstream images, set the fork's in `spec.images` of the persistent worker pool
instead.

With configuration reload on (the default with the chart's scheduler image,
chart 1.2.1 and later), the scheduler picks up the new route and queue without
a restart; see
[Change queues and routing without a restart](../../../docs/scheduler-handover.md#change-queues-and-routing-without-a-restart).
With reload off, the upgrade restarts the scheduler, so pick a quiet moment;
see [Scheduler restarts](../README.md#scheduler-restarts). Changing the worker
images also replaces the pods of the pools that use them.

`helm upgrade --reuse-values` leaves out settings that your installed chart
version didn't have. Pass your values file with `-f`, or use
`--reset-then-reuse-values`.

Next, edit
[`worker-persistent.yaml`](../../../custom-values/rbeworkers/optional/persistent-workers/worker-persistent.yaml)
for your cluster: the node selector, the metrics server address and the
completed-action logger address. Then apply it
in the Buildbarn namespace:

```bash
kubectl apply -n hermetiq -f worker-persistent.yaml
kubectl get rbeworker worker-persistent -n hermetiq
```

If you use a kustomize overlay, add the directory to its `components` instead;
see [Environment overlays](../../../custom-values/rbeworkers/README.md#environment-overlays).

### Add a private pool

Copy `worker-persistent.yaml`. Give the `RbeWorker` and its `metricName` another
name, and set the tenant's instance name, which is its Hermetiq project ID:

```yaml
spec:
  config:
    generated:
      instanceNamePrefix: 3f6c1d2e-8b4a-4c7e-9a1d-5e2f7b9c0a14
```

Declare its queue with the same prefix:

```yaml
scheduler:
  predeclaredPlatformQueues:
    - instanceNamePrefix: 3f6c1d2e-8b4a-4c7e-9a1d-5e2f7b9c0a14
      platform:
        - { name: pool, value: persistent-workers }
      sizeClasses: [0]
```

It works without a shared pool too. Leave out the shared pool's queue in that
case: actions would wait in it for workers that never come.

### Give a container image its own pool

The shared pool runs every action in its own image, whatever `container-image` the
action asks for. If your builds use several images, give each one a persistent
worker pool that runs it:

```yaml
persistentWorkers:
  enabled: true
  pools:
    - platform:
        - { name: container-image, value: "docker://registry.example.com/build/ubuntu:24.04" }
      pool: persistent-workers-ubuntu24-04

scheduler:
  predeclaredPlatformQueues:
    # ...your other queues, unchanged
    - platform:
        - { name: pool, value: persistent-workers-ubuntu24-04 }
      sizeClasses: [0]
```

> **This needs a later scheduler image than v1.2.0-beta.1**, one that includes
> [bb-remote-execution#53](https://github.com/Hermetiq/bb-remote-execution/pull/53).
> The chart refuses `pools` with v1.2.0-beta.1, because that scheduler would not
> start. `bb-worker` and `bb-runner-installer` can stay on it.

Then copy `worker-persistent.yaml` and change these fields:

```yaml
metadata:
  name: worker-persistent-ubuntu24-04
spec:
  autoscaling:
    prometheus:
      metricName: worker_persistent_ubuntu24_04_active_or_queued_tasks
  config:
    generated:
      platformProperties:
        - name: pool
          value: persistent-workers-ubuntu24-04
  images:
    runner: registry.example.com/build/ubuntu:24.04
```

- **`platform` has to match the action exactly.** List every property that your
  build sets, sorted by name and then value, without `persistentWorkerKey` and
  `persistentWorkerProtocol`. The `docker://` prefix and the tag count, and so does
  each extra property, such as `OSFamily`. If builds spell a platform in two ways,
  add an entry for each and give both the same `pool`.
- **Everything else goes to the shared pool.** An action whose platform has no entry
  runs there, in the shared pool's image. Without a shared pool, it fails with
  `No workers exist`. If it waits instead, the shared pool's queue is still declared.
- **The image's other actions need an ordinary pool.** That is one that announces
  the same `container-image`. Persistent worker pools only get the actions
  that can use a persistent worker.
- **For one tenant only,** add `instanceNamePrefix` to the entry. Give the pool and
  its queue the same prefix, as for any [private pool](#add-a-private-pool).

## Build with it

Once the pool exists, turn on the Bazel flag. Keep the instance name and the
platform properties your builds already use:

```bazelrc
build:persistent --experimental_remote_mark_tool_inputs
```

```bash
bazel build --config=hermetiq --config=persistent //...
```

- **Actions in the shared pool run in its runner image.** The scheduler ignores
  their other platform properties, including `container-image`. Set
  `spec.images.runner` on the pool to an image that your compilers work in,
  usually the one your other pools use, or
  [give an image its own pool](#give-a-container-image-its-own-pool). Other actions
  still run in the image they ask for.
- **Actions in the shared pool run on its operating system and CPU.** The
  scheduler also ignores `OSFamily` and `Arch`, so an action that asks for macOS or
  arm64 still goes to this pool, which is Linux on amd64 by default. Leave the flag
  out of builds for another operating system or CPU.
- **The flag changes the cache key** of each action that can use a persistent
  worker. The first build with it recompiles those actions.
- **Enable it before you use the flag.** Without `persistentWorkers.enabled` and a
  pool, nothing matches these actions and they fail with `No workers exist`.

## Limits

- **Rules that use Bazel's JSON worker protocol need Bazel 10.** Older versions
  don't say which protocol a rule needs, so those actions fail. Give their
  targets `exec_properties = {"persistentWorkerProtocol": "json"}`. All remote
  actions of these targets then go to the pool, including ones that can't use a
  persistent worker, because no other pool has that property.
- **Builds of a tenant share persistent workers.** One started by a build can
  serve the next build with the same instance name that uses the same tool. Don't
  let builds you don't trust use a trusted build's instance name.

## Sizing

These are fields of the pool's `spec.config.generated`:

| Field | Example pool | What it does |
|---|---|---|
| `concurrency` | `8` | Slots in a pod: how many actions it runs at once. Keep the pool's autoscaling `threshold` equal to it. |
| `persistentWorkers.maximumCount` | `16` | Persistent workers a pod keeps, busy and idle together. When it needs another, it stops the one that has been idle longest. Twice the `concurrency` if not set. |
| `persistentWorkers.maximumMemorySizeBytes` | 32 GiB | Stops idle persistent workers when all of them together use more memory. No limit if not set. |
| `persistentWorkers.sessionLeaseDuration` | `60s` | How long persistent workers outlive a `bb_worker` that crashed. |

Each tool needs its own persistent worker, and many builds use several tools. A
Kotlin build, for example, uses the Kotlin compiler, the Java compiler and a
dependency merger. With `maximumCount` equal to `concurrency`, the tools keep
replacing each other and little is gained. Use at least twice the concurrency.

Every persistent worker uses memory in the runner container, and how much depends
on the tool. In the Dagger build, 16 of them peaked at about 12 GiB.

## Check that it works

`bb_worker` counts its calls to the runner. These two queries show how many
persistent workers it started and how many actions they ran:

```promql
sum(increase(grpc_client_handled_total{grpc_service="buildbarn.runner.PersistentRunner", grpc_method="CreateSession"}[1h]))
sum(increase(grpc_client_handled_total{grpc_service="buildbarn.runner.PersistentRunner", grpc_method="ExecuteInPersistentWorker"}[1h]))
```

The second number should be many times the first. If both are empty, no action
used a persistent worker: check the Bazel flag, and that your rules support
persistent workers. If they are close together, raise
`maximumCount`. The pool's `bb_worker` containers also export
`buildbarn_builder_persistent_worker_processes_stopped_total`, which says why
persistent workers were stopped: `Evicted` means that another tool needed the
place.

| Symptom | Cause |
|---|---|
| The `RbeWorker` is not `Ready`, with reason `SpecInvalid` and a message about images | It would run upstream's `bb-worker` or `bb-runner-installer`. Set the fork's in the Buildbarn values or in the pool's `spec.images`. |
| `kubectl apply` says `unknown field "spec.config.generated.persistentWorkers"` | The cluster has the CRD of an older bb-worker-operator. |
| The scheduler restarts with `unknown field "platformPropertyPresence"` | Its image is an upstream one, or a release of the fork from before [bb-remote-execution#46](https://github.com/Hermetiq/bb-remote-execution/pull/46). |
| The scheduler restarts, or rejects a reload, with `unknown field "stripping"` | Its image is v1.2.0-beta.1 or older, and `persistentWorkers.pools` needs a later one. |
| Compiles run in the shared pool although their image has an entry in `persistentWorkers.pools` | The action's platform differs from the entry's, often by `docker://`, the tag, or an extra property. |
| The build waits and no pod starts | The pool's autoscaling doesn't reach your metrics server, or a queue is declared without a pool that has the same `instanceNamePrefix`. |
| `No workers exist for instance name prefix ...` for a compile action that has `persistentWorkerKey` | `persistentWorkers` is off, or there is no shared pool and no private one for this tenant. |
| `No workers exist for instance name prefix ...` for any other action | None of your other pools match that action. The persistent worker pool doesn't run it. |

## Turn it off

First remove `--experimental_remote_mark_tool_inputs` from your builds. Their
actions match no other pool while it is set. Then delete the pool:

```bash
kubectl delete rbeworker worker-persistent -n hermetiq
```

Delete the pools of `persistentWorkers.pools` too, if you have any. Finally, set
`persistentWorkers.enabled: false`, remove the queues and upgrade.

## Where the worker support comes from

Mauricio Galindo ([mauriciogg](https://github.com/mauriciogg)) wrote the original
persistent worker support for Buildbarn and proposed it upstream in
[buildbarn/bb-remote-execution#255](https://github.com/buildbarn/bb-remote-execution/pull/255).
That pull request is still open.

[Hermetiq's fork](https://github.com/Hermetiq/bb-remote-execution) includes its
commits with their original authorship, merged in
[aacc680](https://github.com/Hermetiq/bb-remote-execution/commit/aacc6801232d38847b9d2b372ddcbd050c361289).
We added these changes on top, and we intend to contribute them upstream:

| Commit | Change |
|---|---|
| [bfbfb6a](https://github.com/Hermetiq/bb-remote-execution/commit/bfbfb6a74b3aa5464f2f25e74f8d3fe82a6b4133) | Share persistent workers between a pod's slots, replace ones that exited while idle, and stop ones left behind by a `bb_worker` that crashed |
| [cb1c20c](https://github.com/Hermetiq/bb-remote-execution/commit/cb1c20cbc3b59e2e9d018f9c350c2c50a1ea43bf) | Start a new persistent worker when one exits just before it gets an action |
| [a74b9c3](https://github.com/Hermetiq/bb-remote-execution/commit/a74b9c3619a2e3a227d026b4779f79bf59ce4fc6) | Remove hidden files between actions |
| [55bee42](https://github.com/Hermetiq/bb-remote-execution/commit/55bee42ce7a67c00e9faaa52afa158f504eeb3ab) | Stop using a persistent worker whose tool files were changed |
| [0635525](https://github.com/Hermetiq/bb-remote-execution/commit/0635525ff77576f0b0d9d3b3f51a6ebc44c4ab42) | Free the slot when a stopped persistent worker's directory can't be removed |
| [de4c6e0](https://github.com/Hermetiq/bb-remote-execution/commit/de4c6e016f11a7fbbb15933459eedae312d55083) | Stop a persistent worker when `bb_worker` doesn't learn whether it started |
| [#46](https://github.com/Hermetiq/bb-remote-execution/pull/46) | Let the scheduler send only actions that can use a persistent worker to a pool, support the JSON protocol, and fix several causes of persistent workers not being reused |
| [#53](https://github.com/Hermetiq/bb-remote-execution/pull/53) | Let the scheduler ignore only the properties that Bazel adds, so that each container image can have its own persistent worker pool |

When upstream Buildbarn supports persistent workers, its settings may differ from
the ones here.
