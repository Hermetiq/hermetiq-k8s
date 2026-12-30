#!/usr/bin/env bash
# Run from any directory with Docker, Helm, kubectl, crane, curl with HTTP/2,
# OpenSSL and Python 3 with PyYAML. All Kubernetes calls use this test's cluster.
set -euo pipefail
cd "$(dirname "$0")/../.."
umask 077
work=$(mktemp -d)
export KUBECONFIG="$work/kubeconfig" HELM_PLUGINS="$work/helm-plugins"
mkdir -p "$HELM_PLUGINS" "$work/registry"
export TEST_NAMESPACE=integration TEST_GATEWAY=gateway
forward_pid=''
cleanup() {
  local status=$?
  if ((status != 0)) && [[ -s "$KUBECONFIG" ]]; then
    if [[ -s "$work/forward.log" ]]; then cat "$work/forward.log" >&2; fi
    kubectl get pods -A -o wide || true
    kubectl get events -A --sort-by=.lastTimestamp | tail -30 || true
  fi
  if [[ -n "$forward_pid" ]]; then kill "$forward_pid" 2>/dev/null || true; fi
  if [[ -s "$work/node" ]]; then docker rm -fv "$(cat "$work/node")" >/dev/null; fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
docker run -d --cidfile "$work/node" --privileged --tmpfs /run --tmpfs /var/run \
  -p 127.0.0.1::6443 rancher/k3s:v1.34.8-k3s1@sha256:8f2019c4a443f02fb6aecd4b8e605402535c52be6588ea4b9ee52e1f5851ad72 \
  server --disable=traefik --disable=metrics-server >/dev/null
node=$(cat "$work/node")
address=$(docker port "$node" 6443/tcp)
for ((i=0; i<90; i++)); do
  if docker exec "$node" kubectl get nodes -o name 2>/dev/null | grep -q "^node/"; then break; fi
  sleep 1
done
docker exec "$node" cat /etc/rancher/k3s/k3s.yaml | sed "s/127.0.0.1:6443/$address/" > "$KUBECONFIG"
kubectl wait --for=condition=Ready nodes --all --timeout=120s
arch=$(kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.architecture}')
kubectl apply --server-side -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.4.1/standard-install.yaml
for chart in kgateway-crds kgateway; do
  helm install "$chart" "oci://cr.kgateway.dev/kgateway-dev/charts/$chart" --version v2.4.8 \
    --create-namespace -n kgateway-system --wait --timeout 4m
done
kubectl create namespace "$TEST_NAMESPACE"
kubectl -n "$TEST_NAMESPACE" apply -f - <<GATEWAY
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: $TEST_GATEWAY}
spec:
  gatewayClassName: kgateway
  listeners: [{name: http, protocol: HTTP, port: 80}]
GATEWAY

for chart in buildbarn hermetiq; do
  cp -R "charts/$chart" "$work/$chart"
  # The checks only need Buildbarn's pods. The Hermetiq deployments have no
  # replicas, and their images may not be published yet; publish-chart.sh still
  # resolves and pins them, so a release can't ship without them.
  if [[ "$chart" == buildbarn ]]; then
    DOCKER_CONFIG="$work/registry" python3 .buildkite/scripts/chart-image-digests.py --pin "$work/$chart"
  fi
  helm package "$work/$chart" --destination "$work"
done
values=(-f custom-values/gateway-kgateway.yaml --set "gateway.name=$TEST_GATEWAY")
helm install buildbarn "$work"/buildbarn-*.tgz --namespace "$TEST_NAMESPACE" \
  "${values[@]}" -f tests/kgateway/buildbarn-values.yaml \
  --set-string "k8sNodeScheduling.nodeSelector.kubernetes\\.io/arch=$arch" --wait --timeout 5m
helm install hmq "$work"/hermetiq-*.tgz --namespace "$TEST_NAMESPACE" --no-hooks \
  -f charts/hermetiq/ci-values/ci.yaml "${values[@]}" -f tests/kgateway/hermetiq-values.yaml
kubectl -n "$TEST_NAMESPACE" create configmap dashboard-fixture --from-file=tests/kgateway/dashboard.py
kubectl -n "$TEST_NAMESPACE" apply -f tests/kgateway/dashboard.yaml
kubectl -n "$TEST_NAMESPACE" rollout status deployment/dashboard-fixture --timeout=120s
kubectl -n "$TEST_NAMESPACE" wait --for=condition=Programmed "gateway/$TEST_GATEWAY" --timeout=180s
kubectl -n "$TEST_NAMESPACE" rollout status "deployment/$TEST_GATEWAY" --timeout=3m

kubectl -n "$TEST_NAMESPACE" port-forward "svc/$TEST_GATEWAY" :80 --address=127.0.0.1 > "$work/forward.log" 2>&1 &
forward_pid=$!
for ((i=0; i<30; i++)); do
  port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) .*/\1/p' "$work/forward.log")
  if [[ -n "$port" ]]; then break; fi
  kill -0 "$forward_pid" 2>/dev/null || break
  sleep 1
done
export TEST_GATEWAY_URL="http://127.0.0.1:${port:?Gateway port-forward did not start}"
python3 tests/kgateway/check.py
python3 examples/macos-workers/test_kgateway.py
echo "Packaged kgateway routes, traffic policies and worker authorization passed."
