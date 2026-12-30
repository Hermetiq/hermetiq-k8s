# Upgrade the Buildbarn scheduler while builds run

The Buildbarn scheduler keeps its queue, and its record of running actions, in
memory. A plain restart loses both: Bazel submits every unfinished action again,
and a build with few retries can fail. Two features avoid that:

- **Handover.** A scheduler Pod passes its queue and running actions to its
  replacement before it stops. Running actions keep running, and Bazel sees no
  error.
- **Reload.** The scheduler picks up changes to its worker queues and action
  routing without a restart.

Both are on by default with the chart's scheduler image: reload from chart
1.2.1, handover from chart 1.2.2. You can use either on its own.

> **Images.** The chart's default scheduler image, Hermetiq's `bb-scheduler`,
> supports both; upstream's does not. Handover also needs Hermetiq's
> `bb-scheduler-coordinator` image, which the chart pulls from Hermetiq's public
> registry by default (chart 1.2.1 and later).

## What handover covers

| Event | What happens |
| --- | --- |
| `helm upgrade` or `kubectl rollout restart` | The new Pod takes over the queue, then the old one stops |
| Node drain or Pod eviction | The leader hands over to the standby, or waits for a replacement if there is none |
| New configuration that the scheduler can't start with | The new Pod never takes over, the rollout stalls, and the old scheduler keeps serving |
| Scheduler crash, or a node lost without warning | **The queue is lost**, as without handover |

On a three-zone GKE cluster running Envoy builds, leadership moved 2 to 4
seconds after a rollout or eviction, with about 200 actions queued or running.
Those actions finished without retries, and each ran once.

## Turn it on

From chart 1.2.2 there is nothing to set. You need Kubernetes 1.30 or later and
the chart's scheduler image, or your own build of Hermetiq's. The chart then
runs two scheduler Pods, on different nodes where it can: one leads, and the
other forwards requests to it and stands by.

`scheduler.handover.enabled` is `auto`. It leaves handover off with upstream's
scheduler image, with in-cluster mTLS until you set it to `true` (see
`peerServerName` below), and with a few overrides that the
[chart README](../charts/buildbarn/README.md#optional-configuration-reload-and-scheduler-handover)
lists. The notes that Helm prints say whether it is on. Set `false` to turn it
off.

With charts 1.2.0 and 1.2.1, turn it on yourself:

```yaml
scheduler:
  replicas: 2
  podAntiAffinity:
    enabled: true
  podDisruptionBudget:
    enabled: true
  handover:
    enabled: true
```

**Do the first upgrade while no builds are running.** A scheduler without
handover can't pass on its queue, so the upgrade that turns it on, such as the
one to chart 1.2.2, loses it. The same applies if you later turn handover off.

Don't raise `scheduler.replicas` without handover. Each Pod would keep its own
queue, and clients and workers would be split between them.

## Check that it works

The Lease names the Pod that leads:

```bash
kubectl -n NAMESPACE get lease scheduler-ubuntu22-04
kubectl -n NAMESPACE get pods -l app=scheduler
```

Each Pod should show `2/2` ready: the scheduler and its coordinator. The
scheduler container may restart once or twice in its first seconds, when it
starts before the coordinator's first health check succeeds.

To try a handover, start a build with actions that take a minute or so, then:

```bash
kubectl -n NAMESPACE rollout restart deployment/scheduler-ubuntu22-04
kubectl -n NAMESPACE get lease scheduler-ubuntu22-04 --watch
```

The holder changes within seconds, and the build carries on. The old Pod stays
in `Terminating` while it relays results for calls that were open on it, for up
to 29 minutes. That is expected.

## Change queues and routing without a restart

With reload on, change these values and run `helm upgrade` as usual. In chart
1.2.1 and later, `scheduler.configurationReloadInterval` defaults to `auto`:
every 30 seconds with Hermetiq's scheduler image (the chart's default), and off
with upstream's `ghcr.io/buildbarn/bb-scheduler`, which doesn't support it. Set
an interval such as `10s` to choose it, or `""` to turn reload off. With chart
1.2.0, set it yourself; turning it on or off rolls the scheduler once.

So adding a worker pool only needs its queue added to
`scheduler.predeclaredPlatformQueues` and a `helm upgrade`: the scheduler picks
the queue up within about two minutes, without a restart.

