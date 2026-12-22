# High availability for Buildbarn storage

> **Experimental.** This feature is off by default. Its values, images and behavior
> may change in a future release.

Hermetiq's fork of bb-storage lets storage clients write each item to two
shards and use the surviving copy while one shard is unavailable. The chart
enables this per client. When the ring spans multiple zones and clients know
each shard's zone, they select homes in different zones.

A rolling restart preserves access to a cached item when at least one of its
current homes can serve it at every step. That depends on which clients
wrote it, whether the stores retain their data on restart, and whether missed
writes reached the returning shard. A cold shard can report Ready.

For chart values and upgrade instructions, see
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

- **One shard down.** Clients using plain sharding send each item to one
  home. A lookup spanning several shards fails if any participating shard is
  unreachable. With replication, a client can read an existing copy and accept
  a write on one home while the other is unavailable.
- **Rolling restarts.** For chunks, chunk mappings and action results, a client
  asks the surviving home to record a hint when a write reaches only that home.
  The returning shard waits at least 40 seconds and polls its peers for
  pending hints. Ready means no responding peer reported an outstanding hint.
  It gives no inventory of the copies on disk.
- **Layout and cost.** Two complete copies use about twice the disk. The
  second copy can land on many different shards, so a failed shard's chunk
  reads can spread over many survivors. The 12-shard comparison below
  models balanced traffic. Hot digests and competing work affect actual load.
- **Evidence.** Builds ran through serial restarts, storage process crashes
  and a simulated loss of node connectivity. Hard VM power-offs were tested
  on an idle ring. The measurements and their conditions are listed below.
