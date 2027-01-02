# Install on Amazon EKS

Follow the [installation guide](../README.md#installation) with the EKS
networking, identity and storage settings below. Use the
[supported chart bundle](../README.md#supported-chart-bundle) and the starter
values from the same release.

## Contents

- [What the cluster needs](#what-the-cluster-needs)
- [Values for EKS](#values-for-eks)
- [The Gateway on a Network Load Balancer](#the-gateway-on-a-network-load-balancer)
- [PostgreSQL on RDS](#postgresql-on-rds)
- [Progress logs in S3](#progress-logs-in-s3)
- [Storage placement and high availability](#storage-placement-and-high-availability)
  - [Sizing node pools](#sizing-node-pools)
- [Troubleshooting](#troubleshooting)

## What the cluster needs

Check access from the workstation or CI runner that will run Helm. Compare
`aws sts get-caller-identity` with the expected account and role, then run
`kubectl config current-context`, `kubectl get nodes` and
`kubectl auth can-i create deployments -n hermetiq` for your namespace.
With a [private EKS endpoint](https://docs.aws.amazon.com/eks/latest/userguide/cluster-endpoint.html),
check DNS and TCP 443 from that network through the cluster security group.
If the API answers but denies access, check the EKS access entry and its
policy or Kubernetes RBAC. Check cluster-scoped permissions separately if
you install CRDs or controllers.

<details>
<summary>Versions tested with EKS 1.37</summary>

| Component | Tested versions |
|---|---|
| Gateway | Gateway API v1.7.1 (standard), kgateway and kgateway-crds v2.5.3 |
| Controller charts | AWS Load Balancer Controller 3.8.0, cert-manager v1.22.0, metrics-server 3.14.0, Cluster Autoscaler 9.61.0 (application v1.37.0) |
| EKS-managed networking | VPC CNI `v1.23.3-eksbuild.2`, CoreDNS `v1.14.7-eksbuild.42`, kube-proxy `v1.37.0-eksbuild.45` |
| EKS-managed storage and identity | EBS CSI `v1.70.0-eksbuild.1`, Pod Identity Agent `v1.4.1-eksbuild.3` |

Match the Cluster Autoscaler application's minor version to Kubernetes.
Check compatible add-on builds for your region and Kubernetes version
with `aws eks describe-addon-versions`.

</details>

| Need | Why | Check |
|---|---|---|
| Kubernetes 1.33 to 1.37 | kgateway 2.5 supports these versions ([version matrix](https://kgateway.dev/docs/envoy/latest/reference/versions/)) | `kubectl version` |
| On-Demand nodes for services | Buildbarn's three storage shards need three eligible nodes. See [Sizing node pools](#sizing-node-pools) for shared and dedicated pools | `kubectl get nodes` |
| Separate nodes for build workers, tainted so nothing else lands there | Workers are large and bursty. Spot instances with local NVMe suit them; see [RBE worker pools](../custom-values/rbeworkers/README.md) | `kubectl describe node <worker-node>` |
| The EBS CSI driver and a `gp3` StorageClass | Name the class explicitly on each claim. Check the provisioner and use `WaitForFirstConsumer` for zonal placement | `kubectl get storageclass` |
| metrics-server | EKS does not install it. Without it the HorizontalPodAutoscalers for the publisher and the OpenTelemetry Collector can't read CPU or memory | `kubectl top nodes` |
| The AWS Load Balancer Controller | It creates the internal or internet-facing Network Load Balancer (NLB) for the Gateway | `kubectl -n kube-system get deploy aws-load-balancer-controller` |
| NetworkPolicy enforcement | Grafana trusts its identity header from any Pod that can reach it; the starter's NetworkPolicy is what limits that to Hermetiq's Grafana proxy ([Grafana prerequisite](../charts/hermetiq/README.md#grafana-sso)). The VPC CNI ships with enforcement off: turn it on with the `vpc-cni` add-on setting `enableNetworkPolicy: "true"` ([AWS guide](https://docs.aws.amazon.com/eks/latest/userguide/cni-network-policy-configure.html)), or use another CNI that enforces policies | `kubectl -n kube-system get ds aws-node -o jsonpath='{.spec.template.spec.containers[?(@.name=="aws-eks-nodeagent")].args}'` shows `--enable-network-policy=true` |
| cert-manager with an issuer, or a TLS Secret you provide | The Gateway listener terminates TLS with a wildcard certificate for your domain | `kubectl get clusterissuer` |
| EKS Pod Identity (or IRSA) | Gives the Hermetiq Pods access to S3 without stored keys | `kubectl -n kube-system get ds eks-pod-identity-agent` |
| PostgreSQL 16 or newer with `pg_partman` | See [PostgreSQL on RDS](#postgresql-on-rds) | |
| Optional: an S3 bucket for progress logs | See [Progress logs in S3](#progress-logs-in-s3) | |

Before creating node groups, check regional **On-Demand and Spot vCPU
quotas** separately against current use and planned scaling limits. Include
room for rolling replacements. If a quota lookup is denied, its value is unknown.

For [EKS Pod Identity](https://docs.aws.amazon.com/eks/latest/userguide/pod-id-association.html),
check the agent and each association's namespace, ServiceAccount and role
with `aws eks list-pod-identity-associations --cluster-name "$CLUSTER"`
and `aws eks describe-pod-identity-association`. Include the VPC CNI, EBS CSI,
load balancer controller and any DNS, autoscaling or S3 clients using Pod
Identity. The principal creating each association needs `iam:PassRole` on that
role. A successful `iam:GetRole` check only confirms read access.

## Values for EKS

Start from the starter values as the installation guide describes, then:

- **Storage classes.** Replace `premium-rwo`, the GKE class, with `gp3` in
  `nats-values.yaml` and in each Buildbarn store (`storage.persistence.cas`,
  `ac`, `iscc` and `fsac`). In `victoriametrics-values.yaml`, uncomment the
  `storageClassName` lines for vmstorage and for vmselect's cache volume.
- **Workload identity.** Remove the `gcpWorkloadIdentity` block from
  `hermetiq-values.yaml`; it is for GKE. With Pod Identity no chart value is
  needed; see [Workload identity](../charts/hermetiq/README.md#workload-identity).
- **Completed Action Log senders.** Set `publisher.trustedCalCidrs` to the
  worker Pod source CIDRs. Check Pod IPs against the VPC CNI subnet
  configuration, especially with custom networking. Restrict access to
  publisher TCP 50091 to worker Pods with NetworkPolicy.
- **Browser sign-in.** For [Cloudflare Access](../charts/hermetiq/README.md#cloudflare-access),
  use the OIDC values overlay and register each UI's callback. Private
  network access alone grants no Hermetiq project permissions.
- **Gateway policies.** With kgateway, pass `gateway-kgateway.yaml` last on
  both releases, as [the kgateway guide](kgateway.md) says.
- **High availability.** Add `buildbarn-values-ha.yaml`; see
  [Storage placement and high availability](#storage-placement-and-high-availability).

## The Gateway on a Network Load Balancer

Follow [Install Hermetiq and Buildbarn with kgateway](kgateway.md) to install
the controller. Before creating the Gateway, add a `GatewayParameters` that
hands kgateway's Service to the AWS Load Balancer Controller, and reference it
from the Gateway:

```yaml
apiVersion: gateway.kgateway.dev/v1alpha1
kind: GatewayParameters
metadata:
  name: hermetiq-gateway-nlb
  namespace: hermetiq
spec:
  kube:
    service:
      type: LoadBalancer
      loadBalancerClass: service.k8s.aws/nlb
      extraAnnotations:
        service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
        service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
        # Long BEP, Execute and ByteStream streams can be quiet for minutes;
        # the NLB closes idle TCP connections after 350 seconds by default.
        service.beta.kubernetes.io/aws-load-balancer-listener-attributes.TCP-443: tcp.idle_timeout.seconds=3600
        # Needed when the nodes behind it are in fewer zones than the NLB.
        service.beta.kubernetes.io/aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true
        # Optional: fixed addresses for your DNS records. One public subnet
        # and one Elastic IP allocation per zone, in the same order.
        # service.beta.kubernetes.io/aws-load-balancer-subnets: subnet-aaa,subnet-bbb
        # service.beta.kubernetes.io/aws-load-balancer-eip-allocations: eipalloc-aaa,eipalloc-bbb
```

For a **private Gateway**, change the scheme above to `internal`. Use
[private subnets](https://docs.aws.amazon.com/eks/latest/userguide/network-load-balancing.html)
tagged `kubernetes.io/role/internal-elb=1` or name the private subnet IDs
explicitly. Omit the Elastic IP annotation. Allow HTTPS from the intended
VPN, tunnel and CI networks. The EKS API and the application NLB have
separate access controls.

For a wildcard certificate on an internal NLB, cert-manager can use
[Route 53 DNS-01](https://cert-manager.io/docs/configuration/acme/dns01/route53/)
in the public zone. Check the issuer's AWS identity and the Certificate's
`Ready` condition. DNS validation needs no public HTTP listener.

In the Gateway from the kgateway guide, add:

```yaml
spec:
  infrastructure:
    parametersRef:
      group: gateway.kgateway.dev
      kind: GatewayParameters
      name: hermetiq-gateway-nlb
```

Point your DNS at the NLB: an alias or CNAME to its hostname, or A records for
the Elastic IPs if you set them. Check that each of the NLB's addresses answers
before you change DNS:

```bash
kubectl -n hermetiq get svc hermetiq-gateway \
  -o jsonpath='{.status.loadBalancer.ingress[0].hostname}'
curl -sS -o /dev/null -w '%{http_code}\n' \
  --resolve dashboard.example.com:443:<address> https://dashboard.example.com/
```

Before the routes exist, a Gateway `404` confirms TLS and HTTP connectivity.
After install, check `Accepted` and `ResolvedRefs` on each HTTPRoute and
GRPCRoute. Test the dashboard, Grafana and Browser hosts separately. Expect
a sign-in redirect or a local sign-in form. For an internal NLB, also check
normal DNS from each client network. A public DNS record can point to an
internal NLB, but clients still need a route to its private addresses.

## PostgreSQL on RDS

Use private subnets, turn off public access and allow TCP 5432 from the
application's security group. Keep TLS enabled. Follow the
[database setup](../charts/hermetiq/README.md#postgresql) before Helm runs
its bootstrap hook. Use a dedicated database owner for `postgres.user`.
Have the database administrator prepare `pg_partman` 5.x in `public` and
verify the owner can create and maintain partitions. The application does
not need ongoing `rds_superuser` access. PostgreSQL 16.13 with `pg_partman`
5.2.4 worked with this arrangement.

Create the password Secret before installing. Review the [partition policy](../charts/hermetiq/README.md#partition-policy)
in the final values. The six-hour interval and 30-day retention seed new
tables. Changing those values later won't repartition existing data.

## Progress logs in S3

Create the bucket with a lifecycle rule that expires objects under
`progress/`, then give the `bep-nats` ServiceAccount in the release namespace
access to it with an EKS Pod Identity association. The permissions and the
Project Settings fields are in
[S3-compatible storage](../charts/hermetiq/README.md#s3-compatible-storage).
Pod Identity does not set a region, so set `artifactStorage.s3.region` in the
Hermetiq values or enter the region in Project Settings.

Use a dedicated artifact bucket. Check both the bucket ARN for listing and
the object ARNs for reads and writes. Run **Test connection** in Project
Settings, then verify a real build's console output. The test also deletes
its probe. With no project prefix, scope `s3:DeleteObject` to
`arn:aws:s3:::<bucket>/progress/v1/<project-id>/connectivity-test-*/0000000000000000-probe-*.pb.gz`.
Prepend any configured prefix to `progress/`.

## Storage placement and high availability

By default the Buildbarn chart keeps every cached item on two storage shards
(storage replication) and lets a new scheduler take over running builds during
an upgrade (scheduler handover). Details are in
[Buildbarn storage high availability](buildbarn-storage-high-availability.md)
and [Scheduler handover](scheduler-handover.md).

Replication protects against losing one node, not a whole pool at once. Keep
the storage shards on on-demand nodes: AWS can reclaim several Spot instances
in the same minute, and may not be able to replace them for a while. Each
EBS volume stays in its zone, so a shard can only restart on a node in the
zone where its volume was created.

### Sizing node pools

For a full-stack install using the starter values, start with three On-Demand service nodes
and a separate worker pool. Split out stateful workloads as their memory
or disk use grows. These are example [general purpose](https://docs.aws.amazon.com/ec2/latest/instancetypes/gp.html)
and [memory optimized](https://docs.aws.amazon.com/ec2/latest/instancetypes/mo.html)
instances. The optional pools are alternatives to sharing the service nodes.

| Workload | Example capacity | What determines the size |
|---|---|---|
| API, publisher, subscribers, frontends and shared services | 3 × `m7i.4xlarge` On-Demand, each 16 vCPU / 64 GiB | Count a subscriber per stream partition. Include the maximum replicas you expect during a build burst and space for a rolling update. |
| Dedicated Buildbarn storage | One `r7i.xlarge` On-Demand per shard, each 4 vCPU / 32 GiB | Use separate hosts and zonal `gp3` PVCs. For three shards and two copies, 3 TiB of logical cache needs at least 6 TiB of raw capacity plus overhead. |
| Dedicated NATS and VictoriaMetrics storage | 3 × `r7i.xlarge` On-Demand for three replicas of each, if they fit | Spread each set across hosts. Add the JetStream memory budget to vmstorage's peak working set. If the pair leaves little headroom, separate them or choose larger nodes. Size PVCs from measured daily growth, retention and replication. |
| Remote execution | Autoscaled `m6id.8xlarge` Spot, 32 vCPU / 128 GiB with local NVMe | Check that worker scratch space actually uses the NVMe volume. Use equivalent instance types for Spot capacity and keep durable data off instance storage. |

For dedicated pools, use a node selector to place Pods and a `NoSchedule`
taint with matching tolerations to keep unrelated Pods off the nodes.
Check **allocatable** resources with `kubectl describe node <node>` and
subtract DaemonSet requests. A Pod requesting four CPUs won't fit on a
four-vCPU node after system reservations.

For example, the [Envoy worker and runner](../custom-values/rbeworkers/README.md#shared-worker-tuning)
request 14 CPU and 55 GiB together. A 32-vCPU, 128-GiB worker node fits
two such Pods if at least 28 CPU, 110 GiB and both Pods' scratch space
remain available. Count every size class sharing a node group when
setting its maximum. KEDA scales Pods and Cluster Autoscaler scales nodes.
Use [measured action CPU and memory](../custom-values/rbeworkers/README.md#cpu-per-action)
to adjust concurrency before adding a high-memory worker group.

If you enable [ClickHouse](../charts/hermetiq/README.md#deploy-clickhouse-with-the-operator),
budget for the server and Keeper separately. For instance, place a server
requesting 4 CPU and 16 GiB on a larger service node with that much free
capacity. Check memory and disk growth during a backfill before sizing
for steady traffic.

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| Private host returns DNS `REFUSED` but `curl --resolve` works | A resolver may reject private answers for public names | Compare workstation and VPN DNS with the authoritative answer. Fix the resolver for that zone |
| Dashboard loads but Grafana returns a Gateway `404` | Missing route or wrong listener | Check the Grafana host and parent listener. Route to the Grafana OAuth proxy, never directly to Grafana |
| PVCs stay `Pending` with no StorageClass | No default class | Set `storageClassName: gp3` on the volume (see [Values for EKS](#values-for-eks)). For immutable Buildbarn claims, follow [Recreate the Storage StatefulSet](buildbarn-storage-operations.md#recreate-the-storage-statefulset) |
| HPA events `failed to get cpu utilization` | metrics-server is not installed | Install it, for example as the `metrics-server` EKS add-on |
| One of the NLB's addresses accepts no connections | No healthy target in that address's zone | Enable cross-zone load balancing (see the annotation above) |
| Builds or log streams drop after about six minutes of quiet | NLB idle timeout | Raise `tcp.idle_timeout.seconds` on the 443 listener |
| DragonflyDB crash-loops: `Unknown command line flag 'logtostdout'` | DragonflyDB 2.x removed the flag | Use `--logtostderr=true`, as the starter values now do |
| The license is `invalid` with `FINGERPRINT_SCOPE_MISMATCH` on a trial install | A `hermetiq-license` Secret from another installation is in the namespace | Rename or delete it; see [License identity and state](licensing.md#license-identity-and-state) |
| Storage Pods `Pending`: `didn't match pod anti-affinity rules` | Fewer eligible nodes than storage shards | Add on-demand nodes, or check the storage node selector and tolerations |
