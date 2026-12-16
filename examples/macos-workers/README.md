# macOS workers

Run Buildbarn workers on Apple Silicon Macs outside the Kubernetes cluster so
Bazel actions requiring macOS or Xcode execute remotely. Any Apple Silicon Mac
running macOS 15+ reachable over SSH with passwordless sudo works (cloud Mac VMs
or your own hardware).

The worker route supports Envoy Gateway and kgateway. The kgateway example uses
kgateway v2.4.8, Gateway API v1.4.1 and Buildbarn chart 1.1.0 or later.

![macOS remote execution with Buildbarn](macos-workers.png)

## Architecture

Each Mac runs the upstream `bb_worker` and `bb_runner` `darwin_arm64` binaries
as launchd daemons, registers as `OSFamily=Darwin`, `Arch=arm64`, and connects
outbound over HTTPS:

- **Scheduler:** `workers.<your-domain>` routes to `scheduler:8983`, where the gateway permits only
  `OperationQueue/Synchronize` and requires a dedicated worker JWT (`sub` claim) and source IP in
  `WORKER_CIDRS`. In-cluster pools are unaffected.
- **CAS and Action Cache:** uses the existing `bb.<your-domain>` frontend with
  the same credentials; no storage port is exposed.

On the Mac, `bb_worker` and `bb_runner` run as `root`, with credentials, the
local CAS, logs and their sockets in root-only paths under `/var/bb`. Build
actions run as an unprivileged `_bbrunner` account with no sudo, no admin
groups and no writable home; `install.sh` refuses to continue if the image
gives it any of those. Actions use `bb_worker`'s NFSv4 virtual build directory
(avoiding macOS hardlink issues with `@executable_path`), Spotlight indexing is
disabled, and installed `/Applications/Xcode*.app` bundles are mapped into
`/var/bb/bin/xcode.json`. Keep the Mac dedicated to the worker, since any user
with sudo can read `/var/bb/worker`.

Every action on a Mac runs as the same `_bbrunner` account, so one Mac is one
trust domain. Each worker therefore serves a single instance name
(`BB_INSTANCE_NAME`); give each tenant its own Macs. Whenever no action is
running, `bb_runner` kills every `_bbrunner` process and `clean.sh` removes the
files `_bbrunner` left outside the build directory, so leftovers from one build
don't reach later ones. Actions running at the same time on one Mac can still
see each other.

## 1. Expose the scheduler worker route

Your Gateway needs an HTTPS listener covering `workers.<your-domain>` (such as a
`*.<your-domain>` wildcard). Before applying the policy:

- Verify the Gateway LoadBalancer Service sets `externalTrafficPolicy: Local` so
  Envoy sees real client IPs.
- Configure the listener to use the direct client address with zero trusted
  `X-Forwarded-For` hops. On kgateway, check `ListenerPolicy` settings
  `useRemoteAddress`, `xffNumTrustedHops` and `xffTrustedCIDRs`. On Envoy
  Gateway, check `ClientTrafficPolicy`.
- Create a dedicated OIDC client for workers (`WORKER_SUB`) using the same
  issuer and audience configured in `frontend.jwks`, and never give its
  credentials to a build client or credential helper. The scheduler trusts the
  instance name, platform and worker ID a worker reports, so anyone holding
  that token from `WORKER_CIDRS` can take actions from any queue, including the
  in-cluster Linux pools, and return results for them. Keep the token only on
  the Macs, where it is root-only.
- Make sure only routes in the release namespace can attach to the listener
  serving `workers.<your-domain>` (`allowedRoutes.namespaces.from: Same`, or a
  selector for that namespace). Otherwise a route in another namespace can claim
  the host and receive the workers' tokens without this policy.
- If the scheduler `NetworkPolicy` is enabled, allow the gateway proxy pods via
  `scheduler.networkPolicy.additionalWorkerPeers`.

For kgateway's managed proxy, put a `GatewayParameters` in the Gateway
namespace and reference it from the Gateway. Merge the Service setting into
the existing parameters object if the Gateway already uses one.

```yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: GatewayParameters
metadata:
  name: worker-ingress
spec:
  kube:
    service:
      type: LoadBalancer
      externalTrafficPolicy: Local
```

```yaml
# Fields on the Gateway
spec:
  infrastructure:
    parametersRef:
      group: gateway.kgateway.dev
      kind: GatewayParameters
      name: worker-ingress
```

Set the deployment and OIDC values. The following example addresses and
identity must be replaced with values for your workers.

```bash
export GATEWAY_POLICIES=envoyGateway  # or kgateway
export RELEASE_NAMESPACE=buildbarn GATEWAY_NAME=build-gateway BB_DOMAIN=build.example.com
export JWT_ISSUER=https://identity.example.com/ JWT_AUDIENCE=https://build.example.com
export JWKS_URI=https://identity.example.com/.well-known/jwks.json
export WORKER_SUB=build-workers@clients WORKER_CIDRS=192.0.2.0/24,2001:db8::/32
```

For kgateway, verify the proxy Service reports `Local` and the Gateway
reports `Programmed` before exposing the worker hostname.

