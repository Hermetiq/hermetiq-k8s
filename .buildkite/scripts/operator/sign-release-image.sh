#!/usr/bin/env bash
# Sign the public images produced by a verified operator release: the operator
# and the launcher-enabled runner installer.
set -euo pipefail

source .buildkite/scripts/operator/common.sh

# A failed retry must not leave a stale inventory.
rm -f artifacts/release-images.json artifacts/image-digests.txt
prepare_operator release
kms_key="gcpkms://projects/hermetiq-cloud/locations/us/keyRings/hermetiq-artifact-signing/cryptoKeys/container-images/versions/1"
cosign_version="2.4.3"
cosign_sha256="caaad125acef1cb81d58dcdc454a1e429d09a750d1e9e2b3ed1aed8964454708"

curl -fsSL "https://github.com/sigstore/cosign/releases/download/v${cosign_version}/cosign-linux-amd64" -o "${tmpdir}/cosign"
printf '%s  %s\n' "${cosign_sha256}" "${tmpdir}/cosign" | sha256sum -c -
chmod 700 "${tmpdir}/cosign"

# Google STS rejects stale Buildkite OIDC assertions. Refresh the WIF source
# before registry authentication and each KMS operation on long-running jobs.
refresh_wif_token() {
  local creds_file="${GOOGLE_APPLICATION_CREDENTIALS:?missing WIF credentials}"
  local token_file audience token
  token_file="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("credential_source", {}).get("file", ""))' "${creds_file}")"
  audience="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("audience", ""))' "${creds_file}")"
  if [ -z "${token_file}" ] || [ -z "${audience}" ]; then
    echo "WIF credentials are missing token source or audience" >&2
    return 1
  fi
  token="$(buildkite-agent oidc request-token --audience "${audience}")"
  [ -n "${token}" ] || { echo "empty Buildkite OIDC token" >&2; return 1; }
  printf '%s' "${token}" > "${token_file}"
}

# The agent need not have gcloud installed; the helper runs it from a
# digest-pinned bootstrap image with the WIF credential mounted.
refresh_wif_token
token="$(bash .buildkite/scripts/operator/gcloud-access-token.sh)"
printf '%s' "${token}" | docker login -u oauth2accesstoken --password-stdin "https://${operator_repo%%/*}"

# Each image: name, tag, and the meta-data key release.sh recorded its digest
# under. Check every tag against its recorded digest before signing any, so a
# bad record cannot leave the release half signed.
images=(
  "bb-worker-operator ${version} operator-release-image-digest"
  "bb-runner-network-installer ${installer_tag} runner-network-installer-release-image-digest"
)
verified=()
for entry in "${images[@]}"; do
  read -r service image_tag digest_key <<<"${entry}"
  expected_digest="$(buildkite-agent meta-data get "${digest_key}")"
  if [[ ! "${expected_digest}" =~ ^sha256:[0-9a-f]{64}$ ]]; then
    echo "invalid ${service} digest recorded by the promotion step: ${expected_digest}" >&2
    exit 1
  fi
  tagged="${operator_repo}/${service}:${image_tag}"
  digest="$(inspect_digest "${tagged}")"
  if [ "${digest}" != "${expected_digest}" ]; then
    echo "${tagged} no longer points to the digest recorded by this release" >&2
    exit 1
  fi
  verified+=("${service} ${image_tag} ${digest}")
done

signed=()
for entry in "${verified[@]}"; do
  read -r service image_tag digest <<<"${entry}"
  tagged="${operator_repo}/${service}:${image_tag}"
  ref="${operator_repo}/${service}@${digest}"
  echo "+++ :closed_lock_with_key: verify or sign ${ref}"
  refresh_wif_token
  if "${tmpdir}/cosign" verify --key "${kms_key}" "${ref}" >/dev/null 2>&1; then
    echo "signature already valid; retaining it for the immutable registry"
  else
    # Cosign v2 stores signatures in a digest-derived .sig tag. Artifact
    # Registry immutable tags cannot be replaced: only sign if a registry
    # request proves the tag is absent. Any existing unverifiable signature or
    # registry/authentication error must fail closed.
    signature_tag="sha256-${digest#sha256:}.sig"
    status="$(curl --silent --show-error --output /dev/null --write-out '%{http_code}' \
      --config <(printf 'header = "Authorization: Bearer %s"\n' "${token}") \
      --header 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json' \
      "https://${operator_repo%%/*}/v2/${operator_repo#*/}/${service}/manifests/${signature_tag}")"
    if [ "${status}" != "404" ]; then
      echo "cannot sign ${ref}: existing signature failed verification or registry returned HTTP ${status}" >&2
      exit 1
    fi
    refresh_wif_token
    "${tmpdir}/cosign" sign --yes --key "${kms_key}" "${ref}"
    refresh_wif_token
    "${tmpdir}/cosign" verify --key "${kms_key}" "${ref}" >/dev/null
  fi
  current="$(inspect_digest "${tagged}")"
  if [ "${current}" != "${digest}" ]; then
    echo "tag ${tagged} changed while signing" >&2
    exit 1
  fi
  signed+=("${service} ${operator_repo}/${service} ${image_tag} ${digest}")
done
unset token

# Publish the exact digests verified above, rather than resolving the tags
# again when preparing the Helm chart. Artifact upload is a required release step.
python3 - "${BUILDKITE_COMMIT}" "${tag}" "${signed[@]}" <<'PY'
import json
from pathlib import Path
import sys

commit, source_tag, *signed = sys.argv[1:]
images = []
for entry in signed:
    name, repository, tag, digest = entry.split(" ")
    images.append({
        "name": name,
        "repository": repository,
        "tag": tag,
        "digest": digest,
        "reference": f"{repository}@{digest}",
    })
artifacts = Path("artifacts")
artifacts.mkdir(exist_ok=True)
manifest = {
    "schemaVersion": 1,
    "source": {
        "repository": "https://github.com/Hermetiq/hermetiq-k8s",
        "commit": commit,
        "tag": source_tag,
    },
    "images": images,
}
(artifacts / "release-images.json").write_text(json.dumps(manifest, indent=2) + "\n")
(artifacts / "image-digests.txt").write_text(
    "".join(f"{image['repository']}:{image['tag']}@{image['digest']}\n" for image in images))
PY
buildkite-agent artifact upload artifacts/release-images.json
buildkite-agent artifact upload artifacts/image-digests.txt

references=""
for entry in "${signed[@]}"; do
  read -r _ repository image_tag digest <<<"${entry}"
  echo "+++ :white_check_mark: released and signed ${repository}:${image_tag}"
  references+="- \`${repository}@${digest}\` (public, cosign-signed and verified)
"
done
buildkite-agent annotate --style success --context bb-worker-operator-release \
  "### :rocket: bb-worker-operator release — ${tag}
${references}- [Image digest manifest](artifact://artifacts/release-images.json)
- [Image references](artifact://artifacts/image-digests.txt)" || true
