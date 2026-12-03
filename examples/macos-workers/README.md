# macOS workers

Run Buildbarn workers on Apple Silicon Macs outside the Kubernetes cluster so
Bazel actions requiring macOS or Xcode execute remotely. Any Apple Silicon Mac
running macOS 15+ reachable over SSH with passwordless sudo works (cloud Mac VMs
or your own hardware).

Tested with Buildbarn chart 1.0.x and Envoy Gateway v1.7.

![macOS remote execution with Buildbarn](macos-workers.png)

## Architecture

Each Mac runs the upstream `bb_worker` and `bb_runner` `darwin_arm64` binaries
as launchd daemons, registers as `OSFamily=Darwin`, `Arch=arm64`, and connects
outbound over HTTPS:

- **Scheduler:** `workers.<your-domain>` routes to `scheduler:8983`, restricted
  to `OperationQueue/Synchronize` and gated by an Envoy Gateway `SecurityPolicy`
  requiring a dedicated worker JWT (`sub` claim) and source IP in
  `WORKER_CIDRS`. In-cluster pools are unaffected.
- **CAS and Action Cache:** uses the existing `bb.<your-domain>` frontend with
  the same credentials; no storage port is exposed.

On the Mac, `bb_worker` runs as `root` with credentials and the local CAS in
root-only paths under `/var/bb`, while `bb_runner` and all build actions run as
an unprivileged `_bbrunner` account with no sudo and no access to credentials or
the local CAS. Actions use `bb_worker`'s NFSv4 virtual build directory
(avoiding macOS hardlink issues with `@executable_path`), Spotlight indexing is
disabled, and installed `/Applications/Xcode*.app` bundles are mapped into
`/var/bb/bin/xcode.json`. Keep the Mac dedicated to the worker, since any user
with sudo can read `/var/bb/worker`.

## 1. Expose the scheduler worker route

Your Gateway needs an HTTPS listener covering `workers.<your-domain>` (such as a
`*.<your-domain>` wildcard). Before applying the policy:

- Verify the Gateway LoadBalancer Service sets `externalTrafficPolicy: Local` so
  Envoy sees real client IPs.
- Verify no `ClientTrafficPolicy` trusts `X-Forwarded-For` hops (`SecurityPolicy`
  uses `clientCIDRs` because Envoy Gateway v1.7 ignores `sourceCIDRs`).
- Create a dedicated OIDC client for workers (`WORKER_SUB`) using the same
  issuer and audience configured in `frontend.jwks`. Anyone with that token from
  `WORKER_CIDRS` can register a worker and receive build inputs.
- If the scheduler `NetworkPolicy` is enabled, allow the Envoy Gateway pods via
  `scheduler.networkPolicy.additionalWorkerPeers`.

```bash
export RELEASE_NAMESPACE=<release-namespace> GATEWAY_NAME=<gateway> BB_DOMAIN=<your-domain>
export JWT_ISSUER=<issuer> JWT_AUDIENCE=<audience> JWKS_URI=<jwks-url>
export WORKER_SUB=<client-id>@clients WORKER_CIDRS=<cidr>,<cidr>
./gateway.sh | kubectl apply -f -
```

Verify rejection from a host outside `WORKER_CIDRS`:

```bash
call() {
  curl -s --http2 -o /dev/null -D - -X POST \
    -H 'content-type: application/grpc' -H 'te: trailers' \
    --data-binary @/dev/null "$@" | grep -i grpc-status
}
u="https://workers.$BB_DOMAIN/buildbarn.remoteworker.OperationQueue/Synchronize"
call "$u"                                                                      # 16 (UNAUTHENTICATED)
call -H "authorization: Bearer $TOKEN" "$u"                                    # 7  (PERMISSION_DENIED)
call -H "authorization: Bearer $TOKEN" -H "x-forwarded-for: <allowed-ip>" "$u" # 7  (header ignored)
```

Status `13` means the request reached the scheduler and the IP rule is not
enforced.

## 2. Install a worker

Requires SSH access to the Mac with passwordless sudo and a
[Bazel credential helper](https://github.com/EngFlow/credential-helper-spec)
that returns headers for `https://bb.<your-domain>`.

```bash
export BB_DOMAIN=<your-domain> CREDENTIAL_HELPER=<helper>
./install-remote.sh <user>@<mac> [worker-id]
```

`install-remote.sh` copies the configs and `install.sh` over SSH and sends
credentials on stdin. Credentials are written once and not refreshed; re-run
`install-remote.sh` to rotate them before expiry. Set `BB_RELEASE` to match your
cluster's `bb-worker` image tag if it differs from the default in
`install-remote.sh`.

To stop a worker:

```bash
ssh <user>@<mac> 'sudo launchctl bootout system/com.hermetiq.bb_worker; sudo launchctl bootout system/com.hermetiq.bb_runner'
```

## 3. Verify with the example workspace

After install, the scheduler web UI should show a queue for
`Arch="arm64" OSFamily="Darwin"` with one worker slot per vCPU.

Configure `examples/macos-workers/example/user.bazelrc`:

```bazelrc
build --remote_executor=grpcs://bb.<your-domain>
build --remote_instance_name=<instance>
build --credential_helper=bb.<your-domain>=<helper>
```

Run the smoke and isolation checks:

```bash
cd example
bazel build //:host_info //:isolation_check
cat bazel-bin/host_info.txt bazel-bin/isolation_check.txt
```

- `//:host_info` prints the worker's macOS version, architecture, and SDK.
- `//:isolation_check` (never cached) verifies actions run as `_bbrunner` and
  cannot read `/var/bb/worker`, list `/var/bb/cas`, use `sudo`, or mutate
  inputs.
- `//:hello` compiles and links a C++ binary with Xcode on the worker (run from
  a Mac client whose Xcode version is installed on the worker).

To route actions from another Bazel repo on a Mac client to these workers, add:

```bazelrc
build --remote_default_exec_properties=OSFamily=Darwin
build --remote_default_exec_properties=Arch=arm64
```

## Troubleshooting

| Symptom | Cause |
| --- | --- |
| `grpc-status 16` in `/var/bb/log/worker.log` | Missing or expired token. Re-run `install-remote.sh`. |
| `RBAC: access denied` | Worker egress IP is outside `WORKER_CIDRS`, `sub` does not match `WORKER_SUB`, or `externalTrafficPolicy: Local` is not set. |
| `Attempted to use Xcode installation with version "..."` | Client Xcode version is missing from `/var/bb/bin/xcode.json` on the worker. |

## Caveats

- No autoscaling: workers are provisioned and stopped manually.
- Static credentials: tokens are injected at install time and not auto-refreshed.
- No Completed Action Logger events are emitted by these workers.
