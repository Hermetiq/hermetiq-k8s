#!/usr/bin/env bash
# Prints the Gateway API objects that let workers outside the cluster reach the
# scheduler: workers.$BB_DOMAIN -> scheduler:8983, OperationQueue/Synchronize
# only, with a JWT from the worker's client and a source address in
# WORKER_CIDRS. In-cluster pools keep dialing scheduler:8983 directly.
#
# Usage: ./gateway.sh | kubectl apply -f -
# Env:   RELEASE_NAMESPACE  Kubernetes namespace of the Buildbarn release
#        GATEWAY_POLICIES   envoyGateway (default) or kgateway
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

case "${GATEWAY_POLICIES:-envoyGateway}" in
envoyGateway)
  cat <<YAML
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
  ;;
kgateway)
  # BackendTLSPolicy uses the JWKS endpoint's DNS name for TLS validation.
  [[ "$JWKS_URI" =~ ^https://([a-z0-9.-]+)(:([0-9]{1,5}))?(/.*)?$ ]] || die "JWKS_URI must be an HTTPS URL with a DNS hostname"
  jwks_host=${BASH_REMATCH[1]}
  jwks_port=$((10#${BASH_REMATCH[3]:-443}))
  ((jwks_port >= 1 && jwks_port <= 65535)) || die "invalid JWKS port"
  cat <<YAML
apiVersion: gateway.kgateway.dev/v1alpha1
kind: Backend
metadata:
  name: workers-jwks
  namespace: $RELEASE_NAMESPACE
spec:
  type: Static
  static:
    hosts:
      - host: "$jwks_host"
        port: $jwks_port
---
apiVersion: gateway.networking.k8s.io/v1
kind: BackendTLSPolicy
metadata:
  name: workers-jwks
  namespace: $RELEASE_NAMESPACE
spec:
  targetRefs:
    - group: gateway.kgateway.dev
      kind: Backend
      name: workers-jwks
  validation:
    hostname: "$jwks_host"
    wellKnownCACertificates: System
---
apiVersion: gateway.kgateway.dev/v1alpha1
kind: GatewayExtension
metadata:
  name: workers-jwt
  namespace: $RELEASE_NAMESPACE
spec:
  jwt:
    validationMode: Strict
    providers:
      - name: workers
        issuer: "$JWT_ISSUER"
        audiences: ["$JWT_AUDIENCE"]
        jwks:
          remote:
            url: "$JWKS_URI"
            backendRef:
              group: gateway.kgateway.dev
              kind: Backend
              name: workers-jwks
            cacheDuration: 300s
            asyncFetch:
              fastListener: true
---
apiVersion: gateway.kgateway.dev/v1alpha1
kind: TrafficPolicy
metadata:
  name: workers-bb-cloud-grpc-access
  namespace: $RELEASE_NAMESPACE
spec:
  targetRefs:
    - group: gateway.networking.k8s.io
      kind: GRPCRoute
      name: workers-bb-cloud-grpc
  jwtAuth:
    extensionRef:
      name: workers-jwt
  rbac:
    action: Allow
    policy:
      matchExpressions:
        - "metadata.filter_metadata['envoy.filters.http.jwt_authn']['payload']['sub'] == '$WORKER_SUB'"
  acl:
    defaultAction: deny
    denyResponse:
      headers:
        - name: grpc-status
          value: "7"
    rules:
      - action: allow
        cidrs:
$cidrs  timeouts:
    request: 0s
    streamIdle: 1h
YAML
  ;;
*) die "GATEWAY_POLICIES must be envoyGateway or kgateway" ;;
esac

# Render the route after its authorization resources.
echo '---'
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
YAML
