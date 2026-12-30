# How a remote action reaches the right worker

When Bazel runs an action remotely, Buildbarn has to pick one worker pod, out of
all your pools, to run it. This page explains how it makes that choice, starting
from nothing, for the setups you are likely to have:

- several pools with different container images or tools
- several teams or projects sharing one cluster
- small and large workers for the same kind of action
- compilers that stay running between actions (persistent workers)
- pools that scale to zero when idle

This page explains the behaviour. The pages that tell you which values to set are
linked from each section and listed [at the end](#where-to-go-next).

## In short

- Bazel sends a list of **platform properties** with every action and an
  **instance name** with every request.
- Every worker pool announces a list of platform properties too, and optionally
  an instance name prefix.
- The scheduler sends an action to a pool only if the two lists are **exactly
  the same**. There is no "close enough". If no pool matches, the action fails
  with `No workers exist`.
- If several pools match, the one with the longest matching instance name
  prefix wins. That is how a team gets a pool of its own.
- Pools that announce the same properties can differ in **size class**. The
  scheduler learns from earlier runs which size an action needs.
- Actions that carry one of the two **persistent worker** properties match no
  pool's list, so the scheduler has a separate rule for them.

![Buildbarn remote execution: the path of one action from Bazel to a worker and back](../hermetiq-buildbarn-diagram.png)

The picture shows the whole trip of one action. This page is about two of its
steps: `bb-scheduler` putting the action in a queue, and a free worker taking it.

## The words used here

| Word | What it means |
|---|---|
| Action | One command Bazel wants to run, with its input files: one compile, one test. |
| Platform properties | A list of `name=value` pairs that says what the action needs, such as a container image. |
| Instance name | A label on every request. With Hermetiq it is your project ID, set with `--remote_instance_name`. |
| Worker pool | A set of identical worker pods, described by one `RbeWorker`. |
| Slot | A place in a worker pod that runs one action at a time. A pod has `concurrency` slots. |
| Queue | Where the scheduler keeps the actions that wait for one kind of worker. |
| Size class | A number that tells apart pools that announce the same properties but have pods of different sizes. |

## Where the configuration is

You set chart values and `RbeWorker` fields. The chart and the worker operator
turn them into the Jsonnet configuration that the scheduler and the workers
read. This page shows both: the values you set, and the Jsonnet they become.

The scheduler's configuration is in the `buildbarn-config` ConfigMap. The two
parts this page is about, `actionRouter` and `predeclaredPlatformQueues`, are in
its `scheduler-routing.libsonnet` file. To read yours:

```bash
kubectl -n <namespace> get configmap buildbarn-config -o jsonpath='{.data.scheduler-routing\.libsonnet}'
```

With configuration reload off, the same two parts are in `scheduler.jsonnet`
instead. Reload is on by default with Hermetiq's scheduler image.

## 1. Bazel says what the action needs

Platform properties come from your build. You set them for the whole build with
`--remote_default_exec_properties`, or for some targets with `exec_properties`
on a Bazel platform or target:

```text
build:remote --remote_instance_name=<project-id>
build:remote --remote_default_exec_properties=container-image=docker://ghcr.io/catthehacker/ubuntu:act-22.04
```

Every action of that build then arrives at the scheduler with:

```text
instance name:        <project-id>
platform properties:  container-image=docker://ghcr.io/catthehacker/ubuntu:act-22.04
```

To Buildbarn the properties are only text to compare. It does not pull the
image named in `container-image`, and it does not read a property such as
`EstimatedCPU` as a number.

## 2. A pool says what it offers

A pool is one `RbeWorker`. Its `platformProperties` are the list it announces,
and `images.runner` is the image its actions really run in. Keeping those two in
agreement is up to you:

```yaml
apiVersion: bb.hermetiq.com/v1
kind: RbeWorker
metadata:
  name: worker-ubuntu22-04
spec:
  config:
    generated:
      concurrency: 11            # slots in each pod
      platformProperties:        # what the pool announces
        - name: container-image
          value: docker://ghcr.io/catthehacker/ubuntu:act-22.04
  images:
    runner: ghcr.io/catthehacker/ubuntu:act-22.04@sha256:...   # what actions run in
```

The operator writes the worker's configuration from that. These are the fields
of it that the scheduler sees, shortened from the full file:

```jsonnet
runners: [{
  concurrency: 11,
  platform: {
    properties: [
      { name: 'container-image', value: 'docker://ghcr.io/catthehacker/ubuntu:act-22.04' },
    ],
  },
  // Only when the pool sets them; see sections 4 and 7:
  // instanceNamePrefix: 'project-a',
  // sizeClass: 1,
}],
```

When a pod of the pool starts, it connects to the scheduler and announces these
properties, along with the pool's instance name prefix and size class if it has
them. The scheduler keeps one queue for each distinct announcement. Free slots
ask the scheduler for the next action in their queue.

The pools that ship with this repository are listed under
[Pools](../custom-values/rbeworkers/README.md#pools) in the RBE worker manifests.

## 3. The scheduler compares the two lists

An action goes to a queue only if its list is the same as the queue's: the same
names, the same values, nothing missing and nothing extra. Names and values are
case sensitive.

| The action sends | A pool announces | Result |
|---|---|---|
| `container-image=…:act-22.04` | `container-image=…:act-22.04` | Runs in that pool |
| `container-image=…:act-24.04` | `container-image=…:act-22.04` | `No workers exist` |
| `container-image=…:act-22.04`, `network=off` | `container-image=…:act-22.04` | `No workers exist`: one property too many |

The error names what the action sent, which is the first thing to compare with
your pools:

```text
No workers exist for instance name prefix "<project-id>" platform {"properties":[{"name":"container-image","value":"…"}]}
```

This is the rule the chart gives the scheduler by default:

```jsonnet
actionRouter: {
  simple: {
    platformKeyExtractor: { action: {} },
    invocationKeyExtractors: [
      { correlatedInvocationsId: {} },
      { toolInvocationId: {} },
    ],
    initialSizeClassAnalyzer: {
      defaultExecutionTimeout: "1800s",
      maximumExecutionTimeout: "7200s",
    },
  },
},
```

`platformKeyExtractor: { action: {} }` means: look up the queue with the list
the action sent, unchanged. Section 5 covers `invocationKeyExtractors` and the
two timeouts, and section 7 the rest of `initialSizeClassAnalyzer`.

## 4. An instance name gives a team its own pool

A pool can set `spec.config.generated.instanceNamePrefix`. It then only takes
requests whose instance name starts with that prefix. A pool without a prefix
takes requests from everyone.

When several pools announce the same properties, the one with the longest
matching prefix gets the action:

| Pool | Announces | Prefix |
|---|---|---|
| Shared | `container-image=…:act-22.04` | none |
| Team A's | `container-image=…:act-22.04` | `project-a` |

Requests with the instance name `project-a` go to team A's pool. Everyone else's
go to the shared pool.

- **The choice is made once.** Team A's actions wait for team A's pool, even
  while the shared pool has free slots.
- **Prefixes match whole parts of the name.** Parts are separated by `/`. The
  prefix `project-a` matches `project-a` and `project-a/ci`, but not
  `project-ab`.

## 5. The action waits for a free slot

If the pool has a free slot, the action starts at once. If not, it waits in the
queue.

- **Builds share a pool fairly.** The chart groups waiting actions by build.
  When a slot becomes free, it goes to the build that has the fewest actions
  running, not to whichever action has waited longest. One large build can't
  keep a small one waiting.
- **An action that sets no timeout gets one.** It is
  `scheduler.defaultExecutionTimeout`, 1800 seconds unless you change it. An
  action that asks for more than `scheduler.maximumExecutionTimeout`, 7200
  seconds by default, is rejected.
- **A pool at zero still needs a queue.** KEDA adds pods to a pool when actions
  are queued or running for it. With no pods, no worker has announced the
  pool's properties, so the scheduler has to be told about the queue in
  `scheduler.predeclaredPlatformQueues`. Without that, it removes a queue
  `scheduler.platformQueueWithNoWorkersTimeout` (900 seconds by default) after
  its last worker has gone. Actions then fail with `No workers exist` and
  nothing wakes the pool. See
  [Scale-up from zero](../custom-values/rbeworkers/README.md#scale-up-from-zero).

In the Jsonnet of section 3, `invocationKeyExtractors` is the grouping by build:
first by the ID Bazel sends for a build, then by the ID of each invocation
within it. The two timeouts are in `initialSizeClassAnalyzer`.

`scheduler.predeclaredPlatformQueues` is one list, and Helm does not merge
lists: a values file given later replaces the whole list, not single entries.
The list you end up with has to contain every queue you want to keep. A queue
that is no longer in it is removed as described above, and its pool at zero
replicas is then never woken. The snippets in sections 7 and 8 each show one
entry. Add that entry to the list you already have.

A queue is declared with the pool's list and, for a team's own pool from
section 4, its prefix:

```yaml
scheduler:
  predeclaredPlatformQueues:
    - platform:
        - name: container-image
          value: docker://ghcr.io/catthehacker/ubuntu:act-22.04
      sizeClasses: [0]
    - instanceNamePrefix: project-a
      platform:
        - name: container-image
          value: docker://ghcr.io/catthehacker/ubuntu:act-22.04
      sizeClasses: [0]
```

The chart renders that as:

```jsonnet
predeclaredPlatformQueues: [
  {
    platform: { properties: [{"name":"container-image","value":"docker://ghcr.io/catthehacker/ubuntu:act-22.04"}] },
    sizeClasses: [0],
  },
  {
    instanceNamePrefix: "project-a",
    platform: { properties: [{"name":"container-image","value":"docker://ghcr.io/catthehacker/ubuntu:act-22.04"}] },
    sizeClasses: [0],
  },
],
```

`sizeClasses: [0]` is a pool without size classes. Section 7 has the other kind.

## 6. When Bazel's list and the pool's list differ

Sometimes you can't make the two lists agree: clients send properties you don't
control, or you want anything unknown to run somewhere instead of failing. The
scheduler can then swap the action's list for another one before it looks for a
queue. `scheduler.actionRouter.mode` selects how:

| Mode | What it does |
|---|---|
| `simple` | Uses the list as the client sent it. This is the default. |
| `demultiplexing` | Leaves the lists you name alone and sends every other action to one catch-all pool. |
| `custom` | Your own rules: "if the list is exactly this, use that pool". |

For example, to keep one image's actions on their own pool and send everything
else to a pool that announces `pool=catch-all`:

```yaml
scheduler:
  actionRouter:
    mode: demultiplexing
    backends:
      - platform:
          properties:
            - name: container-image
              value: docker://ghcr.io/catthehacker/ubuntu:act-22.04
    catchAll:
      platform:
        properties:
          - name: pool
            value: catch-all
```

The chart renders that as follows. Each `simple` block also has the
`invocationKeyExtractors` and `initialSizeClassAnalyzer` of section 3, left out
here:

```jsonnet
actionRouter: {
  demultiplexing: {
    platformKeyExtractor: { action: {} },
    backends: [
      {
        instanceNamePrefix: "",
        platform: {
          properties: [
            { name: "container-image", value: "docker://ghcr.io/catthehacker/ubuntu:act-22.04" },
          ],
        },
        actionRouter: {
          simple: {
            platformKeyExtractor: { action: {} },
          },
        },
      },
    ],
    defaultActionRouter: {
      simple: {
        platformKeyExtractor: {
          static: {
            properties: [
              { name: "pool", value: "catch-all" },
            ],
          },
        },
      },
    },
  },
},
```

An action whose list is exactly a backend's `platform` keeps its list
(`action`). Any other action gets the fixed list under `static`, whatever it
sent.

A rewrite only changes which queue is looked up. The action itself, its cache
key and the image it runs in stay as they were, so the pool an action is sent to
has to be able to run it. See
[Scheduler action routing](../charts/buildbarn/docs/action-routing.md).

## 7. Small and large workers: size classes

Some actions need 2 CPUs and some need 16. With one pool, every slot has to be
sized for the largest. Size classes let two or more pools announce the same
properties and differ only in size:

| Pool | Announces | `sizeClass` |
|---|---|---|
| `worker-sizeclass-small` | `pool=sizeclass` | 1 |
| `worker-sizeclass-large` | `pool=sizeclass` | 2 |

Both pools serve one queue, which has a separate line for each class. The
scheduler decides which line each action joins.

- **The number does not size anything.** A pool's `resources` and
  `concurrency` decide how much CPU and memory one action gets. Choose the
  numbers in proportion to that, such as 1 and 2 when an action gets twice the
  CPU in the larger pool. The scheduler uses the ratio between two classes to
  decide how much longer an action may take on the smaller one.
- **Without analysis, every action starts small.** It runs on the smallest
  class and is retried on the largest if it fails. This is what you get while
  `scheduler.sizeClassAnalysis.enabled` is `false`. The chart's default, `auto`,
  turns analysis on for a predeclared queue with several size classes.
- **With analysis, the scheduler learns from earlier runs.** It remembers how
  the last runs of an action went on each class, 32 of them by default: how
  long they took, or that they failed. From that it works out which class to
  try first.
- **A new action gets a short trial.** The first time the scheduler sees an
  action, it tries the smallest class with a short timeout, 10 seconds by
  default (`pageRank.minimumExecutionTimeout`). If the action doesn't finish,
  it runs on the largest class.
- **Background learning finds longer actions that fit a smaller class.** The
  next time such an action runs, it runs on the largest
  class for the build. Then the scheduler runs it once more on the smaller
  class, with a longer time limit worked out from the run on the largest. The
  build doesn't wait for that run. Each of these runs is also reported as a
  second action of the build and uses a slot. Background learning is on by
  default; without it, such an action stays on the largest class. See
  [Background learning](iscc-size-classes.md#background-learning).
- **"The same action" means the same command and platform properties.** Input
  files are ignored, so what the scheduler learned still applies after you edit
  a source file.
- **A failure on a smaller class is retried on the largest.** The action runs
  again there with its full timeout, and Bazel only sees that result. The
  largest class therefore has to be able to run everything, and an action that
  really fails runs twice the first time.
- **Only real runs teach it.** Cache hits don't, and it knows nothing about how
  busy a pool is.

The **Initial Size Class Cache (ISCC)** is where this history is kept. It is a
store in Buildbarn storage, on by default (`storage.persistence.iscc.enabled`).
If it is lost, builds still work. The scheduler has to learn again, which costs
extra runs on classes that turn out to be too small.

A queue with more than one size class must be listed in
`scheduler.predeclaredPlatformQueues` with its `sizeClasses`. These are the
defaults under `sizeClassAnalysis`; a limit of `0` turns background learning
off:

```yaml
scheduler:
  sizeClassAnalysis:
    enabled: auto
    maximumQueuedBackgroundLearningOperations: 1000
  predeclaredPlatformQueues:
    # ...your other queues, unchanged
    - platform:
        - name: pool
          value: sizeclass
      sizeClasses: [1, 2]
```

With analysis on, the chart adds `feedbackDriven` to every
`initialSizeClassAnalyzer`. With a background learning limit set, it also adds
that limit and the priority of those runs to the queue:

```jsonnet
initialSizeClassAnalyzer: {
  defaultExecutionTimeout: "1800s",
  maximumExecutionTimeout: "7200s",
  feedbackDriven: {
    failureCacheDuration: "86400s",
    historySize: 32,
    pageRank: {
      acceptableExecutionTimeIncreaseExponent: 0.5,
      smallerSizeClassExecutionTimeoutMultiplier: 1.5,
      minimumExecutionTimeout: "10s",
      maximumConvergenceError: 0.002,
    },
  },
},
```

```jsonnet
predeclaredPlatformQueues: [
  {
    platform: { properties: [{"name":"pool","value":"sizeclass"}] },
    sizeClasses: [1,2],
    // After an action succeeds on the largest size class, the analyzer may run
    // it again on a smaller one to learn whether it fits there.
    maximumQueuedBackgroundLearningOperations: 1000,
    backgroundLearningOperationPriority: 0,
  },
],
```

| Jsonnet field | What it is |
|---|---|
| `historySize` | How many runs per class the scheduler remembers for an action. |
| `failureCacheDuration` | How long an action that failed on the largest class goes straight back there. |
| `minimumExecutionTimeout` | The time limit of a new action's trial. |
| `acceptableExecutionTimeIncreaseExponent` | How much slower than on the largest class an action may be on a smaller one. |
| `smallerSizeClassExecutionTimeoutMultiplier` | How far past that an action may run on a smaller class before it is stopped and retried. |
| `maximumQueuedBackgroundLearningOperations` | How many background runs may wait per size class. Left out while background learning is off. |

The setup, what each value does to a build and what to check are in
[Buildbarn size-class worker pools](iscc-size-classes.md).

## 8. Tools that stay running: persistent workers

Starting a JVM-based compiler for every action is slow. A persistent worker is a
compiler that stays running and takes one action after another. This feature is
experimental and off by default.

It needs a rule of its own because of two properties:

1. With `--experimental_remote_mark_tool_inputs`, Bazel adds
   `persistentWorkerKey=<hash of the tool>` to each action that can use a
   persistent worker. Other actions don't get it. A target whose tool needs
   the JSON worker protocol with Bazel 9 or earlier also sets
   `persistentWorkerProtocol=json` in its `exec_properties`, and that property
   is on every action of the target, whether or not the action can use a
   persistent worker.
2. No pool can announce `persistentWorkerKey`, because the value is different
   for every tool and changes when the tool does, and no pool announces
   `persistentWorkerProtocol`. Compared as in step 3, these actions would
   match nothing.
3. So with `persistentWorkers.enabled: true`, the scheduler first checks whether
   an action has either property. If it does, the scheduler swaps the action's
   whole list for `pool=persistent-workers`. If not, the action is handled as
   in the sections above.
4. The pool that announces `pool=persistent-workers` gets these actions. Among
   its pods, the scheduler prefers the one that last ran the same tool, because
   that tool is probably still running there.
5. The pod gives an action that has a `persistentWorkerKey` to an idle
   persistent worker with the same key, or starts one and keeps it for the next
   action. An action that has only `persistentWorkerProtocol` runs in that pod
   as an ordinary process, and nothing is kept for the next one.

| Action | Bazel sends | Queue looked up | Runs in |
|---|---|---|---|
| C++ compile | `container-image=…:act-22.04` | the same | `worker-ubuntu22-04` |
| Java compile | `container-image=…:act-22.04`, `persistentWorkerKey=ab12…` | `pool=persistent-workers` | `worker-persistent`, in a persistent worker |
| Java compile of a JSON-protocol target | the same, plus `persistentWorkerProtocol=json` | `pool=persistent-workers` | `worker-persistent`, in a persistent worker |
| Another action of that target | `container-image=…:act-22.04`, `persistentWorkerProtocol=json` | `pool=persistent-workers` | `worker-persistent`, as an ordinary process |

The values are one switch and a queue for the pool:

```yaml
persistentWorkers:
  enabled: true
scheduler:
  predeclaredPlatformQueues:
    # ...your other queues, unchanged
    - platform:
        - name: pool
          value: persistent-workers
      sizeClasses: [0]
```

The chart wraps the router you already have in a check for the two property
names. `absentActionRouter` is the router of section 3, shortened here:

```jsonnet
actionRouter: {
  platformPropertyPresence: {
    platformPropertyNames: ['persistentWorkerKey', 'persistentWorkerProtocol'],
    presentActionRouter: {
      simple: {
        platformKeyExtractor: { static: { properties: [{ name: 'pool', value: 'persistent-workers' }] } },
        // Prefer a pod that already runs the tool for this tenant.
        invocationKeyExtractors: [
          { platformPropertyName: 'persistentWorkerKey' },
          { correlatedInvocationsId: {} },
          { toolInvocationId: {} },
        ],
        initialSizeClassAnalyzer: {
          defaultExecutionTimeout: "1800s",
          maximumExecutionTimeout: "7200s",
        },
      },
    },
    // Every other action: scheduler.actionRouter, unchanged.
    absentActionRouter: {
      simple: {
        platformKeyExtractor: { action: {} },
      },
    },
  },
},
predeclaredPlatformQueues: [
  {
    platform: { properties: [{"name":"pool","value":"persistent-workers"}] },
    sizeClasses: [0],
    // Let slots keep using the same tool while actions are queued.
    workerInvocationStickinessLimits: ['300s'],
  },
],
```

`static` is the swap of step 3. Putting `persistentWorkerKey` first in
`invocationKeyExtractors` groups waiting actions by tool, which together with
`workerInvocationStickinessLimits` is the preference of step 4.

Two things follow from the swap in step 3:

- **All such actions run in the persistent worker pool's image.** The rest of
  their list, `container-image` included, plays no part. If your builds ask for
  different images, their Java compiles still share one pool and one image. So
  does every other action of a target that sets `persistentWorkerProtocol`,
  such as its tests. To change that, give an image its own pool, as below.
- **A team can have a private one.** Instance names work as in section 4: a
  persistent worker pool with an `instanceNamePrefix` takes that team's
  actions, and the pool without one takes the rest.

### A persistent worker pool for one image

`persistentWorkers.pools` lists platforms that get a pool of their own:

```yaml
persistentWorkers:
  enabled: true
  pools:
    - platform:
        - name: container-image
          value: docker://registry.example.com/build/ubuntu:24.04
      pool: persistent-workers-ubuntu24-04
```

Step 3 then has one more part. The scheduler removes the two persistent worker
properties from the action's list and compares the rest with each entry, exactly as
in section 3. If an entry is the same, the list becomes `pool=` and that entry's
`pool`. If none is, it becomes `pool=persistent-workers` as before.

| Action | Bazel sends | Queue looked up |
|---|---|---|
| Java compile in the listed image | `container-image=…/ubuntu:24.04`, `persistentWorkerKey=ab12…` | `pool=persistent-workers-ubuntu24-04` |
| Java compile in another image | `container-image=…:act-22.04`, `persistentWorkerKey=ab12…` | `pool=persistent-workers` |
| C++ compile in the listed image | `container-image=…/ubuntu:24.04` | the same |

The last row shows that the image still needs an ordinary pool for its other
actions. This needs `bb-scheduler` v1.2.1-beta.2 or later, which the chart's default is; see
[Give a container image its own pool](../charts/buildbarn/docs/persistent-workers.md#give-a-container-image-its-own-pool).

See [Persistent workers](../charts/buildbarn/docs/persistent-workers.md) for
which builds gain, how to turn it on and how to size the pool.

## 9. One build, five actions

Four pools from this repository's examples:

| Pool | Announces | Size class |
|---|---|---|
| `worker-ubuntu22-04` | `container-image=…:act-22.04` | none |
| `worker-sizeclass-small` | `pool=sizeclass` | 1 |
| `worker-sizeclass-large` | `pool=sizeclass` | 2 |
| `worker-persistent` | `pool=persistent-workers` | none |

Take a build that uses `--experimental_remote_mark_tool_inputs`. Its compile
actions use a Bazel platform whose `exec_properties` are
`container-image=…:act-22.04`, and its tests use a second platform whose
`exec_properties` are `pool=sizeclass`:

| Action | Bazel sends | What the scheduler does | Runs in |
|---|---|---|---|
| C++ compile | `container-image=…:act-22.04` | Finds the queue with the same list | `worker-ubuntu22-04` |
| Java compile | `container-image=…:act-22.04`, `persistentWorkerKey=ab12…` | Sees the key and looks up `pool=persistent-workers` | `worker-persistent` |
| Quick test | `pool=sizeclass` | Finds the queue; earlier runs were fine on class 1 | `worker-sizeclass-small` |
| Heavy test | `pool=sizeclass` | Finds the queue; earlier runs timed out on class 1 | `worker-sizeclass-large` |
| Test with a typo, `pool=sizeclas` | `pool=sizeclas` | Finds no queue with that list | Fails: `No workers exist` |

## 10. When an action doesn't land where you expect

| What you see | Usual cause | Where to look |
|---|---|---|
| `No workers exist … platform {…}` | The list in the message differs from every pool's list, often by one property or one character. | Compare it with each pool's `platformProperties`; [how matching works](../charts/buildbarn/docs/action-routing.md#how-matching-and-ordering-work) |
| `No workers exist` for a pool that works at other times | The pool was at zero and its queue is not predeclared. | [Scale-up from zero](../custom-values/rbeworkers/README.md#scale-up-from-zero) |
| Actions wait and never start | The pool can't get pods: they are Pending, or the pool is at `maxReplicas`. | [Pod scheduling](../custom-values/rbeworkers/README.md#pod-scheduling) |
| A team's actions wait while another pool is idle | The team has a private pool, and its actions only go there. | Section 4 |
| Java or Kotlin compiles run in a different image from the rest of the build | They went to the shared persistent worker pool, which has one image. | [A persistent worker pool for one image](#a-persistent-worker-pool-for-one-image) |
| Most actions run on the largest class | Too little history, a build that was mostly cache hits, recent failures, or actions that take longer than the trial while background learning is off, which is the default. | [What the analyzer learns](iscc-size-classes.md#what-the-analyzer-learns), [Background learning](iscc-size-classes.md#background-learning) |

## Where to go next

| To do this | Read |
|---|---|
| Add or change a worker pool | [RBE worker manifests](../custom-values/rbeworkers/README.md) |
| Map a client's properties to a pool, or add a catch-all pool | [Scheduler action routing](../charts/buildbarn/docs/action-routing.md) |
| Run small and large workers for one platform | [Buildbarn size-class worker pools](iscc-size-classes.md) |
| Keep compilers running between actions | [Persistent workers](../charts/buildbarn/docs/persistent-workers.md) |
| Choose slots, CPU and memory for a pool | [CPU per action](../custom-values/rbeworkers/README.md#cpu-per-action) |
| Change queues and routing without restarting the scheduler | [Change queues and routing without a restart](scheduler-handover.md#change-queues-and-routing-without-a-restart) |
| Set the Bazel flags | [Bazel client settings](bazel-client-settings.md) |
