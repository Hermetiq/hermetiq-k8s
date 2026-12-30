Buildbarn chart 1.3.0 keeps builds going when a storage pod or the scheduler restarts: storage holds two copies of every item, and the scheduler hands its queue to its replacement. Both are now on by default. The frontend can also accept Hermetiq API keys.

| Chart | Version | Application version |
|---|---:|---:|
| Hermetiq | `1.3.0` | `v1.3.0` |
| Buildbarn | `1.3.0` | `v1.3.1` |
| BB Worker Operator | `1.2.0` | `v1.2.0` |

**Read [Upgrading from 1.2.1](#upgrading-from-121) first.** The new defaults change how much disk the cache needs, and the upgrade should run while no builds are running.

## Highlights

### Two copies of every cached item

Builds continue while a storage pod is down, because another pod has a copy of everything it holds. The same disks keep items for about half as long. See [High availability for Buildbarn storage](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/docs/buildbarn-storage-high-availability.md).

### Scheduler upgrades that don't interrupt builds

The scheduler passes its queue to its replacement, and a second scheduler pod stands by. This applies to upgrades after this one: the 1.2.1 scheduler can't pass on its queue unless you had already turned handover on. See [Upgrade the Buildbarn scheduler while builds run](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/docs/scheduler-handover.md).

### More ways to sign in

The frontend can ask a gRPC service that you run who a client is, with `frontend.remoteAuthentication`. That is also how it accepts Hermetiq API keys, next to your identity provider's tokens. It's off by default. See [API keys for builds](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/docs/api-keys.md) and [Authentication with your own service](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/charts/buildbarn/README.md#authentication-with-your-own-service).

## More improvements

- **Better use of small workers.** Size class analysis and background learning are on by default for queues in `scheduler.predeclaredPlatformQueues` with several size classes. The scheduler reruns some actions on a smaller worker to learn whether they fit. See [Background learning](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/docs/iscc-size-classes.md#background-learning).
- **Frontend autoscaling by kind of load.** `keda.frontend.prometheusTriggers` can scale on open execution streams separately from cache traffic. The existing defaults don't change. See [Frontend autoscaling](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/charts/buildbarn/README.md#frontend-autoscaling).
- **Persistent workers for Buck2.** Buck2 actions that ask for a persistent worker now run in one, on pools with persistent workers turned on.

## Fixes

- With `gateway.policies=kgateway`, a remote execution or cache call that sends no data for 5 minutes, such as a long action, is no longer cut off.
- With `frontend.jwks.allowAnonymous: false`, Hermetiq can read trace profiles and logs from the cache again. `frontend-internal` no longer needs a token, and its callers can read but not write or execute.
- Scheduler handover keeps the state of running builds if the two schedulers lose their connection during the switch.
- On Linux, stopping a persistent worker also stops child processes that left its process group.
- A worker no longer hangs if something creates a directory inside a build directory that has just been deleted.

## Behavior changes

- **The `grpc-cache-proxy` sidecar is gone.** The upgrade stops while your values still turn it on. If it checked your clients' tokens, set up its replacement in the same upgrade, or anyone who can reach the frontend can use the cache. See [Moving off grpc-cache-proxy](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/charts/buildbarn/README.md#moving-off-grpc-cache-proxy).
- **Custom frontend authorizers may need a change.** With `frontend.jwks.allowAnonymous: false`, custom read authorizers have to accept `private.internal`. Custom write and execute authorizers that don't check the token's metadata have to refuse it.
- **Some releases keep one copy and one scheduler.** Two copies and handover stay off with upstream Buildbarn's images, in-cluster mTLS or `configOverrides` of the files they are configured in. Two copies also stay off with a single storage pod or storage in a separate release. The install notes say why.

## Upgrading from 1.2.1

1. Decide about disk. To keep items as long as today, double the storage disks or the shards. To stay with one copy and one scheduler, set these before you upgrade:

   ```yaml
   storage:
     replication:
       enabled: false
   scheduler:
     handover:
       enabled: false
   ```

2. If your values pin the tags or digests of Buildbarn images from 1.2.1, remove them. If an `RbeWorker` pins upstream's `bb-worker` image, the upgrade stops, because that image can't use two copies.
3. If you use the `grpc-cache-proxy` sidecar, upgrade Hermetiq to 1.3.0 first, then follow [Moving off grpc-cache-proxy](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/charts/buildbarn/README.md#moving-off-grpc-cache-proxy).
4. Upgrade with your values file while no builds are running. Don't use `--reuse-values`: it keeps the old chart's defaults.

   ```bash
   helm upgrade buildbarn oci://ghcr.io/hermetiq/buildbarn \
     --namespace hermetiq --version 1.3.0 \
     --values buildbarn-values.yaml
   ```

The storage, scheduler, frontend and worker pods restart once. Storage pods restart one at a time, at least 40 seconds each, and keep their data. Items already stored get their second copy as builds use them. The [README](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/README.md) has more on upgrading while builds have to run.

[Hermetiq 1.3.0](https://github.com/Hermetiq/hermetiq-k8s/releases/tag/hermetiq-v1.3.0) and [BB Worker Operator 1.2.0](https://github.com/Hermetiq/hermetiq-k8s/releases/tag/bb-worker-operator-v1.2.0) are released alongside this version.

## Verify

The chart is signed with cosign. See [Chart and image integrity](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/docs/image-integrity.md#helm-charts). Hermetiq's images are signed with the repository's image key; see [Container images](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.3.0/docs/image-integrity.md#container-images).
