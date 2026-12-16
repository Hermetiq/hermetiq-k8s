#!/usr/bin/env bash
set -euo pipefail
apt-get update -qq
apt-get install -y -qq --no-install-recommends ca-certificates curl openssl python3 python3-yaml >/dev/null
curl -fsSL https://download.docker.com/linux/static/stable/x86_64/docker-28.5.1.tgz | tar -xz -C /tmp docker/docker
install -m 0755 /tmp/docker/docker /usr/local/bin/docker
curl -fsSL https://get.helm.sh/helm-v3.16.2-linux-amd64.tar.gz | tar -xz -C /tmp
install -m 0755 /tmp/linux-amd64/helm /usr/local/bin/helm
curl -fsSL https://dl.k8s.io/release/v1.34.8/bin/linux/amd64/kubectl -o /usr/local/bin/kubectl
chmod 0755 /usr/local/bin/kubectl
curl -fsSL https://github.com/google/go-containerregistry/releases/download/v0.21.9/go-containerregistry_Linux_x86_64.tar.gz -o /tmp/crane.tar.gz
echo '5c16d8ddb971cb1d5e6ed8b1e743da8224414eeba2c2762d8f1a61b2f095699e  /tmp/crane.tar.gz' | sha256sum -c -
tar -xzf /tmp/crane.tar.gz -C /usr/local/bin crane
exec bash tests/kgateway/run.sh
