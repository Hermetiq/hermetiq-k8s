# Install Hermetiq and Buildbarn with kgateway

Use one HTTPS Gateway for both releases. Hermetiq exposes its API, BEP publisher, dashboard and optional services through it. Buildbarn attaches its frontend gRPC and browser routes to the same listener. Each chart owns its routes and policies. The platform operator owns the controller, Gateway, certificate and DNS records.

This walkthrough uses Hermetiq chart **1.2.1**, Buildbarn chart **1.2.2**, kgateway **v2.5.3** and Kubernetes Gateway API **v1.7.1**. Buildbarn chart 1.0.2 accepts the values override but still renders Envoy Gateway policies. Use a Buildbarn package that includes the kgateway templates.

## Install the controller

On a cluster with an existing Gateway API installation, check the installed CRD versions and use a compatible kgateway release. The CRDs are cluster-wide and may be shared by several controllers. On a new cluster, install the standard Gateway API CRDs first. [kgateway version matrix](https://kgateway.dev/docs/envoy/latest/reference/versions/) · [Upstream Helm install guide](https://kgateway.dev/docs/envoy/latest/install/helm/)

```bash
kubectl apply --server-side -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.7.1/standard-install.yaml
kubectl wait --for=condition=Established \
  crd/httproutes.gateway.networking.k8s.io crd/grpcroutes.gateway.networking.k8s.io
```

If the platform already runs kgateway, start with the GatewayClass check. Otherwise install the kgateway CRDs, then its controller:

```bash
helm upgrade --install kgateway-crds oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds \
  --version v2.5.3 --namespace kgateway-system --create-namespace --wait
helm upgrade --install kgateway oci://cr.kgateway.dev/kgateway-dev/charts/kgateway \
  --version v2.5.3 --namespace kgateway-system --wait
kubectl wait --for=condition=Accepted gatewayclass/kgateway --timeout=2m
```

## Create the HTTPS Gateway

On Amazon EKS, first add the `GatewayParameters` from
[The Gateway on a Network Load Balancer](eks.md#the-gateway-on-a-network-load-balancer)
and reference it from the Gateway below.

Create the application namespace as described in the [main installation guide](../README.md#create-the-namespace). Provision a TLS Secret named `gateway-tls` there using your certificate issuer. Its certificate must cover the enabled hosts, such as `*.build.example.com`. A wildcard covers one subdomain level. Put the same domain in both charts' `hosts.domainBase`, the dashboard's OIDC callback and the Buildbarn browser's allowed CORS origin.

Replace the example hostname below. Keeping the Gateway and both releases in `hermetiq` lets the listener accept routes only from that namespace. If using external workers, configure source-IP preservation as described in the [external-worker example](../examples/macos-workers/README.md) before allowing worker traffic.

```yaml
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: hermetiq-gateway
  namespace: hermetiq
spec:
  gatewayClassName: kgateway
  listeners:
    - name: https
      protocol: HTTPS
      port: 443
      hostname: "*.build.example.com"
      tls:
        mode: Terminate
        certificateRefs:
          - name: gateway-tls
      allowedRoutes:
        namespaces:
          from: Same
```

Save this as `gateway.yaml` and apply it. Check the listener's `ResolvedRefs` and `Programmed` conditions and the assigned address:

```bash
kubectl apply -f gateway.yaml
kubectl -n hermetiq wait --for=condition=Programmed gateway/hermetiq-gateway --timeout=5m
kubectl -n hermetiq describe gateway hermetiq-gateway
```

## Select kgateway in both releases

Complete the [application prerequisites](../README.md#installation), including the worker operator before Buildbarn. From your copy of `custom-values/`, pass [gateway-kgateway.yaml](../custom-values/gateway-kgateway.yaml) **last** on both installs and upgrades. It sets `routing.provider: gateway`, `gateway.policies: kgateway` and `gateway.name: hermetiq-gateway`. If you chose another Gateway name, change it once in that file.

```bash
helm upgrade --install hmq oci://ghcr.io/hermetiq/hermetiq \
  --version 1.2.1 -n hermetiq -f hermetiq-values.yaml -f gateway-kgateway.yaml

helm upgrade --install buildbarn oci://ghcr.io/hermetiq/buildbarn \
  --version 1.2.2 -n hermetiq -f buildbarn-values.yaml -f gateway-kgateway.yaml
```

Hermetiq uses `TrafficPolicy` for request timeouts and CORS. Buildbarn also uses `BackendConfigPolicy` for the frontend circuit breakers. The BEP and remote-execution routes need an unlimited request timeout for long streams, and the charts then turn off the 5-minute stream idle timeout too. Downstream HTTP/2 windows and connection buffers belong to a shared kgateway `ListenerPolicy` when high-latency clients need tuning. [Hermetiq policy settings](../charts/hermetiq/README.md#kgateway) · [Buildbarn policy settings](../charts/buildbarn/README.md#kgateway)

## Verify the new address before changing DNS

```bash
kubectl -n hermetiq get httproutes,grpcroutes
kubectl -n hermetiq describe grpcroute frontend-bb-cloud-grpc
kubectl -n hermetiq get trafficpolicies.gateway.kgateway.dev,backendconfigpolicies.gateway.kgateway.dev
kubectl -n hermetiq describe trafficpolicy.gateway.kgateway.dev frontend-bb-cloud-grpc-timeouts
```

Check that each route reports `Accepted=True` and `ResolvedRefs=True` for this Gateway, and each policy reports `Accepted=True` and `Attached=True`. Then test the data plane. Set `GATEWAY_IP` to the load balancer's IP and `DOMAIN` to your application domain. The following commands require curl with HTTP/2 support and a trusted certificate. Add your normal authorization header if the deployment authenticates capability reads.

```bash
DOMAIN=build.example.com
GATEWAY_IP=$(kubectl -n hermetiq get gateway hermetiq-gateway -o jsonpath='{.status.addresses[?(@.type=="IPAddress")].value}')

# One empty protobuf message asks for capabilities on the default instance.
printf '\000\000\000\000\000' | curl --http2 --silent --show-error \
  --resolve "bb.$DOMAIN:443:$GATEWAY_IP" -D - -o /dev/null \
  -H 'Content-Type: application/grpc' -H 'TE: trailers' --data-binary @- \
  "https://bb.$DOMAIN/build.bazel.remote.execution.v2.Capabilities/GetCapabilities"

curl --silent --show-error --resolve "browser.$DOMAIN:443:$GATEWAY_IP" \
  -X OPTIONS -H "Origin: https://dashboard.$DOMAIN" \
  -H 'Access-Control-Request-Method: GET' -D - -o /dev/null "https://browser.$DOMAIN/"
```

Expect HTTP/2 and `grpc-status: 0` for the capability read, and `access-control-allow-origin` matching the dashboard for the browser preflight. Sign in and run a dashboard query to exercise gRPC-web through the browser. For a migration, keep the old Gateway serving its routes and policies until these checks pass and the previous DNS TTL has elapsed after cutover. Point only the hostnames you have verified at the new address.
