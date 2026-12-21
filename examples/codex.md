# codex

- repository: https://github.com/openai/codex
- latest tested revision: db5781a08872873a4df82fbb4b3dc6ffd98b5d15

## Runner Image

Codex's `//:rbe` platform asks for
`docker.io/mbolin491/codex-bazel@sha256:0a8e56…`, which is no longer on Docker
Hub. Hermetiq publishes a rebuild of Codex's own
`.github/workflows/Dockerfile.bazel` (Codex `8a559e7938`) with Node.js 22.22.0
added, the version in `codex-rs/node-version.txt`; Codex's CI installs Node
for its JavaScript tests:

```text
us-docker.pkg.dev/hermetiq-cloud/hermetiq-public/codex-bazel:8a559e7938-node22.22.0@sha256:49bc00a9b1cfe39b273daddfdba121b7f3f044cbb73f9036b27f46aa5e8ae95c
```

[`custom-values/rbeworkers/worker-codex.yaml`](../custom-values/rbeworkers/worker-codex.yaml)
runs it while still advertising the platform property Codex asks for, so
Codex needs no change.

## Bazel Version

The project is configured to use Bazel version 9.0.0.
If you are using Bazelisk, then the version is already configured via `.bazelversion`.

### Hermetiq Configuration

Configure the Hermetiq Build Event Protocol (BEP) backend, remote cache, and remote execution for Bazel as follows.

Replace the following placeholders with your Hermetiq account data.

- `$INSTANCE_NAME`: Your Project ID.
- `$CREDENTIAL_HELPER`: Path to your credential helper executable.
- `<your-domain>`: The `hosts.domainBase` you configured for the Hermetiq
  and Buildbarn charts. These examples assume both charts share one base
  domain, giving `bep.<your-domain>` (BEP), `bb.<your-domain>` (Buildbarn
  frontend gRPC), and `dashboard.<your-domain>` (web UI).

```
--bes_instance_name=$INSTANCE_NAME
--bes_backend=grpcs://bep.<your-domain>
--bes_timeout=120s
--bes_results_url=https://dashboard.<your-domain>/build/
--bes_upload_mode=wait_for_upload_complete

--remote_instance_name=$INSTANCE_NAME
--remote_cache=grpcs://bb.<your-domain>
--credential_helper=bep.<your-domain>=$CREDENTIAL_HELPER
--credential_helper=bb.<your-domain>=$CREDENTIAL_HELPER

--build_metadata="COMMIT_SHA=$(git rev-parse HEAD)"
--build_metadata="REPO=$(git config --get remote.origin.url)"
--build_metadata="BRANCH=$(git rev-parse --abbrev-ref HEAD)"
--generate_json_trace_profile
--experimental_profile_include_primary_output
--experimental_profile_include_target_label
--noslim_profile

--config=remote
--jobs=200
--remote_executor=grpcs://bb.<your-domain>

--test_env=CODEX_JS_REPL_NODE_PATH=/usr/local/bin/node
```

Keep `--remote_executor` after `--config=remote`: Codex's `remote` config
points it at BuildBuddy, and the later value wins.
`CODEX_JS_REPL_NODE_PATH` points Codex's JavaScript tests at the runner
image's Node.js, as Codex's CI does.

### Build Targets

The following command should succeed provided that the configuration above is applied.

```
bazel test //...
```

### Known Test Failures

At the tested revision, 110 of the 112 test targets pass:

- `//codex-rs/connectors:connectors-unit-tests` fails in
  `list_all_connectors_uses_shared_cache` ("cache should have been used") on
  any cluster: the test shares a process-wide cache with the other tests in
  its binary. Later Codex revisions removed it.
- `//codex-rs/app-server:app-server-all-test` can time out
  ("deadline has elapsed") while the whole suite runs at `--jobs=200`, and
  passes when run again.

## macOS Workers

Codex also builds with every action running on the
[macOS workers](macos-workers/README.md) example, from a Mac client.

- latest tested revision: d67d903b613126ac331b3e2ed27e9fb0b8d12fcd
- target: `//codex-rs/cli:codex`

Use the configuration above with two changes. Remove `--config=remote`, which
selects Codex's Linux `//:rbe` execution platform, and add:

```
--remote_default_exec_properties=OSFamily=Darwin
--remote_default_exec_properties=Arch=arm64
```

Codex's host platform carries no execution properties, so these send every
remote action to the macOS workers.

```
bazel build //codex-rs/cli:codex
```

The result is a debug `codex` binary (Mach-O arm64) that runs on the client.

Measured with one worker (8 vCPU, 14 GB) and a 4 vCPU Mac client, on an earlier
version of the macOS workers example:

| Run | Wall time | Actions |
| --- | --- | --- |
| From zero (empty worker cache) | 26m 34s | 3,859 executed remotely |
| After `bazel clean` | 42s | 3,858 remote cache hits |
| No-op rebuild | 0.6s | none |
| Edit in `codex-rs/cli` | 36s | 1 executed remotely |
| Edit in `codex-rs/core` | 9m 28s | 21 executed remotely |

The build from zero spends 25m 55s of its 26m 34s on the critical path, so more
workers would not make it much faster.

Worker requirements for this build:

- The NFSv4 build directory, which the example uses. With the native build
  directory, macOS can resolve a hard-linked executable's path to any of its
  links, so `rustc`'s `@executable_path` library lookup fails with
  `Library not loaded: @rpath/libLLVM.dylib`.
- At least 28 GB of memory. On a 14 GB worker, the final link of the 984 MB
  debug binary slowed to about 14 minutes once memory filled.
- Spotlight indexing off, which `install.sh` does. Indexing the build churn
  used about two cores.
