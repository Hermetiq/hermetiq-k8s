---
name: on-prem-eks-install
description: >
  Guide for installing the Hermetiq, Buildbarn and BB Worker Operator Helm
  charts on Amazon EKS. Use when a user wants to install or test Hermetiq on
  EKS, check that an EKS cluster is ready for it, put the Gateway behind an AWS
  Network Load Balancer, configure Cloudflare Access sign-in, size node
  pools or debug an EKS install. The cluster can be built with eksctl, Terraform,
  CloudFormation, Pulumi or the console. See references/known-gotchas.md for
  failures found in a real from-scratch EKS install.
argument-hint: "[cluster or namespace name], [domain], or an install step to debug"
---

# Hermetiq on Amazon EKS

You are guiding a user through installing the Hermetiq, Buildbarn and BB
Worker Operator charts on an EKS cluster. The source of truth is the
[hermetiq-k8s](https://github.com/Hermetiq/hermetiq-k8s) repository: its
README, `docs/eks.md`, `docs/kgateway.md`, `docs/entra-id.md`, the chart
READMEs and `custom-values/`. Follow those documents; this skill tells you
what to check on EKS and where installs go wrong. The skill ships in the same
repository (`.claude/skills/`), so a checkout of a release tag has the skill
that matches its charts and docs.

Be concrete. Ask for the values you need (cluster name, region, namespace,
domain, identity provider) instead of assuming them, give exact commands, and
read each command's output before moving on. Don't tell the user how to build
their cluster or which infrastructure tool to use: say what must exist and how
to check it. Read `references/known-gotchas.md` before debugging anything.

Never run a destructive command (`helm uninstall`, deleting PVCs, Secrets or
namespaces) without the user's explicit go-ahead, and always name the
resource; never use wildcards.

## 1. Pick the versions and get the docs

If the user is keeping an existing remote cache, follow
[Bring your own remote cache](../../../docs/bring-your-own-remote-cache.md)
for the Hermetiq install and verification. Skip the Buildbarn, worker
operator, worker pool and KEDA steps below.

Use the released OCI charts at `oci://ghcr.io/hermetiq/` and the chart bundle
in the README's "Supported chart bundle" table. For the full stack, use the
three versions together. Clone hermetiq-k8s at the Hermetiq chart's release tag
from that table (`hermetiq-v<version>`) so the docs and `custom-values/`
match the charts. Check the shared service versions against the install
commands. For existing clusters, compare `helm list -A` and the EKS add-ons
with [the tested EKS setup](../../../docs/eks.md#what-the-cluster-needs)
before proposing upgrades.

Copy the starter values into a directory of the user's own, as the README
describes (`cp -R custom-values my-custom-values`), and edit only that copy.

## 2. Check the cluster

Walk through `docs/eks.md`, "What the cluster needs", with the user. Run the
checks rather than asking:

```bash
aws sts get-caller-identity
kubectl config current-context
kubectl auth can-i create deployments -n <namespace>
kubectl version                     # server 1.33 to 1.37 for kgateway 2.5
kubectl get nodes -L node.kubernetes.io/instance-type,topology.kubernetes.io/zone,eks.amazonaws.com/capacityType
kubectl get storageclass            # check the gp3 provisioner and binding mode
kubectl top nodes                   # fails without metrics-server
kubectl -n kube-system get deploy aws-load-balancer-controller
kubectl -n kube-system get ds eks-pod-identity-agent
# NetworkPolicy enforcement, which Grafana's SSO boundary depends on. Expect
# --enable-network-policy=true (VPC CNI, off by default), or another CNI that
# enforces policies. Don't install the Grafana starter without it.
kubectl -n kube-system get ds aws-node -o jsonpath='{.spec.template.spec.containers[?(@.name=="aws-eks-nodeagent")].args}'
kubectl get clusterissuer           # or a TLS Secret the user will provide
kubectl auth can-i '*' '*' --all-namespaces
```

Things to establish before installing:

- **Node pools.** At least three on-demand nodes for the stateful services
  (three Buildbarn storage shards need three nodes; NATS, DragonflyDB and
  VictoriaMetrics also run there). Workers go on separate, tainted nodes,
  ideally Spot with local NVMe. If the user only has Spot capacity or a tight
  vCPU quota, stop and discuss it: storage on Spot can lose several shards at
  once.
- **Zones.** EBS volumes stay in their zone. Note which zones the nodes are in;
  it matters for the load balancer (step 4) and for storage placement.
- **[Size the node pools](../../../docs/eks.md#sizing-node-pools).** Start with
  shared On-Demand services and separate workers. Check each Pod's combined
  container requests against allocatable CPU, memory and local disk after
  DaemonSets. Show steady and peak totals by capacity type. Count shared
  worker pools once and verify the combined KEDA limits fit at peak.
- **AWS access.** Check private API connectivity from the actual install
  network, then Kubernetes authorization. Check regional vCPU headroom and
  the role for each required Pod Identity association, including EBS CSI.
  Distinguish a missing resource from a denied lookup. Report confirmed
  blockers together with the exact action and resource for each.
- **PostgreSQL.** Verify the dedicated database owner, TLS, `pg_partman`
  and the password Secret before bootstrap. Confirm the partition interval
  and retention in the final values. Follow [PostgreSQL on RDS](../../../docs/eks.md#postgresql-on-rds).
- **Identity provider.** For [Cloudflare Access](../../../charts/hermetiq/README.md#cloudflare-access),
  use the Cloudflare values overlay. Check callbacks, issuer, signing keys,
  refresh tokens and admin grants. For Entra or Okta use the respective
  provider guide. Choose Bazel credentials separately.
- **DNS.** Who can create records for the chosen domain, and whether they want
  fixed IPs (Elastic IPs) or an alias to the load balancer's hostname.

## 3. Values for EKS

Apply the list in `docs/eks.md`, "Values for EKS", to the copied values:

- `gp3` (or the user's class) everywhere the starters say `premium-rwo`: NATS,
  each Buildbarn store, and the commented vmstorage and vmselect lines in
  `victoriametrics-values.yaml`.
- Remove `gcpWorkloadIdentity` from `hermetiq-values.yaml`.
- Derive `publisher.trustedCalCidrs` from the worker Pod subnets in the VPC
  CNI configuration. Verify actual worker Pod IPs after deployment. Node
  names and individual Pod IPs alone don't establish the trusted ranges.

- `license.contactEmail`, `postgres.host`, `hosts.domainBase` in both charts,
  and the identity settings for the chosen provider (for Entra, fill the
  `*-entra.yaml` overlays).
- For S3 progress logs: a Pod Identity association for the `bep-nats`
  ServiceAccount and `artifactStorage.s3.region`.
- Add `buildbarn-values-ha.yaml` for storage replication and scheduler
  handover unless the user explicitly doesn't want them.
- If the namespace isn't `hermetiq`, change every `.hermetiq.svc` address in
  the copied values, worker manifests and `project-settings.json` to it; a
  leftover one still renders and sends data to another installation.

The worker operator supports manual replacement whenever
`scaleDownProtection.schedulerAddress` is configured, even without KEDA
protection. For chart 1.2.0, check both shared CRDs (`RbeWorker` and
`RbeWorkerReplacement`) before upgrading the controller. A cluster
administrator applies both from the release tag. Older schemas can silently
drop new fields even when the controller supports them.
Check worker storage for the new 1 GiB local CAS index. For an unreleased
build, supply the test image repository, tag and matching digest.
Check operator access to BuildQueueState (TCP 8984), its TLS Secret if
needed and the scope of its pod eviction permission. With RBE Ops, fleet
reads and an API token enabled, the Hermetiq chart grants the existing API
ServiceAccount access to replacement requests in `bootstrap.projectNamespace`
(release namespace by default). Confirm the project's saved namespace and
review other workloads using that account. Set `rbe.workerReplacement.enabled: false`
to omit this grant. For API-only access, configure the EKS Pod Identity association or IRSA trust
for `<release>-rbe-api` before setting `rbe.workerReplacement.dedicatedServiceAccount: true`.
See “Drain and replace a worker” in the Hermetiq chart README.

Then look for leftover placeholders across every values file you will pass:

```bash
grep -nE '<[A-Za-z-]+>|example\.com' *-values*.yaml
grep -rn --include='*.yaml' --include='*.json' '\.hermetiq\.svc' .   # only if the namespace isn't hermetiq
```

## 4. Gateway and load balancer

Follow `docs/kgateway.md` to install the Gateway API CRDs and kgateway at the
versions it names. Before creating the Gateway, add the `GatewayParameters`
from `docs/eks.md`, "The Gateway on a Network Load Balancer". Check with the
user:

- `aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true` if
  the nodes are in fewer zones than the load balancer's subnets.
- The listener idle timeout, so long build streams aren't cut.
- Choose the NLB scheme before creating it. For private access use
  `internal`, private subnets and no Elastic IPs. Check DNS, certificate
  issuance and routing from both workstations and CI. For fixed public
  addresses, match subnet and Elastic IP allocation IDs in order.

Check that every load balancer address answers over TLS:

```bash
kubectl -n <namespace> wait --for=condition=Programmed gateway/hermetiq-gateway --timeout=6m
kubectl -n <namespace> get svc hermetiq-gateway -o jsonpath='{.status.loadBalancer.ingress[0].hostname}'
dig +short A <nlb-hostname>
curl -sS -o /dev/null -w '%{http_code}\n' --resolve dashboard.<domain>:443:<address> https://dashboard.<domain>/
```

Before routes exist, expect `404` after a good TLS handshake. If one
address hangs, check target health in its zone and cross-zone balancing.
Test sign-in in step 7, once the routes exist.

## 5. Shared services

Follow the README's "Provision shared services" and the Hermetiq chart's
"Install prerequisites" in order, with the pinned versions they give: the
VictoriaMetrics stack (includes Grafana), the OpenTelemetry Collector, KEDA,
NATS and DragonflyDB. Create the Secrets the starters reference first
(`oauth2-proxy-client`, `grafana-admin`, `dragonfly-auth`, `postgres-db`, and
for Entra on Buildbarn chart 1.2.0 or 1.2.1 `buildbarn-browser-entra`).

Create Secrets with `kubectl create secret` or a pipe from the user's secret
store, never with client-side `kubectl apply` of a manifest that holds the
values: that writes them in plain text into the
`last-applied-configuration` annotation. Never print secret values.

After each release, check that its Pods are Running and its PVCs Bound before
moving on.

## 6. Hermetiq, the worker operator, Buildbarn and workers

Check the effective `authorization.defaultAccess` after applying identity
overlays. The chart defaults to `viewer`. Only set `builder` if every authenticated
human should have Builder in every project. With `apiKeys.enabled: true`, this
allows personal keys wherever the project permits them. Keep publisher
enforcement enabled. The Builder default needs application images 1.3.1 or later.

Run the Hermetiq chart's pre-flight checks, then install, in this order:

1. Hermetiq, with the identity overlay and `gateway-kgateway.yaml` last.
2. The worker operator: label the namespace for privileged Pods, apply the
   CRDs from the operator's release tag, then the chart.
3. Buildbarn, with the identity overlay, `buildbarn-values-ha.yaml` and
   `gateway-kgateway.yaml` last.
4. The worker pools, from `custom-values/rbeworkers/`, patched with a
   Kustomize overlay onto the worker nodes (node selector and the workers'
   taint toleration) so the starter manifests stay unchanged.

Check node ephemeral storage before applying the worker overlay. The Codex,
Envoy and Drake examples each request 52 GiB per pod. If you override cache
sizes, budget for the CAS blocks, index and full shared file pool plus room
for logs and scratch files. Check any separate CAS volume limit too.

Use `--timeout 15m`: Buildbarn's storage can take several minutes on a first
install, and a Helm timeout alone isn't proof of failure. Check the Pods.

Keep the storage shards off Spot nodes. If the user adds tolerations to get
going, scope them so the storage StatefulSet doesn't get them
(`storage.tolerations` overrides the release-wide `k8sNodeScheduling`), and
record that they are temporary.

For optional worker scale-down protection, follow “Protect busy pods during
scale-down” in `charts/bb-worker-operator/README.md`. Verify the CRD and
operator image support it, the operator can reach BuildQueueState on 8984,
and KEDA's backend scrapes the operator before enabling individual pools.
Check `bb_worker_operator_busy_pods` after opt-in. Keep the worker grace period.

If short build bursts churn frontend read caches, check that the selected
Buildbarn chart exposes `keda.frontend.prometheusTriggers` before using
`custom-values/buildbarn-values-frontend-autoscaling.yaml` after site values.
Verify the namespace, pod and method labels, a scrape interval of at most
30 seconds and all enabled metrics on `frontend-keda`. Tune the example
targets to the workload. See "Frontend autoscaling" in the Buildbarn README.

## 7. Verify

```bash
kubectl -n <namespace> get pods          # all Running and Ready
kubectl -n <namespace> get httproutes,grpcroutes -o wide   # every route Accepted
kubectl -n <namespace> logs deploy/grpc-api -c api | grep 'license:' | tail -2
kubectl -n <namespace> get rbeworkers
kubectl get hpa -A                       # targets show numbers, not <unknown>
```

Repeat step 4 for each enabled UI. Expect a redirect or a local sign-in
form. Check each route's `Accepted` and `ResolvedRefs` conditions. Test the
same hosts without `--resolve` from the intended network. Verify the Metrics
link opens Grafana through its proxy. With Cloudflare, use a fresh session
and check Build History again after the first ID token expires.

Open the project's Quickstart. Where keys are enabled, have a project admin
install and commit the secret-free helper once. An eligible Builder can then
create and copy a personal key once in Step 1. On older dashboards use
**Users**. Keep service account setup for CI on **Users**. Follow
`docs/api-keys.md` for storage and helper version checks. Never ask for a
key or put it in Bazel's environment. Use **Organization setup** for the
configured sign-in alternative.

Follow `docs/bazel-client-settings.md` for Step 2's Python metadata script
and grouped `hermetiq.bazelrc` or existing `.bazelrc`. Check that the Buildbarn
endpoint matches the installed frontend. Reporting alone will not exercise
workers. Run a small build with remote execution configured and check that it
appears in the dashboard, its log streams and an action ran on a worker Pod.
For S3, run the project's connection test and open the build's console
output. For optional cache analysis, verify the compact execution log was
analyzed on the build's Cache tab. A stored console log proves only the
progress-log path.

## 8. When something fails

```bash
kubectl -n <namespace> get events --sort-by=.lastTimestamp | tail -20
kubectl -n <namespace> describe pod <pod>
kubectl -n <namespace> logs <pod> --all-containers --previous
kubectl get nodes                        # Spot nodes disappear when reclaimed
```

Match the symptom against `references/known-gotchas.md` and the
troubleshooting table in `docs/eks.md` before changing anything.

## Reference files

- `references/known-gotchas.md`: failures from a from-scratch EKS install,
  with their exact messages and fixes.
