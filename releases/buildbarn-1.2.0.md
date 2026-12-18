Buildbarn chart 1.2.0 runs Hermetiq's own signed builds of Buildbarn, which bring three experimental features: persistent workers that keep compilers warm between remote actions, storage that survives the loss of a pod, and scheduler upgrades that don't interrupt running builds. It also adds kgateway support, Microsoft Entra ID sign-in, alerts for failed storage pods, and faster frontend rollouts.

| Chart | Version | Application version |
|---|---:|---:|
| Hermetiq | `1.1.0` | `v1.1.0` |
| Buildbarn | `1.2.0` | `v1.2.0-beta.1` |
| BB Worker Operator | `1.1.0` | `v1.1.1` |

Upgrading from 1.0.2? Read [Upgrading from 1.0.2](#upgrading-from-102) first. Upgrade the BB Worker Operator chart to 1.1.0 before this one.

## Highlights

### Hermetiq's builds of Buildbarn

The storage, scheduler, worker and runner installer images now default to Hermetiq's `v1.2.0-beta.1` release, built from its open source forks of [bb-storage](https://github.com/Hermetiq/bb-storage) and [bb-remote-execution](https://github.com/Hermetiq/bb-remote-execution). They are signed, and built with Go 1.27.5 and `go-jose` v4, so they carry none of the known vulnerabilities in Go 1.27.4 and `go-jose` v3. We're working to contribute the forks' changes upstream. The browser, remote asset and portal images are still upstream Buildbarn's.

Upstream's images from `ghcr.io/buildbarn` still work for everything except the three experimental features below. See [Images](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/charts/buildbarn/README.md#images) for how to use them.

### Persistent workers (experimental)

Java, Kotlin and Scala compilers can stay running between remote actions, instead of starting cold for each one. With `persistentWorkers.enabled`, the scheduler sends the actions that can use a persistent worker, which Bazel marks with `--experimental_remote_mark_tool_inputs`, to dedicated worker pools. All other actions go to your other pools. The pools are `RbeWorker`s, shared by all tenants or private to one, and need BB Worker Operator chart 1.1.0.

[Dagger's Kotlin tests](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/examples/dagger-persistent-workers.md) built in 2m 42s with warm workers, against 27m 39s without them. See the [persistent workers guide](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/charts/buildbarn/docs/persistent-workers.md).

### Storage high availability (experimental)

With `storage.replication.enabled`, the frontends, scheduler and workers write every cached item to two storage pods, in different zones where possible. If one pod is down, they read the other copy and keep writing, and missed writes are handed back when the pod returns. `BuildbarnStorageShardDown` and `BuildbarnStorageShardMissing` alerts fire when a storage pod stops answering or is missing. See [Storage high availability](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/docs/buildbarn-storage-high-availability.md).

### Upgrade the scheduler while builds run (experimental)

With `scheduler.handover.enabled`, a scheduler pod passes its queue and running actions to its replacement before it stops, so running actions keep running. A standby scheduler can take over when a node is drained, and `scheduler.configurationReloadInterval` applies queue and routing changes without a restart. Handover also needs Hermetiq's `bb-scheduler-coordinator` image, which is available on request from [support@hermetiq.com](mailto:support@hermetiq.com). See [Scheduler handover](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/docs/scheduler-handover.md).

## More improvements

- **kgateway.** `gateway.policies` chooses the Gateway API implementation the chart renders policies for: `envoyGateway` (the default), `kgateway` or `none`. See [Install Hermetiq and Buildbarn with kgateway](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/docs/kgateway.md).
- **Microsoft Entra ID.** `frontend.jwks.allowAnonymous`, `metadataExtractionExpression`, configurable read authorizers, and `browser.backendAuth.oauth2` so the browser can read the cache when anonymous access is off. See [Microsoft Entra ID](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/docs/entra-id.md).
- **Faster frontend rollouts.** With grpc-cache-proxy enabled, frontend pods without active calls stop within seconds instead of after 30 minutes. Active calls still get their full grace period.
- **External workers.** The scheduler's worker Service port advertises HTTP/2, and the kgateway example limits the worker method by JWT identity and source network.
- **Annotations per workload.** `podAnnotations` can be set for storage, frontend, scheduler, browser, remote asset, portal and JWKS sync pods separately, for example to keep storage pods from being disrupted by Karpenter.
- **Fewer worker metrics.** By default the worker scrape drops the `buildbarn_fuse_raw_file_system_*` series, about a fifth of each worker pod's series, which nothing reads. `vmPodScrapes.metricRelabelConfigs` sets relabeling per component.
- **Storage keepalive.** `storage.grpcClient.keepalive` and `storage.grpcServers.keepaliveEnforcementPolicy` let clients notice a storage pod that stops answering.
- **Scheduler spread.** `scheduler.podAntiAffinity.enabled` prefers a different node for each scheduler pod.
- **Storage sharding extras.** `storage.sharding.extraConfig` adds fields to a component's sharding configuration, for images that support them.
- **Storage recovery.** New guidance on recovering storage volumes after a node loses power, and on tuning storage pod eviction with `storage.tolerations`.

## Fixes

- Changing `storage.replicas` with `helm upgrade` no longer restarts every storage pod. Offline renders, such as `helm template` or Argo CD, still do.
- Setting both `commonAnnotations` and `podAnnotations` no longer renders invalid pod annotations.
- The install notes no longer join the storage operations link and the endpoint list on one line.

## Behavior changes

- **Image defaults.** As above, four images now default to Hermetiq's builds. Their tags are immutable, and the published chart pins their digests. If you override a tag, clear the matching digest.
- **`scheduler.handover.cdcCompatibleFork` defaults to `true`**, because the default scheduler supports the chunked storage configuration. Set it to `false` if you pin an older fork image.

## Upgrading from 1.0.2

1. Upgrade the BB Worker Operator chart to 1.1.0, applying its CRD first. See its [release notes](https://github.com/Hermetiq/hermetiq-k8s/releases/tag/bb-worker-operator-v1.1.0).
2. Check your values for `images.storage`, `images.scheduler`, `images.worker` and `images.runnerInstaller`. Remove them to use Hermetiq's builds, or keep upstream's as described in [Images](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/charts/buildbarn/README.md#images). Remove pinned digests from 1.0.2.
3. Upgrade with your values file. Don't use `--reuse-values`: it keeps the old chart's defaults, including its images.

   ```bash
   helm upgrade buildbarn oci://ghcr.io/hermetiq/buildbarn \
     --namespace hermetiq --version 1.2.0 \
     --values buildbarn-values.yaml
   ```

With new images, the storage pods restart one at a time and keep their data. The scheduler, frontends and worker pools restart too, and workers finish their running actions first. Without storage high availability, each storage pod's items are unavailable while it restarts, so upgrade when few builds are running.

The experimental features are off by default. Turn them on in a later upgrade, following their guides.

## Verify

The chart is signed with cosign. See [Chart and image integrity](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/docs/image-integrity.md#helm-charts). The four Hermetiq images are signed with the repository's image key; see [Container images](https://github.com/Hermetiq/hermetiq-k8s/blob/buildbarn-v1.2.0/docs/image-integrity.md#container-images).
