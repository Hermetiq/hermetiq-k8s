#!/usr/bin/env bash
# Rebuild the verified tag. A mutable short-SHA tag is never a release input.
set -euo pipefail
source .buildkite/scripts/operator/common.sh

prepare_operator release
login_publisher

# Read build and index digests from Buildx metadata before copying by digest.
read_digest() {
  local digest
  digest="$(python3 - "$1" "$2" <<'PY'
import json, sys
with open(sys.argv[1]) as f:
    metadata = json.load(f)
if sys.argv[2] == "index":
    descriptor = metadata.get("containerimage.descriptor", {})
    if descriptor.get("mediaType") == "application/vnd.oci.image.index.v1+json":
        print(descriptor.get("digest", ""))
else:
    print(metadata.get("containerimage.digest", ""))
PY
)"
  if [[ ! "${digest}" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    echo "invalid digest in $2 metadata" >&2
    exit 1
  fi
  echo "${digest}"
}

promote() {
  local name="$1" image_tag="$2" digest="$3" key="$4"
  local target="${operator_repo}/${name}:${image_tag}"
  docker buildx imagetools create --prefer-index=false -t "${target}" "${OPERATOR_PRIVATE_REGISTRY}/${name}@${digest}"
  if [[ "$(inspect_digest "${target}")" != "${digest}" ]]; then
    echo "published digest for ${target} differs from the build" >&2
    exit 1
  fi
  buildkite-agent meta-data set "${key}" "${digest}"
}

echo "+++ Build and promote bb-worker-operator:${version}"
build_operator "${version}" --metadata-file "${tmpdir}/operator.json"
digest="$(read_digest "${tmpdir}/operator.json" build)"
promote bb-worker-operator "${version}" "${digest}" operator-release-image-digest

# Each architecture cross-compiles on the build host. Assemble a single OCI
# index from the two build digests, then publish and sign that index.
echo "+++ Build and promote bb-runner-network-installer:${installer_tag}"
installer="${OPERATOR_PRIVATE_REGISTRY}/bb-runner-network-installer"
sources=()
for arch in amd64 arm64; do
  docker buildx build --pull --platform "linux/${arch}" --push \
    --metadata-file "${tmpdir}/${arch}.json" \
    --build-arg UPSTREAM_RUNNER_INSTALLER="${upstream}" \
    --build-arg REVISION="${BUILDKITE_COMMIT}" \
    -t "${installer}:${installer_tag}-${arch}" \
    -f "${context}/Dockerfile.runner-installer" "${context}"
  digest="$(read_digest "${tmpdir}/${arch}.json" build)"
  sources+=("${installer}@${digest}")
done
docker buildx imagetools create --metadata-file "${tmpdir}/index.json" \
  -t "${installer}:${installer_tag}" "${sources[@]}"
digest="$(read_digest "${tmpdir}/index.json" index)"
promote bb-runner-network-installer "${installer_tag}" "${digest}" runner-network-installer-release-image-digest
