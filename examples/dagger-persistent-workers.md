# dagger (persistent workers)

- repository: https://github.com/google/dagger
- latest tested revision: 57d07f7c2d8cd8cc2b389173fd745d5210f9b272

Builds Dagger's Kotlin tests remotely with
[persistent workers](../charts/buildbarn/docs/persistent-workers.md), which keep
the Java and Kotlin compilers running between actions. Persistent workers are
experimental in the Buildbarn chart and may change in a future release.

## Bazel Version

The project is configured to use Bazel version 8.5.0. If you are using
Bazelisk, it picks that version from `.bazelversion`.

## Client

From a Linux x86_64 machine, no change is needed. The project registers no
execution platform, so from a Mac Bazel resolves the JDK and Java tools for
macOS and sends them to the Linux workers, which fail with `exec format
error`. To build from a Mac, add a hermetic LLVM toolchain to `MODULE.bazel`,
which the Java rules need for Linux:

```starlark
bazel_dep(name = "llvm", version = "0.6.0")
register_toolchains("@llvm//toolchain:all")
```

and build for its Linux x86_64 platform by adding these to the
`hermetiq.bazelrc` below:

```bazelrc
build:hermetiq --platforms=@llvm//platforms:linux_x86_64
build:hermetiq --host_platform=@llvm//platforms:linux_x86_64
build:hermetiq --extra_execution_platforms=@llvm//platforms:linux_x86_64
```

## Build Image

No custom image is needed. The build downloads its own JDK, and runs in the
`act-22.04` image that both worker pools already use.

Follow
[Enable it](../charts/buildbarn/docs/persistent-workers.md#enable-it) to turn on
`persistentWorkers` in the Buildbarn chart and apply the pool:

- [`custom-values/rbeworkers/optional/persistent-workers/worker-persistent.yaml`](../custom-values/rbeworkers/optional/persistent-workers/worker-persistent.yaml)

That pool only runs the actions that can use a persistent worker. The others, such
as the Java header compiles, need an ordinary pool. These examples use:

- [`custom-values/rbeworkers/worker-ubuntu22-04.yaml`](../custom-values/rbeworkers/worker-ubuntu22-04.yaml)

## Project Configuration

```bash
git clone https://github.com/google/dagger
cd dagger
git checkout 57d07f7c2d8cd8cc2b389173fd745d5210f9b272
```

### Hermetiq Configuration

Replace the following placeholders with your Hermetiq account data.

- `$INSTANCE_NAME`: Your Hermetiq Project ID.
- `$CREDENTIAL_HELPER`: Path to your credential helper executable.
- `<your-domain>`: The `hosts.domainBase` you configured for the Hermetiq
  and Buildbarn charts. These examples assume both charts share one base
  domain, giving `bep.<your-domain>` (BEP), `bb.<your-domain>` (Buildbarn
  frontend gRPC), and `dashboard.<your-domain>` (web UI).

Dagger's `.bazelrc` doesn't import a `user.bazelrc`, so save this as
`hermetiq.bazelrc` in the checkout and pass it to Bazel:

```bazelrc
common:hermetiq --bes_instance_name=$INSTANCE_NAME
common:hermetiq --bes_backend=grpcs://bep.<your-domain>
common:hermetiq --bes_results_url=https://dashboard.<your-domain>/build/
common:hermetiq --bes_upload_mode=wait_for_upload_complete
common:hermetiq --bes_timeout=600s
common:hermetiq --credential_helper=bep.<your-domain>=$CREDENTIAL_HELPER

build:hermetiq --remote_instance_name=$INSTANCE_NAME
build:hermetiq --remote_executor=grpcs://bb.<your-domain>
build:hermetiq --credential_helper=bb.<your-domain>=$CREDENTIAL_HELPER
build:hermetiq --spawn_strategy=remote
build:hermetiq --remote_default_exec_properties=container-image=docker://ghcr.io/catthehacker/ubuntu:act-22.04
build:hermetiq --jobs=8

# Dagger's .bazelrc turns on a local disk cache.
build:hermetiq --disk_cache=

# Keep the compilers running between actions.
build:persistent --experimental_remote_mark_tool_inputs
```

`container-image` selects the ordinary pool. The scheduler ignores it for the
actions that go to the persistent worker pool.

`--jobs=8` matches the 8 actions that one pod of the persistent worker pool runs
at once. With more pods, raise it to 8 for each.

### Build Targets

```bash
bazel --bazelrc=hermetiq.bazelrc build --config=hermetiq --config=persistent \
  //javatests/dagger/functional/kotlinsrc/...
```

### Build Times

Every build ran all 2,840 remote actions, at most 8 at a time, with no cache hits.
Their outputs were identical. With `--config=persistent`, 1,886 of the actions ran
in persistent workers and the other 954 in the ordinary pool.

| Build | Time | Pods |
|---|---|---|
| Without `--config=persistent` | 27m 39s | 1 ordinary |
| With it, while the persistent pool started from zero pods | 5m 31s | 2 persistent, 1 ordinary |
| With it, on pods that had already built it | 2m 42s | 2 persistent, 1 ordinary |

The second time includes waiting for new nodes. Another build used the same pools
during the last two, which is why there were two persistent pods. One is enough for
8 actions.

To compare them yourself, add `--noremote_accept_cached` and run `bazel clean`
before each build. Otherwise the second build gets its results from the cache.
