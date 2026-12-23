# Shared by the three operator jobs, all started at the repository root.
operator_repo="us-docker.pkg.dev/hermetiq-cloud/hermetiq-public"
tag="${BUILDKITE_TAG:-}"

prepare_operator() {
  local mode="$1" pin commit="${BUILDKITE_COMMIT:?missing build commit}"
  local refs=("+refs/heads/main:refs/remotes/origin/main")
  if [[ "${BUILDKITE_PULL_REQUEST:-false}" != false ]]; then
    echo "refusing to publish or sign a pull request build" >&2
    exit 1
  fi
  if [[ "${mode}" == main ]]; then
    if [[ "${BUILDKITE_BRANCH:-}" != main || -n "${tag}" || "${BUILDKITE_SOURCE:-}" == schedule ]]; then
      echo "expected an untagged main build" >&2
      exit 1
    fi
  else
    if [[ ! "${tag}" =~ ^bb-worker-operator-image-v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      echo "invalid operator image release tag" >&2
      exit 1
    fi
    version="${tag#bb-worker-operator-image-}"
    refs+=("+refs/tags/${tag}:refs/tags/${tag}")
  fi

  if [[ "$(git rev-parse --verify 'HEAD^{commit}')" != "${commit}" ]]; then
    echo "checkout and build commit do not match" >&2
    exit 1
  fi
  git fetch -q --no-tags origin "${refs[@]}"
  if [[ -n "${tag}" && "$(git rev-parse --verify "refs/tags/${tag}^{commit}")" != "${commit}" ]]; then
    echo "origin tag and build commit do not match" >&2
    exit 1
  fi
  if ! git merge-base --is-ancestor "${commit}" refs/remotes/origin/main; then
    echo "build commit is not reachable from origin/main" >&2
    exit 1
  fi

  # Use only committed operator files, even on an agent with a reused checkout.
  tmpdir="$(mktemp -d)"
  trap 'rm -rf "${tmpdir}"' EXIT
  context="${tmpdir}/operator"
  export DOCKER_CONFIG="${tmpdir}/docker"
  mkdir -m 700 "${context}" "${DOCKER_CONFIG}"
  git archive "${commit}:operators/bb-worker-operator" | tar -x -C "${context}"
  if [[ -n "${tag}" ]]; then
    pin="$(bash "${context}/hack/runner-installer-upstream.sh" "${context}/Dockerfile.runner-installer")"
    upstream="${pin% *}"
    installer_tag="${version}-${pin#* }"
  fi
}

login_publisher() {
  local registry="${OPERATOR_PRIVATE_REGISTRY:?missing private registry}" token host
  if [[ ! "${registry}" =~ ^[a-z0-9-]+-docker\.pkg\.dev/[a-z0-9-]+/[a-z0-9._-]+$ || "${registry}" == "${operator_repo}" ]]; then
    echo "invalid private registry" >&2
    exit 1
  fi
  local hosts=("${registry%%/*}")
  if [[ -n "${tag}" ]]; then
    hosts+=("${operator_repo%%/*}")
  fi
  if [[ -d "${HOME:-}/.docker/buildx" ]]; then
    ln -s "${HOME}/.docker/buildx" "${DOCKER_CONFIG}/buildx"
  fi
  token="$(bash .buildkite/scripts/operator/gcloud-access-token.sh)"
  for host in "${hosts[@]}"; do
    printf '%s' "${token}" | docker login -u oauth2accesstoken --password-stdin "https://${host}"
  done
}

build_operator() {
  local image_tag="$1"
  shift
  docker buildx build --pull --platform linux/amd64 --push \
    --label "org.opencontainers.image.source=https://github.com/Hermetiq/hermetiq-k8s" \
    --label "org.opencontainers.image.revision=${BUILDKITE_COMMIT}" \
    -t "${OPERATOR_PRIVATE_REGISTRY}/bb-worker-operator:${image_tag}" "$@" \
    -f "${context}/Dockerfile" "${context}"
}

inspect_digest() {
  docker buildx imagetools inspect "$1" | sed -n 's/^Digest:[[:space:]]*//p' | head -n 1
}