- **Status:** merged in
  [Hermetiq/bb-storage](https://github.com/Hermetiq/bb-storage)
  ([pull request 20][pr20]) and supported by this chart as
  `storage.replication`, which is off by default. It has not been proposed to
  upstream Buildbarn yet; [Where the code is](#where-the-code-is) lists what
  such a proposal would change.

Terms used on this page:

| Term | Meaning |
|---|---|
| High availability (HA) | Replicated clients can read surviving copies and accept writes while one shard is down. |
| Shard, storage pod | One storage server. In this chart each shard is one pod of the storage StatefulSet, `storage-0`, `storage-1` and so on. |
| Client | A process that reads and writes the shards: the frontend that Bazel talks to, the scheduler and the workers. |
| Home | One of the two shards selected for an item. A home can lack its copy. |
| Failure domain, zone | A group of pods that can fail together. In this chart, the zone of the pod's node. |
| Hint | A note, held by the home that stored a write, to copy the item to the home that missed it. |
| Miss, failure | A miss means the cache says it does not have an item, and Bazel uploads it again or reruns the action that made it. A failure means a remote action or build ends with an error. |

## What it covers

The design covers a single unavailable storage pod. By default, anti-affinity
places the pods on different nodes, the StatefulSet updates them serially,
and the disruption budget allows one voluntary eviction at a time.
The following cases assume replicated clients and an
available copy of each item the build needs.

| Event | With one copy | With replication |
|---|---|---|
| Rolling upgrade or node drain | Requests that need a moving shard can fail until it returns | The surviving home can serve the item. With retained blocks and indexes, the returning shard keeps its previous data. Peers deliver recorded hints for writes it missed. |
| Storage process crash | Requests can fail during restart and recent writes can be lost | The surviving home serves its retained copies. Frontends can repair the returning home when they observe a gap. |
| Node power loss | The shard can stay unavailable until its volumes reattach | The other home can serve reads and accept writes. Configure storage gRPC keepalive to detect dead connections promptly. Build times with and without keepalive are shown below. |
| Volume replacement | The shard starts cold and the build may need to regenerate inputs and outputs | Items with another copy remain accessible. Previously stored items on the empty shard refill through demand-driven repair. |
| Hung storage process | A call can wait until its deadline | The replicated backend can try the other home after `backendTimeout` (5s by default for chunk reads). A build or client RPC can involve multiple backend operations and can still reach its own deadline. |

The design assumes blocks, indexes and checkpoint state survive a serial roll.
For example, replace one of two pods backed by `emptyDir` and it starts empty.
An item written to both pods before the restart has no handoff hint. If the
other pod restarts before repair copies that item, both copies disappear even
though Kubernetes replaced only one pod at a time. An in-memory index can
produce the same outcome on a process restart. See
[What survives a restart](buildbarn-storage-operations.md#what-survives-a-restart).

Two unavailable homes can fail reads and writes. Zone-wide outages have not
been tested. See [What it does not handle](#what-it-does-not-handle).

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
93% of the time. Requests for those inputs can fail during a crash, a drain
or each step of a rolling upgrade. Whether an action ultimately fails also
depends on cached inputs and the client's retry budget.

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

![Model of uniformly distributed chunk reads on 12 equal pods in two zones. With storage-2 down, its mirror serves twice its usual reads. Spread copies distribute the extra reads among six pods.](../buildbarn-storage-ha-one-pod-down.png)

SVG source:
[`docs/diagrams/buildbarn-storage-ha-one-pod-down.svg`](diagrams/buildbarn-storage-ha-one-pod-down.svg).

The read-capacity comparison assumes 12 equally capable pods, six per zone,
with complete copies and evenly distributed demand for single-home chunk
reads. Action Cache reads and existence lookups query both homes. A popular
digest can concentrate traffic on its two homes. Writes, handoff and repair
also consume capacity. The figures are model estimates. The
[appendix](#appendix-the-arithmetic) shows the calculation.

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

1. **Reads spread over the surviving homes.** For balanced chunk reads in
   the 12-pod model, a mirrored partner receives 100% more reads than usual.
   With spread copies the affected pods receive about 17% more in two equal
   zones, 13% in three equal zones and 9% in one.
2. **Catching up does not pile onto one pod.** When a pod returns, what it
   missed is read from many pods, not from one partner that is already
   serving double.
3. **Serial maintenance is common.** The storage StatefulSet updates one
   pod at a time. The default disruption budget limits voluntary evictions
   to one unavailable storage pod.
4. **Any pod count from two.** A ring can grow by one pod. If both old copies
   existed, one stays on a current home when adding a single shard with
   otherwise stable topology. The new home can stay empty until a frontend
   observes and repairs the gap.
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
failure domains ([`replica_selector.go`][f-selector]). For a fixed map, an
unavailable home keeps its assignment and the client tries its surviving
home. Three properties follow:

- Turning copies on, or learning a pod's zone, never moves an item's first
  home.
- Removing a pod keeps the other home of each of its items.
- With equal zones, every pod is a home for the same share of items, 2/K with
  K pods.

### Zones

The client configuration cannot name each pod's zone, because in one
StatefulSet the scheduler decides that when it first places the pod. So the
pods report it:

- **Each storage pod reports its failure domain.** bb_storage reads the
  `failureDomain` setting. This chart fills it from the pod's
  `topology.kubernetes.io/zone` label by default. Kubernetes copies that node
  label onto pods by default from 1.35.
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
zone labels gets the top two scores for every item. Setting
`storage.failureDomain.source: none` also uses the top two scores. Both
copies can then land in the same physical zone. A change in reported domains can redirect
second-home reads to an empty shard while the previous copy remains on disk.

### Reads, writes and lookups

Clients keep no record of failed pods between calls. Each call tries the
item's homes afresh ([`replicated_sharding_blob_access.go`][f-replicated]).

| Call | Both homes up | One home fails or is slow |
|---|---|---|
| Write | Written to both homes in parallel. Returns when both have stored it | Once one write succeeds, the client gives the other home up to `backendTimeout` to finish. If that home fails or times out, the client asks the successful home to hold a hint for supported stores. The write can succeed even if the hint request fails |
| Read of a file chunk or chunk mapping | One home is asked. Which one comes from bits of the digest that placement does not use, so reads split evenly and neither home is a primary | On not-found, an infrastructure error, or no answer within `backendTimeout`, the other home is asked too. A hit after a not-found queues a repair |
| Read of an action result | Both homes are asked, because the Action Cache gets no lookups that would otherwise find a gap | If both respond with results, the preferred home wins. A hit paired with an explicit miss can trigger repair. An existing, different result is left alone, so a write that updated only one home can later return an older result |
| Lookup (`FindMissing`) | Each digest is sent to both homes, one call per pod. A digest is present if either home has it | A digest is missing if one home says so and the other's call failed. The lookup fails only when both homes of some digest failed. Present on one home and missing on the other queues a repair |

The timeouts in the table apply to individual backend operations. A chunk
read starts a second attempt if the preferred home is slow. A write can give
up on a slow home once its peer succeeds. For a lookup, the timer applies to
the last outstanding shard when the other responses can resolve all digests.
An operation that still needs a slow home can wait until the caller's
deadline. The next operation tries both homes according to its own routing
rules.

The Initial Size Class Cache and the File System Access Cache are written to
both homes and read from one, without hints or repair: their records are
rewritten as actions run. The Indirect CAS refuses `replication`.

### Catching up after a restart

A write that reaches just one home can become unavailable when that home
restarts later in the roll. Hinted handoff copies the item to its other home
while the holder is still available. The diagram follows one successful
delivery.

![The frontend writes item X while storage-2 is down. Storage-1 records and delivers its hint. Once no responding peer reports outstanding hints, storage-2 can report Ready and serve X through the next restart.](../buildbarn-storage-ha-rolling-restart.png)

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
  answers holds a hint for it. A timed-out peer does not block readiness.
  A rejected hint, one dropped from a full queue or one lost with its holder
  is invisible to this check. The StatefulSet and voluntary eviction budget
  use the pod's Ready condition.
- **Why 40 seconds:** this allows time for fork clients to reconnect. The
  fork uses a 20-second connection attempt and caps reconnect backoff at
  10 seconds plus jitter. The readiness check does not observe individual
  client connections.
- **Shutdown:** a stopping pod delivers the hints it still holds for at most
  15 seconds, then runs its final sync to disk.

### Repair

A client with a `repair` block can copy an item found on one home and missing
from the other. It enqueues the repair and returns to the caller. The queue
drops work when full. Each copy first checks that the target still lacks the
item, and per-shard limits bound simultaneous copies.
([`repair_queue.go`][f-repair])

By default, only frontends repair. They can fill gaps left by a lost hint, an
empty volume or a client using plain sharding. A lookup served from the
frontend's existence cache bypasses the shards. Cold items can stay on one
home indefinitely.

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
to report ready. Monitor single-home writes, failed hint requests and dropped
hints during maintenance. An empty hint backlog alone cannot establish full coverage.

## What it costs

- **Disk:** two complete copies require about twice the usable disk space for
  the same workload and retention. On unchanged disks, plan for roughly half
  the retention and watch the busiest shards.
- **Traffic:** writes, lookups and Action Cache reads go to two pods. Reads
  of file contents go to one, as today.
- **Latency:** a write or lookup takes as long as the slower of the two
  homes. This has not been measured on a cluster yet.
- **Uploads of large files:** the upload loop used to look up and write one
  chunk at a time, so a second copy would add a wait per chunk. The fork
  pipelines it ([pull request 23][pr23]): up to eight chunks are looked up in
  one call and written concurrently, within a 32 MiB pool per process. This
  helps a single-copy cluster just as much.
- **Storage pods:** up to about 20 MB of hints and a connection to every peer.
  The chart lowers the minimum interval between routine checkpoints from
  300s to 60s for persistent stores. Slow or failing syncs can take longer.
- **Rolling restarts:** each pod waits at least 40 seconds before becoming
  Ready. The readiness delay alone is eight minutes for 12 pods updated in
  sequence. Budget additional time for termination, scheduling, volume
  attachment, startup and handoff when setting `helm upgrade --wait --timeout`.
  Helm's default five minutes is already too short for eight shards.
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
  digests. With two or more correctly reported zones, two pods in the same
  zone share no fully replicated item.
- **A zone outage.** Where both homes have copies and clients agree on their
  distinct zones, one home survives a zone loss. Zone-wide availability has
  not been tested. Extended outages can exhaust the 200,000 hints per holder.
- **A pod that hangs.** The backend timeout controls individual attempts.
  A paused storage process caused roughly 30-second client stalls in the
  trial below. Request deadlines and the time to detect a dead connection
  affect the outcome for a build.
- **A pod that crashes.** A checkpoint may complete more than 60 seconds
  after the previous one. On power loss the kernel can also lose index
  entries even after a block checkpoint. Only items still present on the
  other home remain readable. See
  [What survives a restart](buildbarn-storage-operations.md#what-survives-a-restart).
- **Items with one copy.** Items stored before enabling replication, cold
  data on a replaced volume and items whose hints were lost or dropped can
  remain on a single home until a frontend observes and repairs them. There
  is no background inventory or metric for the fraction with two copies.
- **Scale-out and zone changes.** Clients start using a newly selected home
  before it holds the items assigned to it. Adding the first pod in
  zone B to a ring in zone A makes that empty pod a home for every item.
  If a zone-A home goes down before repair, an old copy on another zone-A
  pod can be outside the new routing map. Running storage pods also refuse
  hints for a newly added pod until they restart with its name in their peer
  lists. Allow for this reduced redundancy when scheduling maintenance.
- **Unequal zones.** With exactly two known zones, each holds one copy of
  every fully replicated item. Fewer pods in one zone mean more data per
  pod and shorter retention there. With three or more zones, each item uses
  two of them.
- **Clients using plain sharding.** Remote Asset reads and writes CAS and
  Action Cache on first homes. Builds that depend on remote downloads can
  fail during a shard outage. bb-portal also reads first homes directly.
  bb-browser gets CAS through the frontend and inherits its replication, but
  reads Action Cache through plain sharding. The chart also uses plain
  sharding for omitted components unless their custom configuration supplies
  replicated routing.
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
  instance group recreated the VM. In separate unattended trials where the
  instance group kept the VM stopped, disks were still attached at the
  20-minute and 30-minute cutoffs. In a heartbeat-loss trial GKE repaired
  the node and the replacement storage pod became Ready at 15m 18s. These idle trials
  measured recovery of the original volumes. The operations guide has the
  [recovery steps](buildbarn-storage-operations.md#recover-a-storage-pvc-after-node-failure).
- **Failures during builds:** on a kind cluster with three zones, no build
  failed through a rolling restart of all storage pods (10 builds), two
  `SIGKILL`s of a storage process (7) and the deletion of one pod's volumes
  (4). Reading older builds back after all of that rebuilt some actions, as
  expected when a volume is lost right after a crash. On the GKE cluster, ten
  Envoy builds in a row succeeded. The first ran through a rolling restart of
  all storage pods, and the fourth through the eviction of one.
- **Network isolation during builds:** on the kind cluster, all packets to
  one storage node were dropped while its machine remained running. All builds
  completed. Build time for 60 remote actions depended on keepalive:

  | | Healthy | First build | Second | Third |
  |---|---:|---:|---:|---:|
  | Without keepalive | 15.6s | 304s | 384s | 298s |
  | With keepalive | 15.8s | 45s | 36s | 15.5s |

- **A pod that hangs:** on the GKE cluster, a storage process was stopped with
  `SIGSTOP` for 56 seconds while a client wrote and read. No call failed and no
  item was lost, but calls to that pod stalled for about 30 seconds.
- **Cluster tests still needed:** physical node power loss during an active
  build, more than three storage pods, and gRPC mTLS with HA. The gain from
  pipelined uploads has not been measured.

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
- **Field numbers.** The fork's fields use numbers from 1000 up to reduce the chance of
  a collision with upstream additions. Configuration is Jsonnet parsed by field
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
- **Chunk reads carried through one failure**, in units of one pod's read
  capacity: let M be the number of survivors sharing the failed pod's reads.
  Capacity is K / (1 + 1/M). For a single zone, M = K − 1 and the capacity is
  11 with K = 12. For multiple equal zones, M = K − n, giving 10.3 for 6 + 6
  and 10.7 for 4 + 4 + 4. For pairs, M = 1 and capacity is K/2 = 6.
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
