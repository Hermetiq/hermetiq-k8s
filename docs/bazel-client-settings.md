# Bazel Client Settings for Buildbarn and Hermetiq

A few Bazel flags decide whether a build survives a storage shard restart, a
frontend rollout, a scheduler restart or a slow Hermetiq publisher. Bazel's
defaults give up within seconds. This page explains what each flag covers and
gives a starting point. The defaults and behaviour below are from Bazel 7.4,
8.0 and 9.0 source; where they differ, the table says so.

## Starting point

```bazelrc
build:hermetiq --remote_retries=12
# Bazel 6.2 and later. Older releases reject this flag; leave the line out.
build:hermetiq --remote_retry_max_delay=60s
build:hermetiq --remote_timeout=600s
build:hermetiq --bes_timeout=600s
build:hermetiq --bes_upload_mode=wait_for_upload_complete
# Bazel 8 and earlier send no keepalive pings unless this is set.
build:hermetiq --grpc_keepalive_time=60s
```

| Flag | Default | Starting point | What it bounds |
|---|---|---|---|
| `--remote_retries` | `5` | `12` | Attempts for each failed cache or execution call |
| `--remote_retry_max_delay` | `5s`; the flag exists from Bazel 6.2 | `60s` | Longest wait between two attempts |
| `--remote_timeout` | `60s` | `600s` for clients outside the cluster | One cache call, including a whole `ByteStream` upload or download. Not `Execute`. |
| `--grpc_keepalive_time` | none before Bazel 9.0; `60s` from 9.0 | `60s` | How soon Bazel notices a dead connection under an open call |
| `--grpc_keepalive_timeout` | `20s` | default | How long a keepalive ping may go unanswered |
| `--experimental_remote_cache_eviction_retries` | `0` in Bazel 7; `5` from 8.0 | `5` | Whole-invocation restarts after the cache loses an input or output |
| `--bes_timeout` | `0s`, no limit | `300s`–`600s` | How long Bazel waits for the build event upload to finish |

## Retries

Bazel retries a failed remote call after waiting 100 ms, doubles the wait each
time with ±10% jitter, and caps it at `--remote_retry_max_delay`. The total
wait before it gives up:

| `--remote_retries` | `--remote_retry_max_delay` | Total wait |
|---|---|---|
| 3 | `5s` | about 0.7 seconds |
| 5 (default) | `5s` (default) | about 3 seconds |
| 12 | `60s` | about 3.7 minutes |

A storage shard or frontend Pod that restarts takes one to two minutes to
answer again, so the defaults fail the build and 12 retries with a 60-second
cap ride it out. When the backend really is down, each call waits the full
3.7 minutes before it fails.

Before Bazel 6.2 the cap is fixed at 5 seconds, so 12 retries wait about 36
seconds. On those releases, `--remote_retries=30` waits about two minutes.

- Bazel retries `UNAVAILABLE`, `UNKNOWN`, `DEADLINE_EXCEEDED`, `ABORTED`,
  `INTERNAL`, `RESOURCE_EXHAUSTED`, and `CANCELLED` when Bazel did not cancel
  the call itself.
- When retries on an `Execute` call that failed with `UNAVAILABLE` run out,
  Bazel treats the failure as catastrophic and stops the build, even with
  `--keep_going`.
- Each time an `Execute` or `WaitExecution` stream breaks, Bazel uses one
  attempt. A long action that sees several frontend rollouts or connection
  resets can exhaust a small retry count.
- If the scheduler restarts, `WaitExecution` returns `NOT_FOUND`, and Bazel
  submits the action again. That also uses an attempt.
- An action that hits its own timeout is not retried, so a higher retry count
  does not re-run timed-out tests.

## Timeouts and keepalives

`--remote_timeout` applies to each cache call: `FindMissingBlobs`, Action
Cache reads and writes, and a whole `ByteStream` transfer. Buildbarn has no
resumable uploads, so an upload cut by the timeout restarts at byte 0. Set it
to cover the largest blob at the slowest client link; 600 seconds suits
clients outside the cluster. It also limits how long a call can hang on a
storage node that stopped answering before the retry loop takes over, so CI
runners inside the cluster can use less, such as 120 seconds.

Bazel sets no deadline on `Execute`, so `--remote_timeout` does not limit how
long an action runs. The scheduler's `defaultExecutionTimeout` and
`maximumExecutionTimeout` do; see the
[Buildbarn scheduler values](../charts/buildbarn/values.yaml).

Because `Execute` has no deadline, only keepalive pings detect a connection
that died under it. Bazel pings after `--grpc_keepalive_time` without reads,
and only while a call is open. Bazel 9 does this by default; set
`--grpc_keepalive_time=60s` on Bazel 8 and earlier. Values from 30 to 60
seconds work. Don't go much lower: a gRPC server may close a connection whose
client pings more often than it allows, with `GOAWAY too_many_pings`.

## Cache evictions

When the cache loses an input that Bazel expected to be there, or an output of
an earlier action, `--experimental_remote_cache_eviction_retries` lets Bazel
restart the whole invocation instead of failing it. The restart gets a new
invocation ID. Bazel 8 and later default to 5; on Bazel 7, set it.

## Build event upload

Hermetiq receives build events through the Build Event Service. With
`--bes_upload_mode=wait_for_upload_complete`, Bazel waits at the end of the
build until the publisher has acknowledged every event. `--bes_timeout` bounds
that wait. When it runs out, Bazel exits with code 38
(`BES_UPLOAD_TIMEOUT_ERROR`) even though the build itself succeeded.

The publisher acknowledges an event only after NATS JetStream has stored it.
When JetStream is slow to store events, for example while a NATS server
restarts or its disk is busy, that takes longer, so a short
`--bes_timeout` such as 60 seconds turns a few minutes of backpressure into
failed builds. Use 300 to 600 seconds. The Hermetiq chart's Envoy Gateway and
kgateway policies remove the route timeout from the BES route, so the limit
is Bazel's; see
[Route timeouts](../charts/hermetiq/README.md#route-timeouts) and
[Build event backpressure](../charts/hermetiq/README.md#build-event-backpressure).

## Gateways in between

A Gateway or load balancer between Bazel and Buildbarn adds its own limits:
route timeouts, stream timeouts and connection limits. Envoy-based Gateways
apply a 15-second route timeout unless a policy says otherwise. The timer
starts when the client finishes sending, which for `Execute` and `ByteStream`
reads is right away, so it ends long actions and large downloads. The
policies both charts render for Envoy Gateway and kgateway remove those
limits; see [Gateway policies](../charts/buildbarn/README.md#gateway-policies).
For other implementations, see
[Other Gateway API implementations](../charts/buildbarn/README.md#other-gateway-api-implementations).
