#!/usr/bin/env bash
# Run the pinned gcloud CLI with only the WIF credentials and their token source.
set -euo pipefail

image="google/cloud-sdk:slim@sha256:3a4f4f351ebe7f7449c9238286b2fd3ca6707da93e1085bcb4d60cd949302f1b"
creds="${GOOGLE_APPLICATION_CREDENTIALS:?missing WIF credentials}"
token_file="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["credential_source"]["file"])' "${creds}")"
if [[ ! -f "${token_file}" ]]; then
  echo "missing WIF token file" >&2
  exit 1
fi
exec docker run --rm --pull always \
  -v "${creds}:${creds}:ro" -v "${token_file}:${token_file}:ro" \
  -e GOOGLE_APPLICATION_CREDENTIALS="${creds}" \
  -e CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE="${creds}" \
  "${image}" gcloud auth print-access-token
