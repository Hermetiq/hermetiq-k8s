# Install on Amazon EKS

The [installation guide](../README.md#installation) applies to EKS as written.
This page covers what differs on EKS: what the cluster needs before you start,
the values to change, putting the Gateway behind an AWS Network Load Balancer,
and the problems an EKS install runs into. It was verified on EKS 1.37 with
Hermetiq 1.2.0, Buildbarn 1.2.0, BB Worker Operator 1.1.0 and kgateway v2.5.3.

How you build the cluster is up to you: eksctl, Terraform, CloudFormation or
the console all work. The steps below say what must exist, not how to make it.

## Contents

- [What the cluster needs](#what-the-cluster-needs)
- [Values for EKS](#values-for-eks)
- [The Gateway on a Network Load Balancer](#the-gateway-on-a-network-load-balancer)
- [PostgreSQL on RDS](#postgresql-on-rds)
- [Progress logs in S3](#progress-logs-in-s3)
- [Storage placement and high availability](#storage-placement-and-high-availability)
- [Troubleshooting](#troubleshooting)

## What the cluster needs

| Need | Why | Check |
|---|---|---|
| Kubernetes 1.33 to 1.37 | kgateway 2.5 supports these versions ([version matrix](https://kgateway.dev/docs/envoy/latest/reference/versions/)) | `kubectl version` |
| On-demand nodes for the stateful services, at least three | Buildbarn's three storage shards each need their own node; NATS, DragonflyDB and VictoriaMetrics also live here. Three 16-vCPU, 64 GiB nodes hold the starter values | `kubectl get nodes` |
| Separate nodes for build workers, tainted so nothing else lands there | Workers are large and bursty. Spot instances with local NVMe suit them; see [RBE worker pools](../custom-values/rbeworkers/README.md) | `kubectl describe node <worker-node>` |
| The EBS CSI driver and a `gp3` StorageClass | EKS has **no default StorageClass**, so every volume in the starter values must name one | `kubectl get storageclass` |
| metrics-server | EKS does not install it. Without it the HorizontalPodAutoscalers for the publisher and the OpenTelemetry Collector can't read CPU or memory | `kubectl top nodes` |
| The AWS Load Balancer Controller | It builds the Network Load Balancer in front of the Gateway, with IP targets and fixed Elastic IPs. The controller built into Kubernetes makes a Classic Load Balancer by default | `kubectl -n kube-system get deploy aws-load-balancer-controller` |
| NetworkPolicy enforcement | Grafana trusts its identity header from any Pod that can reach it; the starter's NetworkPolicy is what limits that to Hermetiq's Grafana proxy ([Grafana prerequisite](../charts/hermetiq/README.md#grafana-sso)). The VPC CNI ships with enforcement off: turn it on with the `vpc-cni` add-on setting `enableNetworkPolicy: "true"` ([AWS guide](https://docs.aws.amazon.com/eks/latest/userguide/cni-network-policy-configure.html)), or use another CNI that enforces policies | `kubectl -n kube-system get ds aws-node -o jsonpath='{.spec.template.spec.containers[?(@.name=="aws-eks-nodeagent")].args}'` shows `--enable-network-policy=true` |
| cert-manager with an issuer, or a TLS Secret you provide | The Gateway listener terminates TLS with a wildcard certificate for your domain | `kubectl get clusterissuer` |
| EKS Pod Identity (or IRSA) | Gives the Hermetiq Pods access to S3 without stored keys | `kubectl -n kube-system get ds eks-pod-identity-agent` |
| PostgreSQL 16 or newer with `pg_partman` | See [PostgreSQL on RDS](#postgresql-on-rds) | |
| Optional: an S3 bucket for progress logs | See [Progress logs in S3](#progress-logs-in-s3) | |

## Values for EKS

Start from the starter values as the installation guide describes, then:

- **Storage classes.** Replace `premium-rwo`, the GKE class, with `gp3` in
  `nats-values.yaml` and in each Buildbarn store (`storage.persistence.cas`,
  `ac`, `iscc` and `fsac`). In `victoriametrics-values.yaml`, uncomment the
  `storageClassName` lines for vmstorage and for vmselect's cache volume.
- **Workload identity.** Remove the `gcpWorkloadIdentity` block from
  `hermetiq-values.yaml`; it is for GKE. With Pod Identity no chart value is
  needed; see [Workload identity](../charts/hermetiq/README.md#workload-identity).
- **Completed Action Log senders.** The VPC CNI gives Pods addresses in the
  nodes' subnets, so set `publisher.trustedCalCidrs` to the CIDR that covers
  the subnets your worker nodes run in.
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

Before Hermetiq is installed the Gateway has no routes, so every address
should answer `404`. Once Hermetiq's routes are accepted, each should answer
`302`, a redirect to your identity provider. An address that hangs has no
healthy target in its zone; see [Troubleshooting](#troubleshooting).

## PostgreSQL on RDS

RDS for PostgreSQL 16 includes `pg_partman`, and the Hermetiq bootstrap Job
creates the extension. Creating it needs the `rds_superuser` role, so the
login in `postgres.user` must have it when the chart is first installed.
Allow port 5432 from the cluster's node security group only. RDS's
`rds.force_ssl` parameter works with the chart's default `postgres.sslMode`
of `require`.

## Progress logs in S3

Create the bucket with a lifecycle rule that expires objects under
`progress/`, then give the `bep-nats` ServiceAccount in the release namespace
access to it with an EKS Pod Identity association. The permissions and the
Project Settings fields are in
[S3-compatible storage](../charts/hermetiq/README.md#s3-compatible-storage).
Pod Identity does not set a region, so set `artifactStorage.s3.region` in the
Hermetiq values or enter the region in Project Settings.

## Storage placement and high availability

[`buildbarn-values-ha.yaml`](../custom-values/buildbarn-values-ha.yaml) turns
on storage replication, which keeps every cached item on two storage shards,
and scheduler handover, which lets a new scheduler take over running builds
during an upgrade. Details are in
[Buildbarn storage high availability](buildbarn-storage-high-availability.md)
and [Scheduler handover](scheduler-handover.md).

Replication protects against losing one node, not a whole pool at once. Keep
the storage shards on on-demand nodes: AWS can reclaim several Spot instances
in the same minute, and may not be able to replace them for a while. Each
EBS volume stays in its zone, so a shard can only restart on a node in the
zone where its volume was created.

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| PVCs stay `Pending` with no StorageClass | EKS has no default StorageClass | Set `storageClassName: gp3` on the volume (see [Values for EKS](#values-for-eks)). A StatefulSet's claim templates can't change in place: for Buildbarn storage, follow [Recreate the Storage StatefulSet](buildbarn-storage-operations.md#recreate-the-storage-statefulset) and then delete only the claims still `Pending`, by name; never delete a `Bound` claim |
| HPA events `failed to get cpu utilization` | metrics-server is not installed | Install it, for example as the `metrics-server` EKS add-on |
| One of the NLB's addresses accepts no connections | No healthy target in that address's zone | Enable cross-zone load balancing (see the annotation above) |
| Builds or log streams drop after about six minutes of quiet | NLB idle timeout | Raise `tcp.idle_timeout.seconds` on the 443 listener |
| DragonflyDB crash-loops: `Unknown command line flag 'logtostdout'` | DragonflyDB 2.x removed the flag | Use `--logtostderr=true`, as the starter values now do |
| The license is `invalid` with `FINGERPRINT_SCOPE_MISMATCH` on a trial install | A `hermetiq-license` Secret from another installation is in the namespace | Rename or delete it; see [License identity and state](licensing.md#license-identity-and-state) |
| Storage Pods `Pending`: `didn't match pod anti-affinity rules` | Fewer eligible nodes than storage shards | Add on-demand nodes, or check the storage node selector and tolerations |