```bash
kubectl -n "$RELEASE_NAMESPACE" get service -l "gateway.networking.k8s.io/gateway-name=$GATEWAY_NAME" \
  -o custom-columns='SERVICE:.metadata.name,EXTERNAL-TRAFFIC-POLICY:.spec.externalTrafficPolicy'
kubectl -n "$RELEASE_NAMESPACE" wait --for=condition=Programmed "gateway/$GATEWAY_NAME" --timeout=5m
```

Render and validate the policies and route before applying them.

```bash
./gateway.sh > worker-gateway.yaml &&
  kubectl apply --dry-run=server -f worker-gateway.yaml &&
  kubectl apply -f worker-gateway.yaml
```

The kgateway example uses a `TrafficPolicy` for JWT, subject and source-IP
checks. Its `BackendTLSPolicy` validates the JWKS server's DNS name against the
proxy's system trust store. Use an HTTPS JWKS URL signed by a trusted CA. For
a private CA, replace `wellKnownCACertificates` with `caCertificateRefs`
pointing to the CA bundle. The scheduler worker port must advertise
`appProtocol: kubernetes.io/h2c` when it serves cleartext gRPC. A scheduler
configured for in-cluster mTLS also needs the gateway to authenticate and
validate its upstream TLS connection.

Verify rejection from a host outside `WORKER_CIDRS`:

```bash
call() {
  curl -s --http2 -o /dev/null -D - -X POST \
    -H 'content-type: application/grpc' -H 'te: trailers' \
    --data-binary @/dev/null "$@" | grep -i grpc-status
}
u="https://workers.$BB_DOMAIN/buildbarn.remoteworker.OperationQueue/Synchronize"
call "$u"                                                                      # Envoy Gateway: 16, kgateway: 7
call -H "authorization: Bearer $TOKEN" "$u"                                    # 7  (PERMISSION_DENIED)
call -H "authorization: Bearer $TOKEN" -H "x-forwarded-for: <allowed-ip>" "$u" # 7  (header ignored)
```

kgateway checks the source address first. From a permitted egress address, a
missing JWT returns `16` and a valid JWT for a different subject returns `7`.

Status `13` means the request reached the scheduler and the IP rule is not
enforced.

## 2. Install a worker

Requires SSH access to the Mac with passwordless sudo and a
[Bazel credential helper](https://github.com/EngFlow/credential-helper-spec)
that returns headers for `https://bb.<your-domain>`.

```bash
export BB_DOMAIN=<your-domain> BB_INSTANCE_NAME=<instance> CREDENTIAL_HELPER=<helper>
./install-remote.sh <user>@<mac> [worker-id]
```

The worker serves only `BB_INSTANCE_NAME` (and instance names under it, such as
`<instance>/ci`). `install-remote.sh` copies the configs and scripts over SSH
and sends credentials on stdin. Credentials are written once and not
refreshed; re-run `install-remote.sh` to rotate them before expiry. Set
`BB_RELEASE` to match your cluster's `bb-worker` image tag if it differs from
the default in `install-remote.sh`.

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

Run the smoke and isolation checks, with `--remote_instance_name` set to the
worker's `BB_INSTANCE_NAME`:

```bash
cd example
bazel build //:host_info //:isolation_check --action_env=ISOLATION_RUN=$(uuidgen)
bazel build //:isolation_check --action_env=ISOLATION_RUN=$(uuidgen)
cat bazel-bin/host_info.txt bazel-bin/isolation_check.txt
```

- `//:host_info` prints the worker's macOS version, architecture, and SDK.
- `//:isolation_check` (never cached) verifies actions run as `_bbrunner` and
  cannot read `/var/bb/worker`, the logs or the file pool, list `/var/bb/cas`,
  use `sudo` or cron, signal `bb_runner` or reach its socket, hardlink
  root-only files into outputs, write a home directory, or mutate inputs. It
  leaves a process and a file behind, and the second run checks they were
  cleaned up. A new `ISOLATION_RUN` value stops Bazel reusing the first result.
- `//:hello` compiles and links a C++ binary with Xcode on the worker (run from
  a Mac client whose Xcode version is installed on the worker).

To route actions from another Bazel repo on a Mac client to these workers, add:

```bazelrc
build --remote_default_exec_properties=OSFamily=Darwin
build --remote_default_exec_properties=Arch=arm64
```

For a larger build, see [Codex on macOS workers](../codex.md#macos-workers),
which also covers worker memory sizing.

## Troubleshooting

| Symptom | Cause |
| --- | --- |
| `grpc-status 16` in `/var/bb/log/worker.log` | Missing or expired token. Re-run `install-remote.sh`. |
| `RBAC: access denied` | Worker egress IP is outside `WORKER_CIDRS`, `sub` does not match `WORKER_SUB`, or `externalTrafficPolicy: Local` is not set. |
| `Attempted to use Xcode installation with version "..."` | Client Xcode version is missing from `/var/bb/bin/xcode.json` on the worker. |

## Caveats

- No autoscaling: workers are provisioned and stopped manually.
- One tenant per Mac: actions share one account, and cleanup runs only when the
  Mac is idle.
- Static credentials: tokens are injected at install time and not auto-refreshed.
- No Completed Action Logger events are emitted by these workers.
