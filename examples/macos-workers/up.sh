#!/usr/bin/env bash
# Starts Namespace macOS instances that join a Buildbarn cluster as
# darwin/arm64 workers. Each instance gets credentials once, at start, from a
# Bazel credential helper; instances are replaced rather than refreshed, so
# DURATION must end before the token does.
#
# Usage: BB_DOMAIN=example.com CREDENTIAL_HELPER=/path/to/helper up.sh [count]
# Env:   BB_DOMAIN          hosts.domainBase: bb.$BB_DOMAIN, workers.$BB_DOMAIN,
#                           browser.$BB_DOMAIN
#        CREDENTIAL_HELPER  helper that returns {"headers": {...}} for
#                           https://bb.$BB_DOMAIN
#        SHAPE (6x14), MACOS (15.x), DURATION (4h; 1h-23h or 1m-1380m),
#        BB_RELEASE (bb-remote-execution tag matching the cluster's workers),
#        NSC (nsc binary)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
count="${1:-1}"
domain="${BB_DOMAIN:?set BB_DOMAIN to hosts.domainBase}"
helper="${CREDENTIAL_HELPER:?set CREDENTIAL_HELPER to a Bazel credential helper}"
shape="${SHAPE:-6x14}"
macos="${MACOS:-15.x}"
duration="${DURATION:-4h}"
release="${BB_RELEASE:-20261113T075319Z-f22e022}"
nsc="${NSC:-nsc}"

die() { echo "$*" >&2; exit 1; }

if [[ "$duration" =~ ^([0-9]+)h$ ]]; then
  minutes=$(( 10#${BASH_REMATCH[1]} * 60 ))
elif [[ "$duration" =~ ^([0-9]+)m$ ]]; then
  minutes=$(( 10#${BASH_REMATCH[1]} ))
else
  die "DURATION must be like 30m or 4h"
fi
(( minutes >= 1 && minutes <= 23 * 60 )) || die "DURATION must be 1m-23h"
[[ "$count" =~ ^[1-9][0-9]*$ ]] || die "count must be a positive integer"
[[ "$domain" =~ ^[A-Za-z0-9.-]+$ ]] || die "invalid BB_DOMAIN"
[[ "$release" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid BB_RELEASE"
[[ "$shape" =~ ^[0-9]+x[0-9]+$ ]] || die "invalid SHAPE"
[[ "$macos" =~ ^[0-9]+\.(x|[0-9]+)$ ]] || die "invalid MACOS"

frontend="bb.$domain"
scheduler="workers.$domain"
browser="https://browser.$domain"

creds="$("$helper" get <<<"{\"uri\":\"https://$frontend\"}")"
jq -e '.headers | select(type == "object" and length > 0)' >/dev/null <<<"$creds" \
  || die "credential helper returned no headers"

# For a bearer JWT, make sure it outlives the instance.
jwt="$(jq -r '[.headers[][] | select(startswith("Bearer "))][0] // "" | sub("^Bearer "; "")' <<<"$creds")"
if [[ "$jwt" == *.*.* ]]; then
  exp="$(jq -Rr 'split(".")[1] | gsub("-"; "+") | gsub("_"; "/") | . + ("=" * ((4 - (length % 4)) % 4)) | @base64d | fromjson | .exp // 0' <<<"$jwt")"
  (( exp - $(date +%s) > minutes * 60 + 600 )) || die "token expires before the instance would; shorten DURATION"
else
  echo "warning: credentials are not a bearer JWT; can't check their expiry against DURATION" >&2
fi

cidfile=""
trap 'rm -f "$cidfile"' EXIT

for _ in $(seq "$count"); do
  cidfile="$(mktemp)"
  "$nsc" create \
    --machine_type "macos/arm64:$shape" \
    --selectors "macos.version=$macos" \
    --duration "$duration" \
    --label hermetiq.role=bb-mac-worker \
    --purpose "Buildbarn darwin worker for $domain" \
    --cidfile "$cidfile"
  id="$(cat "$cidfile")"
  rm -f "$cidfile"
  [[ "$id" =~ ^[A-Za-z0-9._-]+$ ]] || die "unexpected instance ID from nsc"
  # Printed first so a failure below doesn't leave a billable Mac unnamed.
  echo "Created $id; if setup fails, remove it with: down.sh $id"

  tar -C "$here" -cf - bb_worker.jsonnet bb_runner.jsonnet run.sh install.sh \
    | "$nsc" ssh "$id" -T -- 'rm -rf ~/bb-install && mkdir -p ~/bb-install && tar -xf - -C ~/bb-install'
  # Credentials go over stdin so they never appear in a command line.
  args=("$release" "$id" "$frontend" "$scheduler" "$browser")
  printf '%s' "$creds" \
    | "$nsc" ssh "$id" -T -- "sudo bash ~/bb-install/install.sh $(printf '%q ' "${args[@]}")"
  echo "Started worker on $id"
done
