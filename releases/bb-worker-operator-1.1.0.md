BB Worker Operator chart 1.1.0 adds persistent worker pools and pools whose actions can't reach the network, and keeps pools from scaling down when the scheduler's metrics stop arriving. Its operator image, v1.1.1, is built with Go 1.27.5.

| Chart | Version | Application version |
|---|---:|---:|
| Hermetiq | `1.1.0` | `v1.1.0` |
| Buildbarn | `1.2.0` | `v1.2.0-beta.1` |
| BB Worker Operator | `1.1.0` | `v1.1.1` |

Upgrade this chart before Buildbarn 1.2.0. Apply its CRD first; see [Upgrading from 1.0.1](#upgrading-from-101).

## Highlights

### Persistent worker pools (experimental)

`spec.config.generated.persistentWorkers` turns a pool into one that keeps compilers and other build tools running between actions. Set how many a pod keeps, and how much memory the idle ones may use before the longest idle is stopped. Like any other pool, it can be shared by all tenants, or private to one with `instanceNamePrefix`.

Such pools need Hermetiq's `bb-worker` and `bb-runner-installer` images, which are the defaults of Buildbarn chart 1.2.0. The operator reports `SpecInvalid` for a pool that uses upstream's. See [Persistent workers](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.1.0/charts/bb-worker-operator/README.md#persistent-workers) and the Buildbarn chart's [persistent workers guide](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.1.0/charts/buildbarn/docs/persistent-workers.md).

### Actions limited to localhost

`spec.runner.actionNetwork.mode: loopback-only` stops a pool's actions from opening connections outside their pod, while the worker and runner keep their network access. Set `spec.images.runnerInstaller` to this release's `bb-runner-network-installer` image. That image contains upstream Buildbarn's runner, so a pool can't use it together with persistent workers. See [Action networking: localhost only](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.1.0/charts/bb-worker-operator/README.md#action-networking-localhost-only).

### Pools keep their size when metrics stop

When the scheduler's metrics for a pool's queue are missing, the generated autoscaling trigger now reports an error to KEDA, instead of an empty queue. The pool keeps its size, or uses `autoscaling.fallback`, instead of scaling down while builds may still be running. See [When metrics stop arriving](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.1.0/charts/bb-worker-operator/README.md#when-metrics-stop-arriving).

## Security

The operator image v1.1.1 is built with Go 1.27.5, which fixes six known vulnerabilities in Go 1.27.4, four of them rated high.

The `bb-runner-network-installer` image still reports those six. It contains upstream Buildbarn's runner installer, which is built with Go 1.27.4. Only pools that set it in `spec.images.runnerInstaller` use it.

## Upgrading from 1.0.1

1. Apply the CRD of this release, and wait for it:

   ```bash
   kubectl apply --server-side -f \
     https://raw.githubusercontent.com/Hermetiq/hermetiq-k8s/bb-worker-operator-v1.1.0/charts/bb-worker-operator/crds/bb.hermetiq.com_rbeworkers.yaml
   kubectl wait --for=condition=Established crd/rbeworkers.bb.hermetiq.com --timeout=60s
   ```

   An older CRD silently drops the new fields from your `RbeWorker`s.

2. Upgrade the chart with your values file:

   ```bash
   helm upgrade bb-worker-operator oci://ghcr.io/hermetiq/bb-worker-operator \
     --namespace hermetiq --version 1.1.0 --skip-crds \
     --values bb-worker-operator-values.yaml
   ```

Existing pools keep running. Their generated autoscaling triggers change as described above.

## Verify

The chart is signed with cosign. See [Chart and image integrity](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.1.0/docs/image-integrity.md#helm-charts). The operator image is signed with the repository's image key; see [Container images](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.1.0/docs/image-integrity.md#container-images).