| Change | Applied without a restart |
| --- | --- |
| Add or remove an entry in `scheduler.predeclaredPlatformQueues` | Yes |
| Change `scheduler.actionRouter`, the default and maximum execution timeouts, or the tuning under `scheduler.sizeClassAnalysis` | Yes, for new actions |
| Change the `sizeClasses` of an existing queue | No. It is reported as pending, and applies at the next rollout |
| Any other scheduler setting, including turning `sizeClassAnalysis` on or off, which `auto` does with the first queue that has several size classes | No. The upgrade rolls the scheduler |

Kubernetes takes up to about 90 seconds to update the mounted file. A removed
queue goes away once it has had no workers for
`platformQueueWithNoWorkersTimeout`, 15 minutes by default.

To apply a pending size-class change, roll the scheduler. With handover on, the
queue survives.

**A rejected change is silent to Helm.** If the new queues or routing are
invalid, none of the change is applied and the previous settings stay in
effect, but `helm upgrade` still succeeds. The scheduler logs only rejected
reloads, so this prints nothing while reloads succeed:

```bash
kubectl -n NAMESPACE logs -l app=scheduler -c scheduler --since=5m | grep -i reload
```

To see successful reloads, read the leader's metrics:

```bash
for pod in $(kubectl -n NAMESPACE get pods -l app=scheduler -o name); do
  kubectl get --raw "/api/v1/namespaces/NAMESPACE/pods/${pod#pod/}:9980/proxy/metrics" |
    grep -E '^buildbarn_scheduler_(configuration_reloads_total|predeclared_platform_queues_pending_restart)'
done
```

Fix a rejected change soon. The running scheduler is unaffected, but one that
restarts reads the same file and won't start.

## What to alert on

The chart doesn't ship alerts for these. The second expression applies to the
leader, which is the only Pod that reloads.

| Condition | Expression |
| --- | --- |
| A configuration change was rejected | `increase(buildbarn_scheduler_configuration_reloads_total{result="Failure"}[10m]) > 0` |
| A change is waiting for a rollout | `buildbarn_scheduler_predeclared_platform_queues_pending_restart > 0` |

## Troubleshooting

**The rollout doesn't finish, and the new Pod keeps restarting.** It couldn't
take over, and the old scheduler is still serving. Read why:

```bash
kubectl -n NAMESPACE logs POD -c scheduler --previous
kubectl -n NAMESPACE logs POD -c coordinator
```

Then correct the values and upgrade again, or run `helm rollback`.

**`Lease reconciliation error` in the coordinator log.** A few at startup are
normal. If they continue, check that the scheduler's ServiceAccount can read and
update Leases and read Pods in its namespace.

**`Coordinator fenced this scheduler`.** The scheduler lost its leadership, or
couldn't confirm it, and stopped rather than risk two leaders. If it happens
outside startup, check the scheduler's CPU limit: the coordinator expects it to
answer a health check within 100 ms.

**Bazel reports a retry after a node drain.** The node went away before the old
Pod finished relaying. The cluster autoscaler and spot reclaims can allow less
time than the Pod's 30-minute grace period. The action isn't run again: Bazel
reconnects to it through the new leader.

**Workers scale up more than expected after a rollout.** Early builds of the
scheduler image kept reporting the work they had handed over until they exited.
Update the image.

## Settings

All are under `scheduler.handover`, and the defaults suit most installations.

| Setting | Default | Meaning |
| --- | --- | --- |
| `relayDrainPeriod` | `1740s` | How long a stopping scheduler waits for a successor and for open calls to finish |
| `terminationGracePeriodSeconds` | `1800` | Must be longer than `relayDrainPeriod` |
| `adoptionWindow` | `15s` | How long the new leader waits for a worker to report an action it was running, before queueing the action again |
| `recoveredOperationGracePeriod` | `30s` | How long the new leader keeps an action with no client attached |
| `coordinator.leaseDurationSeconds` | `10` | How long after a crash before another Pod can lead |
| `port` | `8985` | Port for traffic between scheduler Pods |
| `peerServerName` | `scheduler` | With in-cluster mTLS, a DNS name on the scheduler's certificate |

See the [chart README](../charts/buildbarn/README.md#optional-configuration-reload-and-scheduler-handover)
for image requirements, RBAC, NetworkPolicy and mTLS.
