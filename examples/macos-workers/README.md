# macOS workers

This example runs Buildbarn workers on Apple Silicon Macs outside the cluster,
so Bazel actions that need macOS or Xcode can run remotely. It uses
[Namespace](https://namespace.so) macOS instances, but nothing on the Mac is
specific to Namespace except `up.sh` and `down.sh`.

- tested with: Buildbarn chart 1.0.x, bb-remote-execution
  `20261113T075319Z-f22e022`, Envoy Gateway v1.7, macOS 15 with Xcode 15.4 to
  16.4, Bazel 9.2 and 9.3

![macOS remote execution on Namespace](macos-workers.png)

[`macos-workers.svg`](macos-workers.svg) is the editable source of the diagram.

## How it connects

Each Mac runs the upstream `bb_worker` and `bb_runner` darwin_arm64 release
binaries, the same release as the cluster's bb-worker image. They register
with the scheduler as `OSFamily=Darwin`, `Arch=arm64` and connect out over
HTTPS. Nothing connects in to the Mac.

- Scheduler: a new hostname, `workers.<your-domain>`, routed to
  `scheduler:8983`. Only `OperationQueue/Synchronize`, the call workers use, is
  allowed. An Envoy Gateway SecurityPolicy requires a JWT for one client (its
  `sub` claim) and a source address in the Macs' egress ranges.
- CAS and Action Cache: the existing frontend, `bb.<your-domain>`, with the
  same credentials. No storage port is exposed.

In-cluster pools keep dialing `scheduler:8983` directly and don't change.

Each Mac gets its credentials once, when it starts. Instances are replaced
before the token expires instead of refreshing it, so `DURATION` has to be
shorter than the token lifetime. `up.sh` checks that for bearer JWTs.

## On the Mac

`install.sh` sets up two launchd daemons:

| Path | Owner, mode | Holds |
| --- | --- | --- |
| `/var/bb` | root, 0711 | traverse only for other users |
| `/var/bb/worker` | root, 0700 | credentials, worker config |
| `/var/bb/cas` | root, 0700 | local CAS |
| `/var/bb/build` | NFSv4 mount | action directories, served by `bb_worker` |
| `/var/bb/bin` | root, 0755 | binaries, `run.sh`, `bb_runner.jsonnet`, `xcode.json` |
| `/var/bb/sock` | `_bbrunner`, 0755 | runner socket |
| `/var/bb/log` | root, 0755 | `worker.log`, `runner.log` |

`bb_worker` runs as root. The Namespace login user has passwordless sudo, so
root is no weaker a boundary. `bb_runner`, and so every action, runs as
`_bbrunner`, a hidden account with no sudo and no access to the credentials or
the local CAS. Concurrent actions on one Mac share `_bbrunner`, as actions in
an in-cluster pod share a user.

The build directory is bb_worker's virtual build directory over NFSv4: inputs
appear read-only and on demand. A native build directory doesn't work here.
It hardlinks every input into each action, and macOS reports a hardlinked
executable's path as any of its links, so a toolchain that loads libraries
from `@executable_path` (rustc does) intermittently finds another action's or
the cache's copy. It also spends most of the worker's CPU creating and
removing links. NFSv4 minor version 1 fails to mount on Namespace VMs, so the
config uses 4.0. `install.sh` also turns off Spotlight, which otherwise
indexes the build churn.

`install.sh` also maps each `/Applications/Xcode_*.app` to the
`XCODE_VERSION_OVERRIDE` value Bazel sends (`16.0.0.16A242d`) for
`bb_runner`'s `appleXcodeDeveloperDirectories`.

## Set up the route

The chart's Gateway must have an HTTPS listener that covers
`workers.<your-domain>`; a wildcard for `*.<your-domain>` does. Before you rely
on the IP rule, check two things:

- The gateway's LoadBalancer Service has `externalTrafficPolicy: Local`, so
  Envoy sees the client's address.
- No ClientTrafficPolicy trusts `X-Forwarded-For` hops. Envoy Gateway v1.7
  ignores `sourceCIDRs`, so the rule uses `clientCIDRs`, which follows
  `X-Forwarded-For` when hops are trusted.

```bash
export NAMESPACE=<release-namespace> GATEWAY_NAME=<gateway> BB_DOMAIN=<your-domain>
export JWT_ISSUER=<issuer> JWT_AUDIENCE=<audience> JWKS_URI=<jwks-url>
export WORKER_SUB=<client-id>@clients WORKER_CIDRS=<cidr>,<cidr>
./gateway.sh | kubectl apply --dry-run=server -f -
./gateway.sh | kubectl apply -f -
```

Use the issuer and audience from the chart's `frontend.jwks`, so the same
token works on the frontend. Namespace lists a workspace's egress ranges on the
dashboard's Networking page.

Then check that it rejects what it should, from a machine outside those ranges:

```bash
call() { curl -s --http2 -o /dev/null -D - -X POST -H 'content-type: application/grpc' \
  -H 'te: trailers' --data-binary @/dev/null "$@" | grep -i grpc-status; }
u=https://workers.$BB_DOMAIN/buildbarn.remoteworker.OperationQueue/Synchronize
call "$u"                                              # 16: no token
call -H "authorization: Bearer $TOKEN" "$u"            # 7: wrong address
call -H "authorization: Bearer $TOKEN" -H 'x-forwarded-for: <cidr address>' "$u"   # still 7
```

A `13` means the request reached the scheduler, so the IP rule isn't enforced.

## Start and stop workers

You need `nsc` logged in to your Namespace workspace and a
[credential helper](https://github.com/EngFlow/credential-helper-spec) that
returns the worker client's token for `https://bb.<your-domain>`.

```bash
export BB_DOMAIN=<your-domain> CREDENTIAL_HELPER=<helper>
DURATION=4h ./up.sh 1      # SHAPE=6x14 MACOS=15.x
./down.sh                  # lists instance IDs
./down.sh <instance-id>
```

`up.sh` sends the credentials to `install.sh` over SSH stdin, so they never
appear in a command line. It prints each instance ID as soon as the instance
exists. `down.sh` only destroys the IDs you pass.

Use macOS 15 or later. Large links need memory: a 14 GB instance slowed to a
crawl linking a ~1 GB debug binary once its memory filled, so prefer 28 GB for
big Rust or C++ targets. Namespace plans cap instance lifetime (three hours on
the plan this was tested on), and `nsc extend` can't go past the cap.

Set `BB_RELEASE` to the bb-remote-execution tag of the
cluster's bb-worker image; `install.sh` pins the digests of the default tag and
falls back to the release's `sha256` file for others.

## Check it works

The scheduler's page lists a platform queue `Arch="arm64" OSFamily="Darwin"`
with one idle worker per vCPU.

`example/` is a Bazel workspace with a Darwin execution platform. Put the
endpoint in `example/user.bazelrc`:

```
build --remote_executor=grpcs://bb.<your-domain>
build --remote_instance_name=<instance>
build --credential_helper=bb.<your-domain>=<helper>
```

```bash
cd example
bazel build //:host_info //:isolation_check
cat bazel-bin/host_info.txt bazel-bin/isolation_check.txt
```

- `host_info` prints the worker's macOS version, architecture and SDK.
- `isolation_check` runs as `_bbrunner` and fails if the action can read the
  credentials, list the worker's CAS, use sudo or change its input. It is never
  cached, so run it after any change to the worker setup.
- `hello` is a `cc_binary` compiled and linked with Xcode on the worker. Build
  it from a Mac whose Xcode version is installed on the worker; Bazel
  configures the toolchain from the client's Xcode.

## Codex

[openai/codex](https://github.com/openai/codex) builds on these workers
unchanged. Its macOS toolchain is hermetic (LLVM and a macOS SDK from the
module graph), so the Mac client needs only Bazel. Bazel's host platform has
no exec properties, so `--remote_default_exec_properties` sends every remote
action to the Darwin queue. Don't use Codex's `--config=remote`, which targets
its Linux platform.

```
# codex/user.bazelrc on a Mac client
build --remote_executor=grpcs://bb.<your-domain>
build --remote_instance_name=<instance>
build --credential_helper=bb.<your-domain>=<helper>
build --remote_default_exec_properties=OSFamily=Darwin
build --remote_default_exec_properties=Arch=arm64
```

`bazel build //codex-rs/cli:codex` with one 8 vCPU / 14 GB worker:

| Build | Time |
| --- | --- |
| From zero, every action executed | 26.6 min |
| Cached, after `bazel clean` | 42 s |
| Edit in `codex-rs/cli` | 36 s |
| Edit in `codex-rs/core` | 9.5 min |

The full build follows its critical path, so more workers won't shorten it
much.

## Troubleshooting

| Symptom | Cause |
| --- | --- |
| `transport: authentication handshake failed: EOF` | No SNI. Each client in `bb_worker.jsonnet` sets `tls.serverName`. |
| `grpc-status 16` in `worker.log` | Missing or expired token. Replace the instance. |
| `RBAC: access denied` | Source address outside `WORKER_CIDRS`, or the token's `sub` isn't `WORKER_SUB`. |
| `Attempted to use Xcode installation with version "..." while only [] are supported` | `/var/bb/bin/xcode.json` doesn't list that Xcode. |
| `launchctl submit` fails | It doesn't work from SSH; `install.sh` uses system LaunchDaemons. |
| `Library not loaded: @rpath/... (errno=13)` | A native build directory with hardlinked toolchains. Use the NFSv4 build directory. |
| `Mounting NFS volume failed: invalid argument` | NFSv4 minor version 1; leave `minorVersion` unset. |

## Limits

- Instances are started by hand. Namespace's Compute API can create them for
  an autoscaler.
- Workers don't send Completed Action Logger events.
- Give workers their own client. Anyone with the worker client's credentials
  and a machine in `WORKER_CIDRS` can register a worker, and a worker receives
  other builds' inputs and writes Action Cache entries.
- If the scheduler's NetworkPolicy is on, allow the Envoy Gateway pods with
  `scheduler.networkPolicy.additionalWorkerPeers`.
