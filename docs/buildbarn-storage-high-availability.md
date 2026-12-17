# High availability for Buildbarn storage

Hermetiq's fork of bb-storage adds a high-availability (HA) mode to
Buildbarn's sharded storage. With it on, builds keep running while a storage
pod is down, whether it was taken down on purpose or failed: a rolling
restart, an upgrade, a node drain, a crashed pod, a failed node or a lost
disk. Upstream Buildbarn keeps each cached item on one storage shard, so each
of those events fails builds until the shard is back.

The mode is opt-in. It keeps every item on two storage pods, in different
zones where the cluster has them, and every call uses whichever copy answers.
This page says what the mode covers, why the copies are placed the way they
are, how it works, and what it does not handle yet.

It is written for people who run or maintain Buildbarn. To turn the mode on
with this repository's chart, see
[High availability for storage](../charts/buildbarn/README.md#high-availability-for-storage)
in the Buildbarn chart README.

**Contents**
- [In short](#in-short)
- [What it covers](#what-it-covers)
- [The problem](#the-problem)
- [Two ways to keep a second copy](#two-ways-to-keep-a-second-copy)
- [Why spread copies](#why-spread-copies)
- [How it works](#how-it-works)
- [What it costs](#what-it-costs)
- [What it does not handle](#what-it-does-not-handle)
- [What has been tested](#what-has-been-tested)
- [Where the code is](#where-the-code-is)
- [References](#references)
- [Appendix: the arithmetic](#appendix-the-arithmetic)

## In short

- **The problem:** with one copy of each item, one storage pod down fails
  nearly every remote action until the pod is back. Every rolling restart,
  upgrade and node drain causes that outage once per storage pod.
- **What HA gives you:** no single storage pod is a point of failure for
  builds. Builds keep running through any event that takes one storage pod
  down at a time. That covers routine maintenance, because Kubernetes
  restarts and drains storage pods one at a time, and it covers the single
  failures: a crashed pod, a failed node, a lost disk, a pod that hangs.
- **How:** a `replication` block on Buildbarn's `sharding` backend. Each
  item's first copy stays on the shard `sharding` picks today, and a second
  copy goes to the item's best-ranked shard in another zone. Reads, writes
  and lookups use whichever copy answers.
- **Rolling restarts:** a write that reached only one pod leaves a note with
  that pod to copy the item to the other. A restarted pod reports ready only
  once it has been handed everything it missed, so Kubernetes never stops the
  pod that holds an item's only copy.
- **Why this layout:** mirrored pairs of storage pods were the other option.
  With pairs, a down pod's partner serves twice its usual reads. With spread
  copies, the reads spread over many pods: 12 pods carry about 10 pods' worth
  of reads through a failure, where pairs carry 6.
- **What it costs:** twice the disk for the same retention, and writes and
  lookups that go to two pods.
- **Where it stops:** two storage pods down at once that hold both copies of
  the same items. Calls for those items fail until one of the pods is back:
  about 2.8% of items, for two pods in different zones of a 12-pod, two-zone
  cluster. A zone outage leaves one copy of every item up, but this version
  is not built or tested for one.
- **Evidence:** the fork's tests run every call against storage that fails,
  hangs or has lost an item, and replay a rolling restart. On a three-zone
  test cluster, each storage pod was held down in turn: new builds succeeded
  and every earlier result was read back. A crash or node loss in the middle
  of a build has not been tried yet.
- **Status:** merged in
  [Hermetiq/bb-storage](https://github.com/Hermetiq/bb-storage)
  ([pull request 20][pr20]) and supported by this chart as
  `storage.replication`, which is off by default. It has not been proposed to
  upstream Buildbarn yet; [Where the code is](#where-the-code-is) lists what
  such a proposal would change.

Terms used on this page:

| Term | Meaning |
|---|---|
| High availability (HA) | Builds keep running while a storage pod is unavailable. |
| Shard, storage pod | One storage server. In this chart each shard is one pod of the storage StatefulSet, `storage-0`, `storage-1` and so on. |
| Client | A process that reads and writes the shards: the frontend that Bazel talks to, the scheduler and the workers. |
| Home | One of the two shards that hold an item. |
| Failure domain, zone | A group of pods that can fail together. In this chart, the zone of the pod's node. |
| Hint | A note, held by the home that stored a write, to copy the item to the home that missed it. |
| Miss, failure | A miss means the cache says it does not have an item, and Bazel uploads it again or reruns the action that made it. A failure means a remote action or build ends with an error. |

## What it covers

The mode is built for one storage pod down at a time. Planned and unplanned
events both arrive that way:

- **Planned:** Kubernetes restarts the pods of the storage StatefulSet one at
  a time, and the chart's PodDisruptionBudget lets a node drain evict one at
  a time.
- **Unplanned:** the chart puts each storage pod on its own node, so a failed
  node or disk takes one storage pod with it.

| Event | With one copy of each item | With HA on |
|---|---|---|
| Rolling restart of the storage pods: a configuration change, a chart upgrade, a new image | Nearly every remote action fails while each pod restarts, once per pod | Builds keep running. Each restarted pod is handed what it missed before the next pod stops |
| Node drain or node pool upgrade | The same outage for each storage pod that moves | Builds keep running. One storage pod is evicted at a time, and the next waits until it has caught up |
| A storage pod crashes | Builds fail until it is serving again | Builds keep running. What the pod wrote since its last sync to disk is still on the other home, and is copied back as builds use it |
| A node fails or loses power | Builds fail until the pod is running on another node with its volumes. In trials on GKE that took two minutes at best, and more than 20 when the failed VM stayed off and nobody stepped in | Builds keep running on the other copies for as long as that takes. Set `storage.grpcClient.keepalive`: without it, clients can take more than 15 minutes to notice that the node is gone, and each call to it waits `backendTimeout` first |
| A storage volume is lost or replaced | Every item on it is gone from the cache and is built again | Every item that had two copies is still on its other home. The empty pod is refilled as builds use those items |
| A storage pod hangs, for example on a disk that stops responding | Calls to it wait until their deadline | Each call waits `backendTimeout`, 5 seconds in this chart, then uses the other home. Builds slow down but do not fail |

To a client, a restart, a drain and a failed node are one event: a storage pod
stops answering. The other three differ: a crash also loses the pod's unsynced
writes, a lost volume brings the pod back empty, and a hung pod keeps its
connections open. All of them have been tried on a cluster. See
[What has been tested](#what-has-been-tested).

Not covered yet:

- **Two storage pods down at once that hold the same items.** Calls for the
  items with both copies on those pods fail until one of them is back. Two
  pods in the same zone share no items.
- **A zone outage.** An item's two copies are in different zones, so one copy
  of every item stays up, but this version is not built or tested for it.

[What it does not handle](#what-it-does-not-handle) has the full list.

## The problem

Buildbarn's `sharding` backend scores every shard for an item's digest with
rendezvous hashing ([ADR 0011][adr11]) and stores the item on the
best-scoring shard, and only there ([`sharding_blob_access.go`][up-sharding]).
A lookup of many digests calls every shard that owns one of them, and fails if
any of those calls fails. Nothing in `sharding` bounds a call to one shard or
routes around a shard that is down.

Digests are effectively random, so almost every build depends on every shard.
With 12 shards, an action with 50 inputs has at least one input on a given
shard 99% of the time, and a large file stored as 30 chunks has a chunk there
93% of the time. While one storage pod is down, nearly every remote action
fails. A crash, a node drain and each step of a rolling upgrade are all that
same outage.

Upstream's storage design record describes the same effect
([ADR 0002, "Adding fault tolerance"][adr2-ft]).

## Two ways to keep a second copy

**Mirrored pairs.** Half as many shards, each made of two storage pods that
hold the same items. This is the layout ADR 0002 proposes: `sharding` over
`mirrored`, which it compares to RAID 10. Upstream's `mirrored` backend needs
both sides today: a write or a lookup returns an error when either side does
([`mirrored_blob_access.go`][up-mirrored]), and ADR 0002 leaves working "in
degraded environments" as future work ([lines 492 to 497][adr2-degraded]). So
pairs need new code as well: `mirrored` has to keep working with one side
down, and catch that side up when it returns.

**Spread copies.** One set of storage pods, of any size. Each item goes on two
of them, chosen from the ranking `sharding` already computes. The items on any
one pod have their second copies on many other pods, not on one partner.

Both were designed in detail. The figure shows the difference that decided
between them: where a down pod's reads go.

![Twelve storage pods in two zones with storage-2 down. With mirrored pairs, its partner storage-3 serves twice its usual reads. With spread copies, the six pods in zone B each serve about 17% more.](../buildbarn-storage-ha-one-pod-down.png)

SVG source:
[`docs/diagrams/buildbarn-storage-ha-one-pod-down.svg`](diagrams/buildbarn-storage-ha-one-pod-down.svg).

The comparison below uses 12 storage pods in two zones, six in each. The
[appendix](#appendix-the-arithmetic) has the formulas.

| | Mirrored pairs | Spread copies |
|---|---|---|
| Disk | Twice the disk for the same retention | The same |
| One pod down: who serves its reads | Its partner, at twice its usual reads | The six pods in the other zone, about 17% more each. In one zone: the other 11 pods, about 9% more each |
| Read traffic the cluster carries through one failure | 6 pods' worth | About 10 pods' worth |
| Catching a returned pod up | Read from its one partner, which is also serving double | Read from the same six pods |
| Two pods down together | Nothing is lost unless the two are partners, 1 time in 11. Then a sixth of all items are unavailable | Pods in the same zone: nothing is lost. Pods in different zones, 6 times in 11: about 2.8% of items are unavailable |
| Copies in different zones | A scheduling rule: each pod's partner goes in the other zone | Code: placement picks the second copy from another zone, and storage pods report their zone |
| Pod count and growth | An even count. Grows by a pair, which starts empty: the items that move to it, 1 in 7 here, miss once | Any count from two. Grows by one pod, and items that move to it keep their other copy |
| Code that changes | `mirrored`, and what `sharding` does when a whole pair is down | `sharding`, which every storage call goes through |
| Upstream's plans | The layout ADR 0002 proposes | Builds on ADR 0011's ranking; ADR 0002 does not consider it |

## Why spread copies

Hermetiq built spread copies. The reasons, in order of weight:

1. **A failure does not double any pod's load.** With pairs, a cluster rides
   through one failure only while every pod runs below half of its read
   capacity, because any pod may have to serve its partner's reads as well as
   its own. With spread copies each pod needs about 17% spare in two zones,
   13% in three and 9% in one. A partner that cannot keep up slows nearly
   every action, since nearly every action reads from every shard. If it gets
   slow enough to time out, it looks like a second failure, and then the whole
   shard is gone.
2. **Catching up does not pile onto one pod.** When a pod returns, what it
   missed is read from many pods, not from one partner that is already
   serving double.
3. **One pod down is the routine case.** Every rolling restart and node
   upgrade takes each storage pod down in turn. Kubernetes keeps planned work
   to one storage pod at a time, through the StatefulSet's rolling update and
   the chart's storage PodDisruptionBudget. Two pods down together is the
   exception, and there the two layouts trade evenly; see below.
4. **Any pod count, and growth by one pod.** Nothing is paired, so a cluster
   can be sized to its load, in one zone, two or three, with the same
   configuration. Adding a pod moves about its share of items onto it, and
   each of those keeps the copy on its other home, so items that had two
   copies do not miss.
5. **It builds on what `sharding` does today.** The first copy is on the shard
   rendezvous hashing already picks. Turning copies on therefore moves no
   data, and components that still use plain `sharding` find every item that
   has reached its first home.
6. **The model is a known one.** Spreading a node's second copies over many
   nodes so that a failure does not double one node's load goes back to
   chained declustering ([Hsiao and DeWitt, 1990][hsiao]). Placing copies on
   the first nodes of one ranking, and handing a returning node what it
   missed, is the design of Dynamo ([DeCandia et al., 2007][dynamo]) and of
   BuildBuddy's distributed cache
   ([`distributed.go`][bb-distributed]).

What pairs do better, and what was done about each:

- **Double failures usually cost nothing.** With pairs, two pods down lose
  items only when the two are partners. With spread copies in two zones, any
  two pods in different zones share about 2.8% of items. Averaged over every
  pair of pods, both layouts lose the same share, 1.5% of items: pairs rarely
  and a sixth of the cache at a time, spread copies more often and in small
  pieces ([Cidon et al., 2013][copysets] study this trade). In a cache a lost
  item costs a rebuild, not lost data, so this weighed less than the load on
  the surviving pods. As built, items with both homes down are unavailable,
  not misses; see [What it does not handle](#what-it-does-not-handle).
- **The change is in a more sensitive place.** `mirrored` wraps one pair;
  `sharding` is on the path of every storage call. The new routing is
  therefore opt-in and lives in its own files. With `replication` unset,
  `sharding` runs upstream's code.
- **It matches upstream's plan.** Pairs are what ADR 0002 sketches. Spread
  copies need their own design record.
- **It is easier to say which items are at risk.** In a pair, two named pods
  hold one shard. Here any two pods in different zones share a few percent of
  items.
- **Zone separation is a scheduling rule.** Here it needs placement code and a
  way for storage pods to report their zone.

## How it works

### Placement

For each digest, every shard gets the rendezvous score `sharding` computes
today. The item's two homes are:

1. **The first home:** the best-scoring shard. This is exactly the shard
   upstream's `GetShard()` returns.
2. **The second home:** the best-scoring shard in a different failure domain
   from the first. If every shard is in the first home's domain, the
   second-best shard.

Placement depends only on the shard list, the weights and the shards'
failure domains ([`replica_selector.go`][f-selector]). Which pods are up never
changes it: a call skips a home that is down, and nothing is re-placed. Three
things follow:

- Turning copies on, or learning a pod's zone, never moves an item's first
  home.
- Removing a pod keeps the other home of each of its items.
- With equal zones, every pod is a home for the same share of items, 2/K with
  K pods.

### Zones

The client configuration cannot name each pod's zone, because in one
StatefulSet the scheduler decides that when it first places the pod. So the
pods report it:

- **Each storage pod knows its own zone.** bb_storage gains a `failureDomain`
  setting. This chart fills it from the pod's `topology.kubernetes.io/zone`
  label, which Kubernetes copies from the node.
- **Storage pods learn each other's.** Each asks its peers once a minute and
  remembers the last answer, through a small FailureDomain gRPC service that
  returns the pod's own zone and the zones it has heard
  ([`failuredomain.proto`][f-fd-proto]).
- **Clients ask the storage pods** when they start, and once a minute after
  that. A pod's own answer wins. For a pod that does not answer, the client
  uses what its peers report. Calls wait for the first round of answers, for
  at most `backendTimeout`.

The peer reports are what let a client start while a pod is down. Without
them, the new client would not know the down pod's zone, would choose
different second homes for some of that pod's items, and would not find them:
about 3.8% of items in the 12-pod example.

A pod whose zone nobody knows counts as a zone of its own. A cluster with no
zone labels gets the top two scores for every item.

### Reads, writes and lookups

Clients keep no record of failed pods between calls. Each call tries the
item's homes afresh ([`replicated_sharding_blob_access.go`][f-replicated]).

| Call | Both homes up | One home fails or is slow |
|---|---|---|
| Write | Written to both homes in parallel. Returns when both have stored it | Returns once one home has stored it and the other has failed, or is still writing `backendTimeout` later. The client then leaves a hint with the home that stored it. Fails only if neither home stored it |
| Read of a file chunk or chunk mapping | One home is asked. Which one comes from bits of the digest that placement does not use, so reads split evenly and neither home is a primary | On not-found, an error, or no answer within `backendTimeout`, the other home is asked too. A hit after a not-found queues a repair |
| Read of an action result | Both homes are asked, because the Action Cache gets no lookups that would otherwise find a gap | The home that has a result answers, and a home with none gets a repair. A home that holds a different result is left alone |
| Lookup (`FindMissing`) | Each digest is sent to both homes, one call per pod. A digest is present if either home has it | A digest is missing if one home says so and the other's call failed. The lookup fails only when both homes of some digest failed. Present on one home and missing on the other queues a repair |

Two rules keep this from making things worse than one copy:

- **A timeout never turns a slow answer into a failure.** `backendTimeout`
  only acts when the item's other home can answer. When both homes are slow,
  the call waits for them, up to the caller's deadline, as it does today.
- **No pod is marked down.** A timeout affects that call only. A busy but
  healthy pod keeps getting calls.

The Initial Size Class Cache and the File System Access Cache are written to
both homes and read from one, without hints or repair: their records are
rewritten as actions run. The Indirect CAS refuses `replication`.

### Catching up after a restart

A write made while a pod is down lands on one home. In a rolling restart that
home is certain to be restarted later in the same roll. If the pod that missed
the item has not received it by then, the item is unavailable while its only
copy restarts. Hinted handoff closes that gap.

![While storage-2 restarts, the frontend writes item X to storage-1 only and leaves a hint there. When storage-2 is back, storage-1 copies item X to it. storage-2 reports ready only once no other storage pod holds a hint for it, and Kubernetes restarts storage-1 after that.](../buildbarn-storage-ha-rolling-restart.png)

SVG source:
[`docs/diagrams/buildbarn-storage-ha-rolling-restart.svg`](diagrams/buildbarn-storage-ha-rolling-restart.svg).

The pieces, in [`pkg/handoff`][f-handoff]:

- **Hints live on the storage pod that stored the item.** It has the data, it
  outlives the workers that write, and the returning pod can ask it how far
  behind it is. A pod holds up to 200,000 hints in memory, about 20 MB.
- **Delivery:** once the missed pod answers, the holder asks it which hinted
  items it lacks and copies those, four at a time. A hint is dropped after
  three failed copies, so one that cannot succeed does not hold up a roll.
- **Readiness:** a storage pod with peers serves a `/-/ready` endpoint that
  reports ready once the pod has served calls for 40 seconds and no peer that
  answers holds a hint for it. The StatefulSet's rolling update and the
  PodDisruptionBudget both wait on it.
- **Why 40 seconds:** every client has to reconnect to the returned pod
  before the next one stops. gRPC's default reconnect backoff grows to 120
  seconds; the fork caps it at 10, which bounds a client's reconnect at 32
  seconds.
- **Shutdown:** a stopping pod delivers the hints it still holds for at most
  15 seconds, then runs its final sync to disk.

### Repair

Hints cover planned restarts. Repair is the backstop for everything else: a
hint holder that crashed, a pod whose disk was wiped, items stored before
copies were turned on, and writes from components that still run stock
images. When a lookup or read finds an item on one home and not the other, the
client queues a copy and returns at once ([`repair_queue.go`][f-repair]). The
queue is bounded and drops when full, since the next lookup finds the gap
again. A copy first checks that the target still lacks the item, and at most a
set number run from, or into, any one pod. A client repairs only if its
configuration has a `repair` block. This chart gives one to frontends only:
every Bazel lookup reaches a frontend, and hundreds of workers copying the
same items would multiply the traffic.

### Configuration

Clients add `replication` to the `sharding` block they already have, and a
failure domain source per shard:

```jsonnet
sharding: {
  shards: {
    '0': {
      backend: { grpc: { client: { address: 'storage-0.storage:8981' } } },
      weight: 1,
      // Ask the shard for its zone. A fixed { name: 'zone-a' } also works.
      failureDomain: { grpc: { address: 'storage-0.storage:8981' } },
    },
    // ... one entry per storage pod
  },
  replication: {
    backendTimeout: '5s',
    // Frontends only.
    repair: {
      maximumQueueSize: 100000,
      concurrency: 16,
      maximumConcurrencyPerShard: 4,
    },
  },
}
```

Storage pods add their zone and their peers:

```jsonnet
failureDomain: 'us-central1-a',
peers: {
  'self': '0',
  shards: {
    '0': { address: 'storage-0.storage:8981' },
    '1': { address: 'storage-1.storage:8981' },
    // ... the same keys the clients use
  },
},
```

The chart renders both from `storage.replication` and
`storage.failureDomain`.

New metrics show what the copies are doing. In clients:
`buildbarn_blobstore_sharding_puts_total` counts writes that reached both
homes, one or none, and there are counters and gauges for attempts per pod,
reads that fell through to the other home, repairs, each pod's known zone and
each pod's expected share of items. In storage pods:
`buildbarn_handoff_hints` and `buildbarn_handoff_hints_total` for hints held
and what became of them, and `buildbarn_handoff_catching_up` while a pod waits
to report ready. The chart does not ship alerts on them yet.

## What it costs

- **Disk:** every item is stored twice. The same retention needs twice the
  disk, as more pods or larger volumes. On the same disks, retention halves.
- **Traffic:** writes, lookups and Action Cache reads go to two pods. Reads
  of file contents go to one, as today.
- **Latency:** a write or lookup takes as long as the slower of the two
  homes. This has not been measured on a cluster yet.
- **Uploads of large files:** the upload loop used to look up and write one
  chunk at a time, so a second copy would add a wait per chunk. The fork
  pipelines it ([pull request 23][pr23]): up to eight chunks are looked up in
  one call and written concurrently, within a 32 MiB pool per process. This
  helps a single-copy cluster just as much.
- **Storage pods:** up to about 20 MB of hints, a connection to every peer,
  and with this chart a sync to disk every 60 seconds instead of every 300,
  to bound what a crash loses.
- **Rolling restarts take longer:** each restarted pod waits at least 40
  seconds, plus its catch-up, before the next one stops.
- **Fork images:** the frontend and storage pods run Hermetiq's bb-storage,
  and the scheduler and workers run
  [Hermetiq's bb-remote-execution](https://github.com/Hermetiq/bb-remote-execution)
  built against it. Stock binaries refuse the new configuration fields.

## What it does not handle

This version is built and tested for one storage pod down at a time.

- **Two pods down that share items.** Calls for items with both homes on
  those pods fail until one is back; they are not turned into misses. In the
  12-pod, two-zone example that is about 2.8% of items for two pods in
  different zones, which is enough to fail about three lookups in four of 50
  digests. Two pods in the same zone share no items.
- **A zone outage.** Placement puts an item's two homes in different zones, so
  losing a zone leaves one home of every item up. This version is not built
  or tested for it. Every write made during the outage leaves a hint, a pod
  holds at most 200,000, and the writes beyond that wait for repair.
- **A pod that hangs.** A storage process whose disk stops responding keeps
  its connections open. Every call to its items waits `backendTimeout` before
  using the other home, until the pod is restarted. Builds slow down but do
  not fail.
- **A pod that crashes.** It loses what it wrote since its last sync to disk,
  up to about a minute with this chart. Those items keep their other copy and
  are repaired as builds use them. If the pod holding that copy restarts
  first, they miss once.
- **Hints are in memory.** A holder that crashes before delivering loses
  them, and repair is the backstop.
- **Items with one copy.** Items stored before copies were turned on, and
  items whose hint was lost, get a second copy only when a build looks them
  up or reads them. The cache counts repairs and dropped work; it does not
  report what share of items has two copies.
- **A newly added pod.** Running storage pods read their peer list at
  startup, so they refuse hints for a pod added since, and repair fills it
  until they restart.
- **Unequal zones.** Each zone holds one copy of every item, so a zone with
  fewer pods gives each of them more data and shorter retention.
- **Components on stock images.** bb-browser, Remote Asset and bb-portal use
  plain `sharding` and read and write the first home only. They can show an
  item as not found while it exists only on its second home.
- **Two copies only.** The number of copies is not configurable.

## What has been tested

- **In the fork's tests:** placement, including that the first home is the
  shard upstream's selector returns; zone discovery with a pod down; each row
  of the table above against shards that fail, hang or answer not-found; the
  timeout rules; hint delivery, readiness and the shutdown drain; and repair.
  One test writes while a pod is down, stops every other pod in turn once it
  has caught up, and reads every item from a fresh client
  ([`roll_test.go`][f-roll-test]). The same roll without hints loses items.
- **On a cluster:** on a GKE test cluster with one storage pod in each of
  three zones, each pod was held down in turn while the frontends and workers
  were replaced. Every earlier result was read back from the remaining pods,
  including results written while the previous pod was down, and new builds
  succeeded. The pods that stayed up handed over every missed item before the
  returning pod reported ready
  ([pull request 132](https://github.com/Hermetiq/hermetiq-k8s/pull/132)).
- **Node failure, recovery time:** on an idle GKE cluster with HA on, a
  storage node was powered off. The replacement pod was ready about two
  minutes later when the node was marked out of service, and when the
  instance group recreated the VM. With the VM kept off and nobody marking
  the node, the pod had not been replaced after 20 minutes. HA is what keeps
  builds running for that time. The operations guide has the
  [recovery steps](buildbarn-storage-operations.md#recover-a-storage-pvc-after-node-failure).
- **Failures during builds:** on a kind cluster with three zones, no build
  failed through a rolling restart of all storage pods (10 builds), two
  `SIGKILL`s of a storage process (7) and the deletion of one pod's volumes
  (4). Reading older builds back after all of that rebuilt some actions, as
  expected when a volume is lost right after a crash. On the GKE cluster, ten
  Envoy builds in a row succeeded. The first ran through a rolling restart of
  all storage pods, and the fourth through the eviction of one.
- **Losing a node during builds:** on the kind cluster, all packets to one
  storage node were dropped, as when a machine loses power. No build failed,
  but the time of a build with 60 remote actions depended on keepalive:

  | | Healthy | First build | Second | Third |
  |---|---:|---:|---:|---:|
  | Without keepalive | 15.6s | 304s | 384s | 298s |
  | With keepalive | 15.8s | 45s | 36s | 15.5s |

- **A pod that hangs:** on the GKE cluster, a storage process was stopped with
  `SIGSTOP` for 56 seconds while a client wrote and read. No call failed and no
  item was lost, but calls to that pod stalled for about 30 seconds.
- **Not tried yet:** more than three storage pods, and gRPC mTLS with HA. The
  gain from pipelined uploads has not been measured.

## Where the code is

Everything is in [Hermetiq/bb-storage](https://github.com/Hermetiq/bb-storage),
a fork that is kept merged with upstream.

| Piece | Where |
|---|---|
| Two copies: placement, routing, zones, handoff, repair | [Pull request 20][pr20] |
| Placement of the two homes | [`pkg/blobstore/sharding/replica_selector.go`][f-selector] |
| Reads, writes and lookups over two homes | [`pkg/blobstore/sharding/replicated_sharding_blob_access.go`][f-replicated] |
| Zone discovery in clients | [`pkg/blobstore/sharding/failure_domain_discovery.go`][f-discovery] |
| Background repair | [`pkg/blobstore/sharding/repair_queue.go`][f-repair] |
| Zone reports between storage pods | [`pkg/failuredomain`][f-failuredomain], [`failuredomain.proto`][f-fd-proto] |
| Hints, delivery, readiness and the shutdown drain | [`pkg/handoff`][f-handoff], [`handoff.proto`][f-handoff-proto] |
| Configuration fields | [`blobstore.proto`][f-blobstore-proto], [`bb_storage.proto`][f-storage-proto] |
| Reconnect backoff cap | [`pkg/grpc/client_dialer.go`][f-dialer] |
| A chunk mapping that vanishes between two calls of a lookup is reported as missing, not as an error | [Pull request 22][pr22] |
| Pipelined chunk uploads | [Pull request 23][pr23] |

How the change is shaped, for anyone weighing it for upstream:

- **Opt-in.** With `replication` and `peers` unset, `sharding`, its selector
  and bb_storage behave as upstream's. The one exception is the reconnect
  backoff cap, which applies to every gRPC client a fork binary creates.
  Upstream would more likely want it as a client configuration field.
- **Separate files.** The replicated routing sits beside
  `sharding_blob_access.go` and does not edit it. Each store type says how it
  is replicated through a small optional interface, so store types defined
  outside bb-storage keep compiling and simply refuse `replication`.
- **Field numbers.** The fork's fields use numbers from 1000 up, so a future
  upstream field cannot collide. Configuration is Jsonnet parsed by field
  name, so an upstream version can renumber them freely.
- **Not tied to Kubernetes.** The FailureDomain and Handoff services, the
  peer list and `/-/ready` work anywhere. A shard's failure domain can also be
  a fixed name in the client configuration. The Kubernetes-specific parts are
  in this chart, plus an optional helper in the fork that reads a node's zone
  label.
- **Fixed in code for now:** the one-minute zone refresh, the 200,000-hint
  bound, delivery concurrency and attempts, the 40 seconds before ready and
  the 15-second drain. They are starting points and could become settings.
- **Independent of it:** pull requests 22 and 23 help a single-copy cluster
  too, and upstream's upload loop already carries a TODO for the second.

Open questions that an upstream proposal would need to settle:

- Whether replication belongs inside `sharding`, as here, or in a backend of
  its own that shares the selector.
- Whether hinted handoff and the catch-up readiness check belong in
  bb_storage.
- How to handle more than one pod down: writing to the next shards in the
  ranking when both homes are down, and finding those copies afterwards.
- Whether the repair limit per pod should be enforced by each client, as
  here, or by the storage pod, since it multiplies by the number of
  frontends.

## References

- Buildbarn ADR 0002, "Towards fast and reliable storage":
  [Adding fault tolerance][adr2-ft] and the
  [note on degraded mirroring][adr2-degraded].
- Buildbarn ADR 0011, [Rendezvous Hashing][adr11].
- H. Hsiao and D. DeWitt, [Chained declustering: a new availability strategy
  for multiprocessor database machines][hsiao], ICDE 1990.
- G. DeCandia et al., [Dynamo: Amazon's highly available key-value
  store][dynamo], SOSP 2007.
- A. Cidon et al., [Copysets: Reducing the Frequency of Data Loss in Cloud
  Storage][copysets], USENIX ATC 2013.
- BuildBuddy's distributed cache, for its model only:
  [`distributed.go`][bb-distributed].

## Appendix: the arithmetic

K storage pods with equal weights, two copies, d zones of n pods each
(K = d·n). Rendezvous scores are independent per item, so each item's ranking
is a random order of the pods. The figures on this page were also checked by
simulating the placement rule.

- **One copy, chance that an action touches a given shard:** 1 − (1 − 1/K)^m
  for m inputs. With K = 12: 98.7% for 50 inputs, 92.6% for 30 chunks.
- **Share of items per pod:** 2/K with equal zones.
- **One pod down, extra reads.** The down pod's reads, 1/K of all reads, move
  to the pods that hold its items' other homes.
  - One zone: the other K − 1 pods, each 1/(K − 1) more: 9% at K = 12.
  - Several zones: the K − n pods in the other zones, each 1/(K − n) more:
    17% for 6 + 6, 12.5% for 4 + 4 + 4.
  - Pairs: one partner, 100% more.
- **Read traffic carried through one failure,** in units of what one pod can
  serve: K / (1 + 1/(K − n)). That is 11 for one zone of 12, 10.3 for 6 + 6
  and 10.7 for 4 + 4 + 4. Pairs: K/2 = 6.
- **Two pods down, share of items with both homes on them.**
  - One zone: 2 / (K(K − 1)) = 1.5% at K = 12.
  - Several zones, pods in different zones: 2 / (K(K − n)): 2.8% for 6 + 6,
    2.1% for 4 + 4 + 4. Pods in the same zone: none.
  - Pairs: 2/K = 16.7% if the two are partners, which has probability
    1/(K − 1); otherwise none.
  - Averaged over every pair of pods: 2 / (K(K − 1)) = 1.5% in every layout.
- **A lookup of m digests fails when both homes of any digest are down:**
  1 − (1 − s)^m for a shared share s. With m = 50: 76% at s = 2.8%, 53% at
  s = 1.5%.
- **A client that does not know a down pod's zone** treats it as a zone of its
  own, and misplaces the items for which that pod is first and the runner-up
  is in the same zone: (1/K) · (n − 1)/(K − 1), which is 3.8% for 6 + 6. Peer
  reports remove this.
- **Unequal zones, two zones:** each zone holds a copy of every item, so a
  pod's share is one over its zone's pod count: 14.3% and 20% for 7 + 5.

[pr20]: https://github.com/Hermetiq/bb-storage/pull/20
[pr22]: https://github.com/Hermetiq/bb-storage/pull/22
[pr23]: https://github.com/Hermetiq/bb-storage/pull/23
[adr2-ft]: https://github.com/buildbarn/bb-adrs/blob/00164e0caac384cc3c76e875773a1053fb1c4ef6/0002-storage.md?plain=1#L373-L392
[adr2-degraded]: https://github.com/buildbarn/bb-adrs/blob/00164e0caac384cc3c76e875773a1053fb1c4ef6/0002-storage.md?plain=1#L492-L497
[adr11]: https://github.com/buildbarn/bb-adrs/blob/main/0011-rendezvous-hashing.md
[up-sharding]: https://github.com/buildbarn/bb-storage/blob/28351a6e1105694158c14d1609ffd95f6fe5b5d2/pkg/blobstore/sharding/sharding_blob_access.go#L39-L98
[up-mirrored]: https://github.com/buildbarn/bb-storage/blob/28351a6e1105694158c14d1609ffd95f6fe5b5d2/pkg/blobstore/mirrored/mirrored_blob_access.go#L90-L131
[f-selector]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/blobstore/sharding/replica_selector.go
[f-replicated]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/blobstore/sharding/replicated_sharding_blob_access.go
[f-discovery]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/blobstore/sharding/failure_domain_discovery.go
[f-repair]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/blobstore/sharding/repair_queue.go
[f-failuredomain]: https://github.com/Hermetiq/bb-storage/tree/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/failuredomain
[f-fd-proto]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/proto/failuredomain/failuredomain.proto
[f-handoff]: https://github.com/Hermetiq/bb-storage/tree/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/handoff
[f-handoff-proto]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/proto/handoff/handoff.proto
[f-roll-test]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/handoff/roll_test.go
[f-blobstore-proto]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/proto/configuration/blobstore/blobstore.proto
[f-storage-proto]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/proto/configuration/bb_storage/bb_storage.proto
[f-dialer]: https://github.com/Hermetiq/bb-storage/blob/7c1266dd93cd60bf015af74cff3a77ff8bf607d2/pkg/grpc/client_dialer.go
[hsiao]: https://doi.org/10.1109/ICDE.1990.113499
[dynamo]: https://doi.org/10.1145/1294261.1294281
[copysets]: https://www.usenix.org/conference/atc13/technical-sessions/presentation/cidon
[bb-distributed]: https://github.com/buildbuddy-io/buildbuddy/blob/b24ac3f413836b776d37a84de34052326fad1603/enterprise/server/backends/distributed/distributed.go#L61-L75
