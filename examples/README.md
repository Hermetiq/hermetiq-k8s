# Examples

This directory contains runnable examples and project notes for validating
Hermetiq and Buildbarn remote execution setups. The examples range from small
smoke tests to larger open-source repositories that exercise C++, Go, Rust, and
container-dependent workflows.

## Table of Contents

- [Latest validation](#latest-validation)
- [Chromium (Siso)](#chromium-siso)
- [macOS Workers](#macos-workers)
- [CI exit codes](#ci-exit-codes)
- [Testcontainers](#testcontainers)
- [rules_itest](#rules_itest)
- [Sysbox Runner Image](#sysbox-runner-image)
- [Drake Runner Image](#drake-runner-image)
- [abseil-cpp](#abseil-cpp)
- [bazel-examples](#bazel-examples)
- [codex](#codex)
- [dagger (persistent workers)](#dagger-persistent-workers)
- [drake](#drake)
- [envoy](#envoy)

## Latest validation

On 2026-12-20 each example below ran from a Linux x86-64 client against one
Hermetiq install on Amazon EKS 1.37 (Buildbarn chart 1.2.0, its
`v1.2.0-beta.1` images, Microsoft Entra ID sign-in), with
`--remote_cache_compression` on every build. Chromium and the macOS workers
were not run.

| Example | Revision | Result |
|---|---|---|
| CI exit codes | this repository | 6 of 6 wrapper tests pass |
| abseil-cpp | 267879b | 239 of 239 tests pass |
| bazel-examples | 51f2529 | Go stages 1-3 (Bazel 8.5.0) and Rust 01-09 build; Bazel 7.4 can't use this Buildbarn ([why](bazel-examples.md)) |
| rules_itest | this repository | 8 of 8 tests pass on the size-class pools |
| Testcontainers | this repository | 2 of 2 tests pass on the Docker-in-Docker pool, and on the Sysbox pool with `buildbarn-sysbox-runner` 0.2.0 |
| dagger (persistent workers) | 57d07f7 | Builds |
| codex | db5781a | 110 of 112 tests pass; see [codex](codex.md#known-test-failures) |
| envoy | 250a2cc | 517 of 519 tests pass; the other two need a native build directory ([envoy](envoy.md#build-targets)) |
| drake | c72e0af | Everything builds except the targets that need drake's Rust toolchain, whose download is gone upstream ([drake](drake.md#status)) |

## Chromium (Siso)

`chromium-siso/` builds Chromium's `chrome` target remotely on Buildbarn with
Siso, Chromium's build tool, and reports every build to Hermetiq. It includes
two size-class worker pools for Google's `siso-chromium` runner image, the
Buildbarn values they need, the client configuration, and the build times to
expect.

- [chromium-siso/README.md](chromium-siso/README.md)

## macOS Workers

`macos-workers/` runs Buildbarn workers on Apple Silicon Macs outside the
cluster so actions needing macOS or Xcode execute remotely. It includes the
Gateway route and policy for the scheduler's worker API, SSH install scripts,
and a Bazel smoke and isolation test workspace.

- [macos-workers/README.md](macos-workers/README.md)

## CI exit codes

`ci/` has a Bazel wrapper for CI jobs. When only the build event upload to
Hermetiq failed, it exits with the build's own result instead of 38 or 45,
which it reads from the build event JSON file.

- [ci/README.md](ci/README.md)

## Testcontainers

`testcontainers/` is the most complete example in this directory. It is a
self-contained Bazel + Go workspace that runs Testcontainers tests through
Buildbarn remote execution.

It includes:

- A lightweight Redis smoke test.
- A larger Vespa deploy/feed/query workflow.
- Per-target `exec_properties` that route Docker-dependent tests to the
  Buildbarn Testcontainers worker pool.
- Pod scheduling requirements for both DinD and Sysbox worker fleets.

Start here when validating that Docker-capable Buildbarn workers are wired
end-to-end:

- [testcontainers/README.md](testcontainers/README.md)

## rules_itest

`rules_itest/` runs integration tests with
[rules_itest](https://github.com/hermeticbuild/rules_itest) through Buildbarn
remote execution on FUSE-backed `RbeWorker` pools, with no Docker daemon. Each
test starts its own Redis, PostgreSQL and first-party Go service as child
processes of one remote test action, and its result is cacheable.

It includes:

- Redis built from source with a hermetic LLVM toolchain.
- A throwaway PostgreSQL cluster with a schema task, and a Go HTTP service
  that depends on both stores.
- What the FUSE virtual build directory changes for services that keep state
  in `TEST_TMPDIR`, and how the tests behave under concurrency and timeouts.

- [rules_itest/README.md](rules_itest/README.md)

## Sysbox Runner Image

`sysbox-runner-image/` contains an example Dockerfile and entrypoint for a
Buildbarn runner image that starts Docker inside the runner container under
Sysbox.

Use it with `custom-values/rbeworkers/optional/testcontainers-sysbox/worker-testcontainers-sysbox.yaml` when
you want a Sysbox-backed worker pool instead of the Docker-in-Docker sidecar
pool.

- [sysbox-runner-image/README.md](sysbox-runner-image/README.md)

## Drake Runner Image

`drake-runner-image/` contains an Ubuntu 24.04 x86-64 Buildbarn runner image
with CMake, GCC 13, and Clang 20 for building Drake remotely. Deploy it with
[`custom-values/rbeworkers/optional/drake/worker-drake.yaml`](../custom-values/rbeworkers/optional/drake/worker-drake.yaml).

- [drake-runner-image/README.md](drake-runner-image/README.md)

## abseil-cpp

`abseil-cpp.md` documents a tested Hermetiq configuration for
`github.com/abseil/abseil-cpp`, including the Bazel version, a hermetic C/C++
toolchain patch, project flags, BEP upload, remote cache, and remote execution
settings.

- [abseil-cpp.md](abseil-cpp.md)

## bazel-examples

`bazel-examples.md` documents Hermetiq configuration for
`github.com/bazelbuild/examples`, with notes for the Go and Rust tutorial
projects. It calls out where the upstream examples need a hermetic LLVM
toolchain before they are remote-execution friendly.

- [bazel-examples.md](bazel-examples.md)

## codex

`codex.md` documents a tested Hermetiq configuration for
`github.com/openai/codex`, including BEP upload, remote cache, remote execution,
and the expected `bazel test //...` validation command. It also covers building
the Codex CLI on the macOS workers example.

- [codex.md](codex.md)

## dagger (persistent workers)

`dagger-persistent-workers.md` builds the Kotlin tests of
`github.com/google/dagger` with persistent workers, which keep the Java and
Kotlin compilers running between remote actions. It includes the client
configuration and the build times with and without them.

- [dagger-persistent-workers.md](dagger-persistent-workers.md)

## drake

`drake.md` documents a Hermetiq configuration for
`github.com/RobotLocomotion/drake` using the `drake-runner-image` above,
including the required remote execution platform, BEP upload, remote cache,
and remote execution settings. A full `bazel build //...` has not yet passed;
the current status is documented alongside the configuration.

- [drake.md](drake.md)

## envoy

`envoy.md` documents a tested Hermetiq configuration for
`github.com/envoyproxy/envoy`, including Envoy's generated remote execution
platform, the matching Envoy worker pool, BEP upload, remote cache, remote
execution, and the expected `bazelisk build //source/exe:envoy-static`
validation command.

- [envoy.md](envoy.md)
