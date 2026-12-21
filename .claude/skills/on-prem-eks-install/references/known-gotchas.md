# Known Gotchas: On-Prem EKS Install

Found while installing Hermetiq 1.2.0, Buildbarn 1.2.0 and BB Worker Operator
1.1.0 from scratch on EKS 1.37 with kgateway, the AWS Load Balancer Controller
and Microsoft Entra ID. Where hermetiq-k8s now documents or fixes one, the
entry says so; the failure mode is kept because older releases still show it.

## 1. Volumes stay Pending: EKS has no default StorageClass

**Symptom:** PVCs `Pending` with no StorageClass; for VictoriaMetrics, the
`vmselect-cachedir-*` claims as well as vmstorage's.

**Fix:** name the class on every volume (`gp3`). vmselect's cache volume is
created by the VictoriaMetrics operator, so it needs
`vmcluster.spec.vmselect.storage.volumeClaimTemplate.spec.storageClassName`.

Then get the claims recreated. Delete only claims that are `Pending`, by name,
and never a `Bound` one:

- **VictoriaMetrics:** the operator applies the new claim template. Delete the
  Pending claims and their Pods so they come back with the class.
- **Buildbarn storage and other Helm-managed StatefulSets:** the claim
  template can't change in place, and the Buildbarn chart refuses the upgrade.
  Deleting a Pod and its claim only brings the old class back. Follow
  `docs/buildbarn-storage-operations.md`, "Recreate the Storage StatefulSet",
  then delete the Pending claims and their Pods.

## 2. HPAs report `failed to get cpu utilization`

**Cause:** EKS does not install metrics-server. **Fix:** install it, for
example as the `metrics-server` EKS add-on. `kubectl top nodes` then works.

## 3. One load balancer address hangs, the other works

**Cause:** the NLB has an address in each of its subnets' zones, but the
Gateway's Pod runs in one zone, and cross-zone load balancing is off by
default. **Fix:** the annotation
`service.beta.kubernetes.io/aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true`
on the Gateway's Service (through kgateway `GatewayParameters`). Test each
address with `curl --resolve`.

## 4. Long builds or log streams drop after about six minutes of quiet

**Cause:** the NLB's TCP idle timeout is 350 seconds. **Fix:**
`service.beta.kubernetes.io/aws-load-balancer-listener-attributes.TCP-443: tcp.idle_timeout.seconds=3600`.

## 5. DragonflyDB crash-loops on `Unknown command line flag 'logtostdout'`

**Cause:** DragonflyDB 2.x removed the flag that older starter values pass.
**Fix:** `--logtostderr=true` (fixed in the hermetiq-k8s starter values for
the DragonflyDB v2.2.1 pin).

## 6. OpenTelemetry Collector warns that `otlphttp` was renamed

Chart 0.185.0 rewrites `otlphttp` to `otlp_http` for now and says it will
stop. Use `otlp_http/<name>` in the exporter and the pipeline.

## 7. Trial install reports `invalid` with `FINGERPRINT_SCOPE_MISMATCH` or `mode=airgap`

**Cause:** a Secret named `hermetiq-license` exists in the namespace, for
example copied from another installation. The API and publisher mount it
whenever it exists, even with no license values set, and a license from
elsewhere is bound to that installation's namespace. **Fix:** rename or
delete the Secret (ask first), remove `validation-cache.json`,
`next-validate-at` and `invalid-since` from `hermetiq-license-state`, and
restart `grpc-api` and `bep-nats-pub`. The log then shows
`state ... -> active (mode=trial ...)`.

## 8. Buildbarn 1.2.0 refuses to render with handover enabled

`scheduler.handover.enabled requires scheduler.handover.coordinator.image.repository and ... tag`:
chart 1.2.0 has no default coordinator image. `buildbarn-values-ha.yaml` sets
the public one; later charts default to it.

## 9. Storage shards lost together; Pods Pending on anti-affinity

**Cause:** storage ran on Spot nodes (for example after tolerations were added
to work around a vCPU quota), and AWS reclaimed several Spot instances in the
same minute, then could not replace them (`UnfulfillableCapacity` in the node
group's scaling activity). Replication keeps two copies of each item, which
covers one lost node, not three. **Fix:** run storage on on-demand nodes, at
least as many as `storage.replicas`. A vCPU quota increase in a new region
may need AWS Support; small increases are often approved faster.

## 10. Placeholders that don't matter, and ones that do

With the Entra overlays, the starter's `issuer.example.com` values and
Buildbarn's `frontend.jwks.issuer`/`audience` are replaced or ignored (the
overlay's `claimsValidationExpression` wins). Check placeholders across every
values file passed to Helm, not only the base file.

## 11. A Helm `--wait` timeout isn't the verdict

`helm upgrade --wait` fails if one Pod isn't Ready in time, for example a
storage shard waiting for a node. The resources are still applied. Read the
Pods and events, fix the cause, then run the same upgrade again.
