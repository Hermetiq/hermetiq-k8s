# Buildbarn Size-Class Worker Pools (ISCC)

Buildbarn can learn which worker size is good enough for a given action shape. That lets you send cheap, predictable work to smaller workers and reserve larger workers for actions that need them.

The storage piece behind this is the **Initial Size Class Cache**, or ISCC. The scheduler records previous outcomes for an action shape and uses that history to choose the initial worker size class next time. If an action fails on a smaller class, Buildbarn falls back to the largest class.

A size class is just a positive integer relative to other workers serving the same platform. We recommend using CPU cores as the meaning, because it is easy for people to reason about later.

For how size classes fit with the rest of action routing, see
[How a remote action reaches the right worker](how-actions-reach-workers.md).

The ISCC key is a reduced action digest: command digest plus platform. It intentionally ignores the input root, timeout, and `do_not_cache`. In practice, that means it learns from repeated actions with the same command/platform shape, not from every source-file change.

## Do you need size classes?

**For a new deployment, try one pool on large instances first.** Keep separate
pools where platforms, instance name prefixes or isolation requirements differ.
Within each group, use identical workers with a fixed number of slots per pod.
KEDA can still change the pod count. For a uniform pool, leave
`spec.config.generated.sizeClass` at `0`. If the pool can scale to zero,
[predeclare its platform queue](#2-enable-scheduler-analysis) with
`sizeClasses: [0]`. Leave `scheduler.sizeClassAnalysis.enabled` at its default
of `auto`, which turns analysis on only for a queue with several size classes.
The ISCC store can stay enabled.

Run representative builds, including bursts, and change one setting at a time.

1. **Size the two containers.** Set CPU and memory requests under
   `spec.worker.resources.requests` for file serving, transfers and caches, and
   `spec.runner.resources.requests` for the actions. Check that the pod fits
   on the node and the runner's limits can accommodate the heaviest supported
   action alongside other running actions.
2. **Tune slots per pod.** If work waits with all slots busy and both containers
   have CPU and memory to spare, raise `spec.config.generated.concurrency` in
   small steps. Watch CPU throttling, memory pressure, action duration and
   failures. [CPU per action](../custom-values/rbeworkers/README.md#cpu-per-action)
   shows how to estimate a starting value.
3. **Tune scaling separately.** With the operator's generated query, KEDA
   targets the average number of queued plus executing actions per pod.
   `spec.autoscaling.prometheus.threshold` defaults to the slot count. Try a
   lower target if bursts regularly outrun scale-up, or a higher one if pods
   sit idle after short bursts and the extra wait is acceptable. Set the
   threshold explicitly to hold it steady while testing concurrency.

Check the pod template before testing changes in production. Changing resource
requests replaces pods. A generated configuration change can also replace them
when `spec.config.rolloutOnChange` is true. Use a test pool for changes that
would force a rollout of active workers.

**Try ISCC when recurring actions need very different resources.** For example,
a few memory-heavy links might force you to limit concurrency for every compile.
A second class can give links more memory per slot while compiles run at higher
concurrency. Each class has its own queue. The [analyzer](#what-the-analyzer-learns)
uses execution history and cannot send a waiting compile to a larger class just
because a slot there is free.

**Already using ISCC?** Tune each existing class first. To check for stranded
capacity, look for intervals when one class had queued work and another had
idle slots capable of running it. Compare layouts on the same workload and
resource budget. Track pod utilization, throughput, queue waits, end-to-end
build time, retries and failures. A shorter queue in one workload's replay
doesn't establish that other workloads will benefit from consolidation.

## 1. Enable ISCC Storage

ISCC is a bb-storage store served by the storage pod. It is enabled by default
and uses a persistent index for both filesystem storage
(`keyLocationMap.type: blockDevice`) and raw blocks (`blockDevice.keyLocationMap: file`).
An explicit `inMemory` override discards the learned history on every
storage-process restart; the
[persistent profile](../custom-values/buildbarn-values-persistent.yaml),
applied after deployment values, selects the default again. Both profiles
preserve explicit ISCC and FSAC enable flags. Set `storage.persistence.iscc.enabled: false` if unused. The
[ephemeral opt-out](buildbarn-storage-operations.md#explicit-ephemeral-opt-out)
deliberately discards learned history on storage-process restart.

```yaml
storage:
  persistence:
    iscc:
      enabled: true
      keyLocationMap:
        type: blockDevice # default for filesystem backend; preserve learned history
      # backend / blockDevice / size like the other stores.
      # Sizing: buildbarn-storage-model.md
      # Raw devices: buildbarn-block-storage.md
```

Because the store is on by default, each persistence mode asks something of it:

- `mode: pvc` gives it its own claim. Its class is
  `storage.persistence.iscc.storageClassName` (default `premium-rwo`), which
  does not follow the CAS class; a class the cluster does not have leaves the
  claim and its storage pod Pending.
- `mode: emptyDir` requires `storage.persistence.iscc.emptyDir.sizeLimit`.
- `mode: hostPath` with a filesystem-backed ISCC requires
  `storage.persistence.iscc.hostPath.path` to be set whenever CAS is a raw
  block device or `cas.hostPath.path` is not the chart default. Left on its
  default path next to a moved CAS, the render fails.

On a PVC-backed release, enabling a previously disabled ISCC or FSAC adds a
claim to the storage StatefulSet's `volumeClaimTemplates`. Kubernetes cannot update that in place,
and the chart refuses the upgrade before anything is applied, naming the added
claim template. An added claim name is not a rolling change. Follow
[Recreate the Storage StatefulSet](buildbarn-storage-operations.md#recreate-the-storage-statefulset):
its stopped recreation scales storage to zero, so every cache request fails
until storage is back, and it describes what to do when storage cannot be
stopped. Existing PVCs are retained and reattached, and the new claim starts
empty.

Persistence requires the **blocks, key-location map, and `persistent_state`** to
survive together. Changing an `inMemory` setting cannot recover an index already
lost on restart. The first switch starts empty, then future restarts can reuse
the history. Filesystem ISCC needs
no new claim for this switch. Raw-block ISCC on `mode: pvc` adds an `iscc-meta`
claim, which is again an added claim name; follow the same
[StatefulSet recreate runbook](buildbarn-storage-operations.md#recreate-the-storage-statefulset).
That claim's class is `storage.persistence.iscc.blockDevice.metadata.storageClassName`
(default `premium-rwo`). Set it to a class whose volumes are lost together
with the blocks class, or the index can outlive its blocks.

The bundled [raw Local SSD overlay](../custom-values/buildbarn-values-local-ssd-block.yaml)
persists all five stores on its provisioner's same-SSD metadata LV. These are the
ISCC settings from that layout; apply the complete overlay so its readiness
selector and the other stores' metadata paths are included. Follow the
[GKE validation runbook](buildbarn-gke-storage-validation.md) when changing the
node layout. Do not substitute a boot-disk directory for the metadata mount:

```yaml
storage:
  persistence:
    mode: hostPath
    blockDevice:
      allowHostPath: true
    iscc:
      enabled: true
      backend: blockDevice
      blockDevice:
        keyLocationMap: file
        size: 2Gi
        hostPath:
          devicePath: /dev/ephemeral/iscc
        metadata:
          size: 1Gi
          keyLocationMapSizeMi: 512
          hostPath:
            path: /mnt/stateful_partition/buildbarn-local-ssd/metadata/iscc
            type: Directory
```

The metadata mount must live on the same Local SSD storage as the blocks,
with a readiness gate verifying the actual mount and a paired reset when the
LVs/VG are replaced. `blockDevice.metadata.hostPath.path` has no default: the
render fails without it. `type: Directory` is the chart default for every raw
store's metadata directory.
The kubelet does not create the directory, so a missing metadata mount fails
the volume mount and the storage pod does not start, instead of an empty index
being created on the boot disk. Pre-create the directory inside the mounted
filesystem, not at the mountpoint itself, and reserve space for the 512MiB
index and checkpoint state. `metadata.size` does not provision or limit hostPath
space, and `Directory` does not verify the underlying filesystem identity.
Retaining old metadata over wiped blocks can report nonexistent blobs as present;
it is not a safe cold cache. To survive node replacement, use durable storage
for both pieces. `storage.persistence.mode` is global, so the chart cannot put
only ISCC on PVCs while other stores use hostPath. See
[What Survives a Restart](buildbarn-storage-operations.md#what-survives-a-restart).

FSAC, the File System Access Cache, is the sibling store used for input prefetching.
It is also enabled by default; the explicit setting is:

```yaml
storage:
  persistence:
    fsac:
      enabled: true
```

`RbeWorker` pools can use FSAC for input prefetching. Configure
`spec.config.generated.prefetching` and a virtual build directory on the pool;
the worker operator reads the FSAC store from the Buildbarn chart's shared
`common.libsonnet`.

## 2. Enable Scheduler Analysis

Turn on the feedback-driven analyzer and predeclare the multi-size-class queue for the platform you want to route.

```yaml
scheduler:
  sizeClassAnalysis:
    enabled: true
  predeclaredPlatformQueues:
    - platform:
        - name: pool
          value: sizeclass
      sizeClasses: [1, 2]
```

For a multi-class queue, `sizeClasses` must be positive and increasing. The largest class retries actions that failed on smaller classes, so it needs to be capable of running the full workload.

`predeclaredPlatformQueues` is required for multiple size classes. It keeps one queue alive per class even when a class temporarily has no workers, and it tells the scheduler which class is the largest retry class.

The platform properties and size classes here must exactly match the worker pools below.

`predeclaredPlatformQueues` is one list, and Helm does not merge lists: a
values file given later replaces the whole list. Add this queue to the list you
already have, and keep every queue whose pool can scale to zero. The scheduler
removes a queue that is no longer in the list once its last worker has been
gone for `scheduler.platformQueueWithNoWorkersTimeout`. Actions for that pool
then fail with `No workers exist`, and nothing scales the pool up.

This also starts [background learning](#background-learning), which has a
setting of its own to turn it off.

## 3. Create Matching Worker Pools

A worker's size class is `runners[].sizeClass`. With the bb-worker-operator, the chart exposes that as `spec.config.generated.sizeClass` on an `RbeWorker`.

Deploy at least two pools with the same platform and different size classes. This repository ships complete examples in `custom-values/rbeworkers/optional/sizeclass/worker-sizeclass-small.yaml` and `custom-values/rbeworkers/optional/sizeclass/worker-sizeclass-large.yaml`:

```yaml
apiVersion: bb.hermetiq.com/v1
kind: RbeWorker
metadata:
  name: worker-sizeclass-small
  namespace: hermetiq
spec:
  config:
    generated:
      commonConfigMapName: buildbarn-worker-config
      completedActionLoggerAddress: bep-nats-pub.hermetiq.svc.cluster.local:50091
      platformProperties:
        - name: pool
          value: sizeclass
      sizeClass: 1 # the large pool sets sizeClass: 2
      concurrency: 4
      virtualBuildDirectory:
        filePoolPath: /storage-worker-cas/file_pool
        filePoolSizeBytes: 34359738368
        maximumFilePoolFileCount: 200000
        maximumFilePoolSizeBytes: 25769803776
    rolloutOnChange: true
  replicas: 0
  autoscaling:
    enabled: true
    minReplicas: 0
    maxReplicas: 10
    prometheus:
      serverAddress: http://vmselect-vmks.hermetiq.svc.cluster.local:8481/select/0/prometheus
      sizeClass: "1" # the large pool sets sizeClass: "2"
      threshold: "4"
  # images is required by the CRD. Copy images.runner, images.worker, pod,
  # runner, storage, and worker settings from your base worker pool, for
  # example rbeworkers/worker-ubuntu22-04.yaml.
```

Important details:

- Do not list `worker-common.libsonnet` under `commonItems`. The operator projects its own copy. `commonItems` defaults to `[common.libsonnet]`, which is what you want.
- Keep `completedActionLoggerAddress` aligned with the BEP publisher service for your Hermetiq deployment. The value above matches the default `hermetiq` namespace; change it when deploying Hermetiq elsewhere.
- Use a distinct platform, such as `pool=sizeclass`, so these workers get their own queue. Do not mix default size class `0` workers with positive size classes in the same queue.
- The examples use a separate `emptyDir` CAS cache for each Pod. If you switch
  to `hostPath` cache storage, ensure two worker Pods on the same node never
  share a CAS read-cache path or blocks file.
- If both pools run on the same node type, size classes are nominal. That is fine for testing the ISCC path. Use different machine types when you want the classes to represent real resource differences.

## Driving It

Point a build at the size-class platform:

```text
--remote_default_exec_properties=pool=sizeclass
```

An action the scheduler has no history for starts on the smallest class, not
the largest. That first run is a short trial: its time limit is
`pageRank.minimumExecutionTimeout`, 10 seconds by default, or the action's own
timeout if that is shorter. An action that fails the trial or doesn't finish in
time runs again on the largest class with its full timeout.
[A new action's first runs](#a-new-actions-first-runs) follows one action
through this. Losing the ISCC history repeats the trials.

The analyzer only learns from executions. Cache hits do not teach it anything. A one-shot build where each action runs once will populate little useful history, and a fully cached rerun will not move the model forward. Repeated real executions of the same action shapes do.

For a controlled warmup, use a build that forces repeated executions, for example:

```text
bazel test //... --nocache_test_results --runs_per_test=20
```

As history accumulates, actions that fit a smaller class stay there, and the
rest go straight to the largest.

## What the analyzer learns

The analyzer keeps, for each action and size class, the outcomes of its last
`scheduler.sizeClassAnalysis.historySize` executions (32 by default): how long
each run took, or that it failed or timed out. An action is identified by its
command and platform, as above.

- **It does not see load.** It knows nothing about queue length or how busy a
  pool is, so it never moves an action to a smaller class because the largest
  class is busy. Size each class for the actions it gets; see
  [CPU per action](../custom-values/rbeworkers/README.md#cpu-per-action).
- **A failure on a smaller class is retried.** The action runs again on the
  largest class with its full timeout, and Bazel sees only that result.
- **A failure on the largest class pins the action there.** The failure,
  whether a test failure or a timeout, goes back to Bazel. The analyzer
  records only when it happened, not a timing. For
  `scheduler.sizeClassAnalysis.failureCacheDuration` after that, 86400 seconds
  by default, every run of the action goes straight to the largest class with
  its full timeout, and each new failure starts the period again.
  - A test that keeps timing out on the largest class therefore stays there.
    The fix is more CPU per slot on that class, not analyzer settings.
  - A change that breaks many tests sends all of them to the largest class
    for a day, possibly while that class is already busy. A shorter
    `failureCacheDuration`, such as a few hours, limits this. The cost is that
    an action that fails often comes back to a smaller class sooner, fails
    there, and is retried on the largest.
- **History decides where an action goes after that.** The analyzer compares
  the action's runs on each smaller class with its usual time on the largest.
  The better a class's record, the more often the action starts there. About
  one run in `historySize` goes to another class anyway, so that the history
  keeps up when an action changes.
- **An action that mostly fails on a smaller class mostly runs on the
  largest.** With [background learning](#background-learning), on by default,
  the analyzer tries it on the smaller class again after the run on the
  largest, so the build is not held up.

## A new action's first runs

Take a queue with size classes 1 and 2, the default settings, and an action
that takes 30 seconds on class 2.

1. **First run: a trial on class 1.** The time limit is 10 seconds. The action
   doesn't finish, so it runs again on class 2 with its full timeout and
   succeeds in 30 seconds. Bazel gets that result.
2. **The run on class 2 becomes the baseline.** The analyzer works out how
   long the action may take on class 1: the baseline times the ratio of the
   two classes raised to `pageRank.acceptableExecutionTimeIncreaseExponent`.
   With classes 1 and 2 and the default of 0.5 that is 1.41 times 30, or 42
   seconds. The time limit on class 1 is that times
   `pageRank.smallerSizeClassExecutionTimeoutMultiplier`, 64 seconds.
3. **Second run: class 2 again.** The 10-second trial says nothing about
   whether the action fits in 42 seconds, so the analyzer still has no timing
   for class 1. It runs the action on class 2 for the build. What follows
   depends on [background learning](#background-learning):
   - **On, the default.** After the run on class 2 succeeds, the analyzer runs
     the action once more on class 1 with the 64-second limit.
   - **Off.** Nothing follows. Every later run goes the same way, and the
     action stays on class 2.
4. **With background learning on, later runs use both timings.** If the
   background run took less than 42 seconds, the action mostly starts on class
   1 from now on. If it took longer or was stopped at 64 seconds, the action
   keeps running on class 2 for the build, with another background run on
   class 1 now and then.

An action that finishes its trial has a timing on class 1 but no baseline. Its
second run is on class 2 to get one, and its later runs go as in step 4.

## Background learning

Background learning is on by default from chart 1.2.2, wherever size class
analysis is. Without it, the only timing the analyzer
gets for a new action on a smaller class is the first trial, so an action that
takes longer than the trial's time limit stays on the largest class.

A background run is a second run of an action on a smaller class, after the
build already has its result from the largest class. With background learning
on, the analyzer asks for one in two cases:

- It has no usable timing for the action on the smaller class. The usual
  reason is step 3 above: the action did not finish its trial.
- The action's runs on the smaller class failed or were too slow more often
  than not.

In both, trying the smaller class first would probably hold up the build. A
background run:

- starts after the run on the largest class succeeds
- is not waited for by the build
- does not write to the Action Cache
- has a time limit worked out as in step 2
- adds what happened to the action's history

It applies to every predeclared queue with more than one size class. To turn it
off, let no background run wait:

```yaml
scheduler:
  sizeClassAnalysis:
    maximumQueuedBackgroundLearningOperations: 0
```

| Value under `scheduler.sizeClassAnalysis` | Default | What it does |
|---|---|---|
| `maximumQueuedBackgroundLearningOperations` | `1000` | How many background runs may wait in line per size class. `0` is off. The scheduler's documentation recommends the default. Runs beyond the limit are dropped, and the action gets another chance the next time it runs. |
| `backgroundLearningOperationPriority` | `0` | The REv2 priority of background runs. All of them share slots as one build would. Every 100 lower doubles that share, and every 100 higher halves it. |

A queue can set either value for itself, whatever the value for all queues is.
Add the key to the entry that queue already has in your values file. Don't put
the entry alone in a second values file: Helm would replace the whole list with
it, as [section 2](#2-enable-scheduler-analysis) describes.

```yaml
scheduler:
  predeclaredPlatformQueues:
    # ...your other queues, unchanged
    - platform:
        - name: pool
          value: sizeclass
      sizeClasses: [1, 2]
      maximumQueuedBackgroundLearningOperations: 200
```

With configuration reload on, a change to either value applies without a
scheduler restart.

What background learning costs:

- **The build's reported queue time goes up.** A worker reports a background
  run as one more action of the build that ran the action first, and the
  scheduler gives it the time at which that first run was queued. The
  background run can only start after the first run has finished. Anything
  that reads completed actions, Hermetiq included, therefore shows a queue wait
  for it that contains the whole first run: at least 30 seconds for the action
  above, even with idle workers. The build's queue time totals and percentiles
  rise, and the action is counted twice. Nothing in the report says which of
  the two runs was the background one.
- **Slots on the smaller class.** Each background run holds a slot until it
  finishes or reaches its time limit. Because all of them count as one build,
  a build that is waiting for slots still gets its share.
- **Pods in the smaller pool.** Background runs count toward the load that
  scales an `RbeWorker` pool, while they wait and while they run. A build with
  many actions the analyzer has not placed yet can scale the smaller pool up.
  A lower `maximumQueuedBackgroundLearningOperations` shortens the line of
  waiting runs. It does not limit how many run at once or how many pods the
  pool gets: that ceiling is the pool's `spec.autoscaling.maxReplicas`.
- **Most of it comes early.** The first builds after it is turned on, or after
  the ISCC history is lost, ask for the most background runs.

## Verify

The scheduler is metrics-first, so expect more signal from Prometheus than from logs. Port-forward the scheduler metrics endpoint on `:9980` and check:

```text
# worker pool registered under its class
buildbarn_builder_in_memory_build_queue_workers_created_total{...,size_class="1"}

# predeclared queues exist even before every class has workers
buildbarn_builder_in_memory_build_queue_invocations_created_total{...,size_class="2"}

# traffic moves toward smaller classes as the analyzer learns
buildbarn_builder_in_memory_build_queue_tasks_scheduled_total{...,size_class="1"}

# with background learning on, its runs on a smaller class are scheduled with do_not_cache="true"
buildbarn_builder_in_memory_build_queue_tasks_scheduled_total{...,size_class="1",do_not_cache="true"}
```

On the first builds, expect every new action on the smallest class for its
trial, and the ones that take longer again on the largest. After that, traffic
on the smaller class is the actions that fit there and, with background
learning on, background runs. Actions the client itself marks as not cacheable
also count as `do_not_cache="true"`.

Sudden remote failures usually mean the platform properties, predeclared queue,
and worker size classes do not line up exactly.
