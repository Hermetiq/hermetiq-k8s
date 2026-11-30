# rules_itest on Buildbarn

A Bazel + Go example that runs [rules_itest](https://github.com/hermeticbuild/rules_itest)
integration tests through Buildbarn remote execution, on `RbeWorker` pools
with a FUSE virtual build directory.

rules_itest takes a different approach from the
[Testcontainers example](../testcontainers/README.md). There is no Docker
daemon. Each `service_test` is one ordinary test action: the rules_itest
service manager (`svcinit`) starts every service the test needs as a child
process, waits for its health check, runs the test, then stops the services.
Every service binary is a Bazel input, built from source or fetched by digest,
so a test needs no Docker-capable worker pool and its result can be cached.

The example has three tests, from simple to realistic:

- `//redis:redis_test`: Redis built from source with a hermetic LLVM
  toolchain, once over TCP and once over a UNIX socket with an append-only file
  in `TEST_TMPDIR`.
- `//postgres:postgres_test`: a throwaway PostgreSQL cluster, a schema task
  that runs after its health check passes, and queries from Go.
- `//visits:visits_test`: a first-party Go HTTP service that rules_itest
  starts after PostgreSQL, the schema task and Redis are ready, tested over
  HTTP.

Each `itest_service` and `itest_task` also gets a generated
`<name>_hygiene_test` that starts it alone and checks that it stops cleanly, so
`bazel test //...` runs eight tests.

## What runs inside one test action

For `//visits:visits_test`, the service manager starts this graph inside a
single remote action on one worker, in dependency order:

```
//postgres:postgres   run_postgres.sh: initdb + postgres on 127.0.0.1:$PORT
        │  health check: pgtool ready
        ▼
//postgres:schema     pgtool migrate schema.sql   (itest_task, runs once)
        │                         //redis:redis   redis-server on 127.0.0.1:$PORT
        ▼                                │  health check: redis-cli PING
//visits:server       visits -listen … -postgres … -redis …
        │  health check: GET /healthz
        ▼
visits_go_test        VISITS_URL=http://127.0.0.1:$PORT
```

Ports are picked by the service manager and passed to services as arguments
(`$${PORT}`, `port("//redis:redis")`) and to the test as environment variables.

## Results on Buildbarn FUSE workers

Tested against the size-class `RbeWorker` pools (`pool=sizeclass`, size classes
1 and 2). They use a FUSE virtual build directory, a
`ghcr.io/catthehacker/ubuntu:act-22.04` runner running as uid 65534, and 16 and
12 concurrent actions per Pod.

| Check | Result |
|---|---|
| `bazel test --config=rbe //...` | All 8 tests pass. Redis, the Go binaries and `svcinit` are compiled on the workers. |
| 40 runs of each `service_test` at once (`--runs_per_test=40`) | 120 of 120 pass. 23 of the `visits_test` runs landed on one Pod with 16 execution slots, each with its own ports. |
| Rerun after `bazel clean` | 835 remote cache hits, all 8 test results served from the remote cache. |
| Test killed at its timeout | Services are killed with it, no orphaned processes. Files a service wrote outside the build directory stay behind; see [Timeouts](#timeouts-skip-cleanup). |
| A test's filesystem report | `TEST_TMPDIR` is on `fuse`, 73 bytes long; a directory created there reports owner uid 0 and mode `0777`, even after `chmod 0700`. |

## Layout

```
examples/rules_itest/
├── .bazelrc                 # pure Go; --config=rbe platform and timeouts
├── .bazelversion
├── MODULE.bazel             # rules_itest, rules_go, redis, llvm, PostgreSQL archives
├── go.mod / go.sum
├── platforms/BUILD          # rbe_linux_amd64: the platform and pool=sizeclass
├── internal/fsprobe/        # logs which filesystem a directory is on and how it behaves
├── redis/
│   ├── BUILD                # :redis (TCP), :redis_unix (socket + AOF), :redis_test
│   └── redis_test.go
├── postgres/
│   ├── BUILD                # :postgres, :schema, :postgres_test
│   ├── BUILD.postgresql     # BUILD file for the downloaded PostgreSQL distribution
│   ├── zonky.bzl            # repository rule: jar -> .txz -> relocatable install
│   ├── run_postgres.sh      # initdb + postgres outside the FUSE mount
│   ├── pgtool/              # Go health check and schema runner
│   ├── schema.sql
│   └── postgres_test.go
└── visits/
    ├── BUILD                # :visits binary, :server service, :visits_test
    ├── main.go
    └── visits_test.go
```

## Run locally

Bazel downloads Go, the LLVM toolchain, Redis's sources and the PostgreSQL
distribution for your host. Nothing needs to be installed except Bazel (via
Bazelisk).

```bash
cd examples/rules_itest
bazel test //...
```

Local runs use Bazel's sandbox. The macOS and Linux arm64 PostgreSQL
distributions are wired up as well as Linux x86_64.

## Run on Buildbarn

Put your endpoint and credentials in `user.bazelrc` next to `.bazelrc`. Git
ignores this file. For example:

```bazelrc
build:rbe --remote_executor=grpcs://bb.example.com:443
build:rbe --remote_instance_name=
build:rbe --credential_helper=bb.example.com=/path/to/credential-helper
# Optional: send the build to Hermetiq.
build:rbe --bes_backend=grpcs://bep.example.com:443
build:rbe --credential_helper=bep.example.com=/path/to/credential-helper
```

Then:

```bash
bazel test --config=rbe //...
```

`--config=rbe` from `.bazelrc` sets the target, host and execution platform to
`//platforms:rbe_linux_amd64`. Every action, including the test actions and the
services they start, runs on workers that advertise `pool=sizeclass`. Edit
`exec_properties` in [`platforms/BUILD`](platforms/BUILD) to test a different
pool. The config also sets:

- `--remote_timeout=600` and `--grpc_keepalive_time=30s`. The first build
  uploads the LLVM toolchain, and the 60-second default timeout is too short
  for its larger blobs over a wide-area link.
- `--experimental_platform_in_output_dir`. Output directories are then named
  `bazel-out/rbe_linux_amd64-fastbuild` instead of after the client's CPU
  (`darwin_arm64-fastbuild` on a Mac), so a macOS laptop and a Linux CI machine
  use the same output paths and can share cache hits.

The first remote build compiles Redis, the Go standard library and the example
binaries on the workers, several hundred remote actions. Later builds are
cache hits.

To see the filesystem report for each test, open its log:

```bash
bazel test --config=rbe //postgres:postgres_test --test_output=all
```

## What FUSE workers change

### Inputs and runfiles: no change

Service binaries, their shared libraries and their data files are action
inputs, served from the FUSE mount. Redis, PostgreSQL and the Go binaries all
run from there with no special handling.

### `TEST_TMPDIR` is on the FUSE mount and is not POSIX

rules_itest sets each service's `TMPDIR`, and `$${TMPDIR}` in arguments, to the
test's `TEST_TMPDIR`. On a FUSE worker that is inside the virtual build
directory, for example `/worker/build/028aa3034a8598c7/root/_tmp/<hash>`.
Buildbarn's virtual file system is single-user: every file reports owner
uid 0, and permission bits are the same for owner, group and other, so a
directory always reads back as `0777`.

Ordinary reads, writes, `fsync` and renames work. Redis keeps its append-only
file there, and `TestRedisOverUnixSocket` forces an AOF rewrite to check.

Programs that check the ownership or mode of their state directory refuse it.
PostgreSQL is one: its data directory must belong to the server's user and be
`0700` or `0750`. Pointed at `TEST_TMPDIR` on a FUSE worker, `initdb` fails:

```
running bootstrap script ... FATAL:  data directory "/worker/build/f245a03638a1bd29/root/_tmp/.../itest-pg.csgM2c/data" has wrong ownership
```

[`run_postgres.sh`](postgres/run_postgres.sh) creates the cluster in a private
directory under `/tmp` instead, which is on the runner container's own overlay
filesystem. To reproduce the failure, add
`env = {"PGDATA_PARENT": "$${TMPDIR}"}` to `//postgres:postgres`.

### Put UNIX sockets in `$${SOCKET_DIR}`

A UNIX socket path is limited to 107 bytes on Linux and 103 on macOS. On these
workers `TEST_TMPDIR` is 73 bytes, which leaves 33 for the socket name. In
Bazel's macOS sandbox it is 155 bytes or more, and Redis fails with
`unix socket path too long`. rules_itest creates a short per-test directory
under `/tmp` for this and passes it as `$${SOCKET_DIR}`; `//redis:redis_unix`
uses it.

### Prebuilt service binaries must match the runner's C library

rules_itest makes a binary an exact, digest-pinned input. It does not make that
binary portable. A first attempt used a PostgreSQL build linked on Debian 12. It
passed locally and on the workers failed with:

```
/lib/x86_64-linux-gnu/libc.so.6: version `GLIBC_2.36' not found (required by .../postgresql_linux_amd64/bin/../lib/libstdc++.so.6)
```

The `act-22.04` runner has glibc 2.35. The example now uses the
[zonky embedded-postgres](https://github.com/zonkyio/embedded-postgres-binaries)
build that Java's embedded-postgres uses. It needs glibc 2.25 and takes
`libstdc++.so.6` and `libgcc_s.so.1` from the runner image. It ships no client
tools, so [`pgtool`](postgres/pgtool/main.go) does the health check and runs
the schema.

Services built from source with a hermetic toolchain avoid this. Redis is
compiled with [hermetic-llvm](https://github.com/hermeticbuild/hermetic-llvm),
which links against glibc 2.28 symbol versions whatever the build machine has,
so `redis-server` runs on any runner with glibc 2.28 or newer. The Go binaries
are statically linked and need no C library at all. For each
prebuilt service binary, check the newest `GLIBC_` symbol version it and its
bundled libraries need against the oldest runner image in your fleet.

### Concurrent tests share the worker's loopback interface and `/tmp`

Buildbarn does not give an action its own network namespace. Every action on a
worker Pod shares `127.0.0.1` and the runner container's `/tmp`, including
actions from other builds. Isolation comes from rules_itest choosing a free
port for each service at startup. In the 120-run test above, 23 `visits_test`
runs went to one Pod, up to 16 at a time, each starting three services, without
a collision.

Keep it that way:

- Never hardcode a port. Use `autoassign_port` or `named_ports`, and pass the
  port to the service through `$${PORT}` or `port(...)`.
- Turn off listeners you don't need. `run_postgres.sh` disables PostgreSQL's
  UNIX socket, which would otherwise create `.s.PGSQL.<port>` lock files in a
  shared directory.
- Give anything a service writes outside `TEST_TMPDIR` a unique name, as
  `mktemp -d` does in `run_postgres.sh`.

### Timeouts skip cleanup

When a test passes or fails normally, `svcinit` stops each service with
`SIGTERM` and everything is cleaned up: after more than 200 runs, no service
processes were left on the workers and `/tmp` held nothing from them. When a
test hits its Bazel timeout, everything in the test's process group, services
included, is killed with `SIGKILL`. No processes are left behind, but cleanup
traps don't run either. Anything a service wrote outside
the build directory stays in the runner container until the Pod restarts. For
PostgreSQL that is about 40 MB per timed-out test.

`run_postgres.sh` therefore removes its own clusters that are more than ten
minutes old and whose postmaster is no longer running, before it creates a new
one. Use the same pattern for any service that keeps state outside
`TEST_TMPDIR`.

### Results are cacheable

A `service_test` is an ordinary test action whose inputs are all files, so
Bazel caches its result like any other test, and the cache key covers the
service binaries themselves: change nothing and the next run is a cache hit,
on any client; change Redis or the schema and every affected test reruns. A
Testcontainers test pulls its images at run time, so they are not part of its
cache key. Don't enable `--@rules_itest//:enable_per_service_reload` in CI: it
adds a timestamp input that is meant for `ibazel` and defeats caching.

## Adapting it to your pools

- **Routing.** `exec_properties` on the platform decides where all actions run.
  To send only the tests to a particular pool, set `exec_properties` on the
  `service_test` targets instead and keep a general pool on the platform. See
  the Testcontainers example's
  [notes on default platforms](../testcontainers/README.md#no-workers-exist-for-instance-name-prefix-0-platform-).
- **Runner image.** The PostgreSQL build needs glibc 2.25 or newer,
  `libstdc++.so.6`, `libgcc_s.so.1`, a writable `/tmp` and a non-root runner
  user: PostgreSQL refuses to run as root. `initdb` also needs that user to
  have an entry in `/etc/passwd` (uid 65534 is `nobody` in the default image).
- **Worker size.** Each running `visits_test` holds a PostgreSQL server, a
  Redis server and the Go service for about two seconds. These are small next to
  a typical compile, but a suite of database tests can fill every slot on a
  Pod at once. Size `concurrency` and memory requests with that in mind.
