#!/usr/bin/env bash
# Print the upstream bb-runner-installer that Dockerfile.runner-installer pins,
# followed by its tag: "<repository>:<tag>@sha256:<digest> <tag>". Fails unless
# the pin names both a tag and a digest, so a release can neither float with a
# moving tag nor publish an image whose name does not say which bb_runner it holds.
set -euo pipefail

dockerfile="${1:-Dockerfile.runner-installer}"
reference="$(sed -n 's/^ARG UPSTREAM_RUNNER_INSTALLER=//p' "${dockerfile}")"
if [[ ! "${reference}" =~ ^[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+:([A-Za-z0-9_][A-Za-z0-9_.-]{0,127})@sha256:[0-9a-f]{64}$ ]]; then
  echo "${dockerfile} must pin UPSTREAM_RUNNER_INSTALLER as <repository>:<tag>@sha256:<digest>, got: ${reference:-nothing}" >&2
  exit 1
fi
echo "${reference} ${BASH_REMATCH[3]}"
