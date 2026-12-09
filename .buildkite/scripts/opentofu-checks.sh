#!/usr/bin/env bash
# OpenTofu checks for iac/gcp-analytics: init, fmt, validate, tofu test, the
# contract bundle's file hashes and the wait scripts' tests. Every test is plan-only with a mock provider, so no
# credentials are needed. Runs inside debian:bookworm-slim (docker plugin).
set -euo pipefail

if ! command -v curl >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then
  apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates python3 >/dev/null
fi

# OpenTofu is pinned by version and SHA-256 rather than installed from a
# package repository.
version=1.13.11
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64)
    platform=linux_amd64
    sha256=a1a6709a90d0e83a8ad8108df9a1aeec7e9d33127670e5a4ccbe244125a79e44
    ;;
  Darwin-arm64)
    platform=darwin_arm64
    sha256=c8ee182ccaef2385133724d5267143aa209908f959abfa90be327348f21d9c4e
    ;;
  Darwin-x86_64)
    platform=darwin_amd64
    sha256=d0710fc9792e7a5ff5b4d5e04a60c509c0bcb36cb85dbcb7c762e63a8c64597b
    ;;
  *) echo 'tofu is pinned for Linux amd64 and macOS arm64/amd64' >&2; exit 1 ;;
esac

cache_root="$(cd "${CACHE_ROOT:-${TMPDIR:-/tmp}}" && pwd)"
cache="${cache_root}/hermetiq-opentofu/${version}/${platform}"
mkdir -p "${cache}"
archive="${cache}/tofu.tar.gz"
if [[ ! -f "${archive}" ]]; then
  download="$(mktemp "${cache}/download.XXXXXX")"
  trap 'rm -f "${download:-}"' EXIT
  curl --fail --silent --show-error --location --retry 3 \
    "https://github.com/opentofu/opentofu/releases/download/v${version}/tofu_${version}_${platform}.tar.gz" \
    --output "${download}"
  mv "${download}" "${archive}"
fi
if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "${archive}")"
else
  actual="$(shasum -a 256 "${archive}")"
fi
if [[ "${actual%% *}" != "${sha256}" ]]; then
  echo "tofu archive checksum mismatch: ${archive}" >&2
  rm -f "${archive}"
  exit 1
fi
tar -xzf "${archive}" -C "${cache}" tofu
tofu="${cache}/tofu"

export TF_PLUGIN_CACHE_DIR="${cache_root}/hermetiq-opentofu/plugins"
mkdir -p "${TF_PLUGIN_CACHE_DIR}"

module=iac/gcp-analytics
echo "+++ :opentofu: ${module}"
"${tofu}" -chdir="${module}" init -backend=false -input=false
"${tofu}" -chdir="${module}" fmt -check -recursive
"${tofu}" -chdir="${module}" validate
"${tofu}" -chdir="${module}" test
python3 .buildkite/scripts/check-olap-bundle.py iac/bundle
sh "${module}/tests/wait_for_bigquery_job_test.sh"
sh "${module}/tests/wait_for_metric_descriptors_test.sh"
