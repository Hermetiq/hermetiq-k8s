#!/usr/bin/env bash
# Run in a disposable Kind cluster. Host networking lets kubectl reach the
# API server port published by the Docker daemon on the Buildkite agent.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../../operators/bb-worker-operator"
kind_cluster="bb-e2e-${BUILDKITE_JOB_ID:-$$}"

docker run --rm \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v "$(pwd)":/workspace -w /workspace \
  -e KIND_CLUSTER="${kind_cluster}" \
  --network host \
  golang:1.27.5 bash -euc '
    cleanup() {
      if command -v kind >/dev/null 2>&1; then
        kind delete cluster --name "${KIND_CLUSTER}" >/dev/null 2>&1 || true
      fi
      owner="$(stat -c "%u:%g" /workspace)"
      chown -R "${owner}" /workspace/bin /workspace/cover.out 2>/dev/null || true
    }
    trap cleanup EXIT
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends ca-certificates curl gnupg >/dev/null
    # docker CLI — talks to the mounted host daemon (make test-e2e builds + kind-loads the image).
    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc
    echo "deb [signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian bookworm stable" >/etc/apt/sources.list.d/docker.list
    apt-get update -qq && apt-get install -y -qq --no-install-recommends docker-ce-cli docker-buildx-plugin >/dev/null
    # BuildKit: the legacy builder drops cmd/main.go under .dockerignore'\''s
    # "**" then "!**/*.go" pattern, so `make docker-build` failed.
    export DOCKER_BUILDKIT=1
    # kind and kubectl: pinned releases, checked against their published checksums.
    arch="$(go env GOARCH)"
    tools="$(mktemp -d)"
    kind_version=v0.33.0
    curl -fsSL -o "${tools}/kind-linux-${arch}" "https://kind.sigs.k8s.io/dl/${kind_version}/kind-linux-${arch}"
    curl -fsSL -o "${tools}/kind.sha256sum" "https://kind.sigs.k8s.io/dl/${kind_version}/kind-linux-${arch}.sha256sum"
    (cd "${tools}" && sha256sum -c kind.sha256sum)
    install -m 0755 "${tools}/kind-linux-${arch}" /usr/local/bin/kind
    # kubectl: the suite installs cert-manager and drives the cluster with it.
    # Same minor as the node image below.
    kubectl_version=v1.37.2
    curl -fsSL -o "${tools}/kubectl" "https://dl.k8s.io/release/${kubectl_version}/bin/linux/${arch}/kubectl"
    curl -fsSL -o "${tools}/kubectl.sha256" "https://dl.k8s.io/release/${kubectl_version}/bin/linux/${arch}/kubectl.sha256"
    echo "$(cat "${tools}/kubectl.sha256")  ${tools}/kubectl" | sha256sum -c
    install -m 0755 "${tools}/kubectl" /usr/local/bin/kubectl
    # Node image from the kind v0.33.0 release notes, pinned by digest so the
    # cluster and kubectl cannot drift apart. make test-e2e reuses this cluster.
    kind create cluster --name "${KIND_CLUSTER}" \
      --image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
    go mod tidy
    make test-e2e
  '
