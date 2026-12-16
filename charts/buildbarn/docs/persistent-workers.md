# Persistent workers

Bazel normally starts a new Java or Kotlin compiler for every action. On a
workstation it avoids that with
[persistent workers](https://bazel.build/remote/persistent): it keeps the
compiler running and sends it one action after another. `persistentWorkers`
does the same for remote execution, in a separate worker pool.

It helps builds with many small Java or Kotlin actions, where starting the
compiler takes longer than compiling. C++, Go and Rust builds gain nothing from
it. The [Dagger example](../../../examples/dagger-persistent-workers.md) has
measured build times.

The feature is off by default. While it is off, the chart renders exactly what
it rendered before.

## How it works

1. Bazel's `--experimental_remote_mark_tool_inputs` flag marks the files that
   belong to the compiler. It also adds a hash of them to the action's platform,
   as the property `persistentWorkerKey`.
2. The scheduler sends every action with the configured instance name to the
   persistent worker pool. It ignores the action's platform, because platforms
   must match exactly and that hash isn't known in advance.
3. The pool's `bb_worker` starts a compiler for each hash, keeps it running, and
   gives it the next action with the same hash. Actions that can't use a
   persistent worker run as usual in the same pool.

Builds with any other instance name are routed as before, by
`scheduler.actionRouter`.

## Requirements

- Worker images built from
  [Hermetiq's fork of bb-remote-execution](https://github.com/Hermetiq/bb-remote-execution),
  `v<release>` below. The upstream images reject the pool's configuration, so
  the chart refuses them. Your other pools, the scheduler and storage keep their
  images.
- [bb-worker-operator](../../bb-worker-operator/README.md) 1.0.0 or later.
- The same node requirements as the starter FUSE pools; see
  [FUSE kernel tuning](../../../custom-values/rbeworkers/README.md#fuse-kernel-tuning).
- An instance name for the builds that use the pool. Hermetiq reads the project
  from the instance name, so create a project for these builds and use its ID.

## Enable it

Add this to your Buildbarn values and upgrade the release. Use the same release
for both images.

```yaml
persistentWorkers:
  enabled: true
  instanceNamePrefix: <project-id>
  images:
    worker:
      repository: us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-worker
      tag: v<release>
    runnerInstaller:
      repository: us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/bb-runner-installer
      tag: v<release>
```

This changes the scheduler's configuration, so the upgrade restarts the
scheduler. Pick a quiet moment; see
[Scheduler restarts](../README.md#scheduler-restarts). No other Buildbarn pod
restarts.

`helm upgrade --reuse-values` leaves out settings that your installed chart
version didn't have. Pass your values file with `-f`, or use
`--reset-then-reuse-values`.

Next, edit
[`worker-persistent.yaml`](../../../custom-values/rbeworkers/optional/persistent-workers/worker-persistent.yaml)
for your cluster: the node selector, the metrics server address, and
`persistent-workers` in the autoscaling query, which must be your
`instanceNamePrefix`. Then apply it in the Buildbarn namespace:

```bash
kubectl apply -n hermetiq -f worker-persistent.yaml
kubectl get rbeworker worker-persistent -n hermetiq
```

If you use a kustomize overlay, add the directory to its `components` instead;
see [Environment overlays](../../../custom-values/rbeworkers/README.md#environment-overlays).

## Build with it

Use the pool's instance name and turn on the Bazel flag:

```bazelrc
build:persistent --remote_instance_name=<project-id>
build:persistent --experimental_remote_mark_tool_inputs
```

```bash
bazel build --config=hermetiq --config=persistent //...
```

- **Every remote action runs in the pool's runner image.** The scheduler ignores
  the `container-image` property for this instance name. Set
  `spec.images.runner` on the pool to the image your build needs.
- **The flag changes the cache key** of each action that can use a persistent
  worker. The first build with it recompiles those actions.
- **Use the flag and the instance name together.** With only the instance name,
  the build runs in the pool without persistent workers. With only the flag, the
  actions go to your other pools, where no worker matches their platform, and
  they fail with `No workers exist`. If `scheduler.actionRouter` has a
  catch-all, they run there instead, without persistent workers.

## Limits

- **Rules that use Bazel's JSON worker protocol are not supported.** Bazel
  doesn't tell the remote side which protocol a rule needs, so those actions
  fail. Give their targets `exec_properties = {"persistentWorkerProtocol":
  "json"}` to run them without a persistent worker.
- **Builds share compilers.** A compiler started by one build can serve the next
  build that uses the same tools. Don't let builds you don't trust use the
  pool's instance name.

## Sizing

| Value | Default | What it does |
|---|---|---|
| `persistentWorkers.concurrency` | `8` | Actions a pod runs at once. Keep the pool's autoscaling `threshold` equal to it. |
| `persistentWorkers.maximumPersistentWorkers` | `16` | Compilers a pod keeps, busy and idle together. When it needs another, it stops the one that has been idle longest. |
| `persistentWorkers.sessionLeaseDuration` | `60s` | How long compilers outlive a `bb_worker` that crashed. |

A Kotlin build uses two or three tools: the Kotlin compiler, the Java compiler
and a dependency merger. With `maximumPersistentWorkers` equal to `concurrency`,
they keep replacing each other and little is gained. Use at least twice the
concurrency.

Every compiler that is kept uses memory in the runner container. 16 of them
peaked at about 12 GiB in the Dagger build.

## Check that it works

`bb_worker` counts its calls to the runner. These two queries show how many
compilers it started and how many actions they ran:

```promql
sum(increase(grpc_client_handled_total{grpc_service="buildbarn.runner.PersistentRunner", grpc_method="CreateSession"}[1h]))
sum(increase(grpc_client_handled_total{grpc_service="buildbarn.runner.PersistentRunner", grpc_method="ExecuteInPersistentWorker"}[1h]))
```

The second number should be many times the first. If both are empty, no action
used a persistent worker: check the Bazel flag. If they are close together, raise
`maximumPersistentWorkers`.

| Symptom | Cause |
|---|---|
| `helm upgrade` says an image needs both repository and tag | There is no default image. Set both, for both containers. |
| The pool's pods restart with `unknown field "enablePersistentWorkers"` | The pool runs an upstream `bb-worker` image. Remove `spec.images.worker` and `spec.images.runnerInstaller` from the pool. |
| The build waits and no pod starts | The prefix in the pool's autoscaling query doesn't match `instanceNamePrefix`. |
| `No workers exist for instance name prefix ...` | The build has the flag but not the pool's instance name. |

## Turn it off

Delete the pool first, because it reads a ConfigMap that the chart removes:

```bash
kubectl delete rbeworker worker-persistent -n hermetiq
```

Then set `persistentWorkers.enabled: false` and upgrade. Builds that still use
the instance name go back to your other pools, so remove
`--experimental_remote_mark_tool_inputs` from them.
