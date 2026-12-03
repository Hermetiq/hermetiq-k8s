#!/usr/bin/env bash
# Prints the Gateway API objects that let workers outside the cluster reach the
# scheduler: workers.$BB_DOMAIN -> scheduler:8983, OperationQueue/Synchronize
# only, behind an Envoy Gateway SecurityPolicy that requires a JWT from the
# worker's client and a source address in WORKER_CIDRS. In-cluster pools keep
# dialing scheduler:8983 directly and are not affected.
#
# Usage: ./gateway.sh | kubectl apply -f -
# Env:   RELEASE_NAMESPACE  Kubernetes namespace of the Buildbarn release
#        GATEWAY_NAME       Gateway the chart's routes attach to; its HTTPS
#                           listener must cover workers.$BB_DOMAIN
#        BB_DOMAIN          hosts.domainBase
#        JWT_ISSUER, JWT_AUDIENCE, JWKS_URI
#                           the token issuer the frontend trusts (frontend.jwks)
#        WORKER_SUB         sub claim of the client the workers use
#        WORKER_CIDRS       comma-separated egress ranges of the worker Macs
set -euo pipefail

die() { echo "$*" >&2; exit 1; }
for v in RELEASE_NAMESPACE GATEWAY_NAME BB_DOMAIN JWT_ISSUER JWT_AUDIENCE JWKS_URI WORKER_SUB WORKER_CIDRS; do
  [[ -n "${!v:-}" ]] || die "set $v"
done
[[ "$RELEASE_NAMESPACE$GATEWAY_NAME" =~ ^[a-z0-9-]+$ ]] || die "invalid RELEASE_NAMESPACE or GATEWAY_NAME"
[[ "$BB_DOMAIN" =~ ^[A-Za-z0-9.-]+$ ]] || die "invalid BB_DOMAIN"
for v in JWT_ISSUER JWT_AUDIENCE JWKS_URI WORKER_SUB; do
  [[ "${!v}" =~ ^[A-Za-z0-9:/._@|-]+$ ]] || die "invalid $v"
done
cidrs=""
IFS=, read -ra list <<<"$WORKER_CIDRS"
for c in "${list[@]}"; do
  c="${c//[[:space:]]/}"
  [[ "$c" =~ ^[0-9a-fA-F:.]+/[0-9]+$ ]] || die "invalid CIDR: $c"
  cidrs+="            - $c"$'\n'
done

cat <<YAML
apiVersion: gateway.networking.k8s.io/v1
kind: GRPCRoute
metadata:
  name: workers-bb-cloud-grpc
  namespace: $RELEASE_NAMESPACE
  labels:
    app.kubernetes.io/part-of: buildbarn
    app.kubernetes.io/component: external-workers
spec:
  parentRefs:
    - group: gateway.networking.k8s.io
      kind: Gateway
      name: $GATEWAY_NAME
  hostnames:
    - workers.$BB_DOMAIN
  rules:
    - matches:
        - method:
            type: Exact
            service: buildbarn.remoteworker.OperationQueue
            method: Synchronize
      filters:
        - type: RequestHeaderModifier
          requestHeaderModifier:
            remove:
              - x-forwarded-client-cert
      backendRefs:
        - group: ""
          kind: Service
          name: scheduler
          port: 8983
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: BackendTrafficPolicy
metadata:
  name: workers-bb-cloud-grpc-timeouts
  namespace: $RELEASE_NAMESPACE
  labels:
    app.kubernetes.io/part-of: buildbarn
    app.kubernetes.io/component: external-workers
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: GRPCRoute
      name: workers-bb-cloud-grpc
  # Synchronize long-polls for up to a minute while a worker is idle.
  timeout:
    http:
      connectionIdleTimeout: 1h
      maxStreamDuration: 0s
      requestTimeout: 0s
---
apiVersion: gateway.envoyproxy.io/v1alpha1
kind: SecurityPolicy
metadata:
  name: workers-bb-cloud-grpc-auth
  namespace: $RELEASE_NAMESPACE
  labels:
    app.kubernetes.io/part-of: buildbarn
    app.kubernetes.io/component: external-workers
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: GRPCRoute
      name: workers-bb-cloud-grpc
  jwt:
    providers:
      - name: workers
        issuer: "$JWT_ISSUER"
        audiences:
          - "$JWT_AUDIENCE"
        remoteJWKS:
          uri: "$JWKS_URI"
  authorization:
    defaultAction: Deny
    rules:
      - name: external-workers
        action: Allow
        principal:
          # Envoy Gateway v1.7 accepts sourceCIDRs but leaves it out of the
          # generated RBAC, so this uses clientCIDRs. That is only the TCP peer
          # when the listener trusts no X-Forwarded-For hops (the default) and
          # the gateway Service keeps client addresses
          # (externalTrafficPolicy: Local). Check both; see README.md.
          clientCIDRs:
$cidrs          jwt:
            provider: workers
            claims:
              - name: sub
                values:
                  - "$WORKER_SUB"
YAML
