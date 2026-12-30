BB Worker Operator 1.2.0 adds manual worker replacement, optional protection for busy pods during scale-down and per-pool sizing for the worker-local CAS.

## Before upgrading

- Apply both CRDs before upgrading the controller. Helm leaves existing CRDs unchanged during upgrades. An older schema can silently drop new fields.
- Check node and volume capacity. The default local CAS index grows from 200 MiB to 1 GiB. The blocks file still defaults to 16 GiB. The Codex, Envoy and Drake examples now request and limit ephemeral storage to 52 GiB per worker.
- Plan for generated configurations to change. Pools with rollout on change enabled can restart together. Allow running actions to finish before upgrading. A persistent cache may start cold after the index resize.

## Upgrade from 1.1.0

Have a cluster administrator update both shared CRDs.

```bash
crds=https://raw.githubusercontent.com/Hermetiq/hermetiq-k8s/bb-worker-operator-v1.2.0/charts/bb-worker-operator/crds
kubectl apply --server-side -f "$crds/bb.hermetiq.com_rbeworkers.yaml" \
  -f "$crds/bb.hermetiq.com_rbeworkerreplacements.yaml"
kubectl wait --for=condition=Established --timeout=60s \
  crd/rbeworkers.bb.hermetiq.com crd/rbeworkerreplacements.bb.hermetiq.com
```

Remove old operator image overrides to use the packaged v1.2.0 digest. Adjust the namespace and values file for your installation.

```bash
helm upgrade bb-worker-operator oci://ghcr.io/hermetiq/bb-worker-operator \
  --namespace hermetiq --version 1.2.0 --skip-crds \
  --values bb-worker-operator-values.yaml
kubectl -n hermetiq rollout status deployment/bb-worker-operator --timeout=120s
kubectl -n hermetiq get rbeworkers
```

## Configure worker pools

- [Manual replacement](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.2.0/charts/bb-worker-operator/README.md#drain-and-replace-a-worker) drains and replaces one pod on request. Setting `scaleDownProtection.schedulerAddress` enables requests and grants pod eviction permission in the operator's RBAC scope. Restrict request creation to trusted callers.
- [Scale-down protection](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.2.0/charts/bb-worker-operator/README.md#protect-busy-pods-during-scale-down) prefers idle pods for removal and gives KEDA a replica floor based on busy pods. Enable it on the operator and each participating pool.
- [Generated configuration](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.2.0/charts/bb-worker-operator/README.md#configuration-modes) accepts `spec.config.generated.casCache` to tune the index, lookup and insertion attempts, and block storage.

See [Chart and image integrity](https://github.com/Hermetiq/hermetiq-k8s/blob/bb-worker-operator-v1.2.0/docs/image-integrity.md) to verify the chart and controller image.
