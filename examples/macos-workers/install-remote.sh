#!/usr/bin/env bash
# Installs bb_worker and bb_runner on a Mac reachable over SSH, as a user with
# passwordless sudo. The worker gets its credentials once, from a Bazel
# credential helper, over SSH stdin; replace or reinstall it before they
# expire.
#
# Usage: BB_DOMAIN=example.com BB_INSTANCE_NAME=<instance> \
#          CREDENTIAL_HELPER=/path/to/helper \
#          ./install-remote.sh <ssh-destination> [worker-id]
# Env:   BB_DOMAIN          hosts.domainBase: bb.$BB_DOMAIN, workers.$BB_DOMAIN,
#                           browser.$BB_DOMAIN
#        BB_INSTANCE_NAME   the one instance name (tenant) this Mac serves;
#                           requests under it (<instance>/...) are served too
#        CREDENTIAL_HELPER  helper that returns {"headers": {...}} for
#                           https://bb.$BB_DOMAIN
#        BB_RELEASE         bb-remote-execution tag matching the cluster's workers
#        SSH                ssh command (default: ssh)
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
dest="${1:?usage: install-remote.sh <ssh-destination> [worker-id]}"
worker_id="${2:-${dest##*@}}"
domain="${BB_DOMAIN:?set BB_DOMAIN to hosts.domainBase}"
instance="${BB_INSTANCE_NAME:?set BB_INSTANCE_NAME to the instance name this Mac serves}"
helper="${CREDENTIAL_HELPER:?set CREDENTIAL_HELPER to a Bazel credential helper}"
release="${BB_RELEASE:-20261210T165730Z-ce0f233}"
read -ra ssh_cmd <<<"${SSH:-ssh}"

die() { echo "$*" >&2; exit 1; }
[[ "$worker_id" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid worker ID; pass one as the second argument"
[[ "$domain" =~ ^[A-Za-z0-9.-]+$ ]] || die "invalid BB_DOMAIN"
[[ "$instance" =~ ^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$ ]] || die "invalid BB_INSTANCE_NAME"
[[ "$release" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid BB_RELEASE"

frontend="bb.$domain"
creds="$("$helper" get <<<"{\"uri\":\"https://$frontend\"}")"
jq -e '.headers | select(type == "object" and length > 0)' >/dev/null <<<"$creds" \
  || die "credential helper returned no headers"

# For a bearer JWT, print remaining lifetime before installing.
jwt="$(jq -r '[.headers[][] | select(startswith("Bearer "))][0] // "" | sub("^Bearer "; "")' <<<"$creds")"
if [[ "$jwt" == *.*.* ]]; then
  exp="$(jq -Rr 'split(".")[1] | gsub("-"; "+") | gsub("_"; "/") | . + ("=" * ((4 - (length % 4)) % 4)) | @base64d | fromjson | .exp // 0' <<<"$jwt" 2>/dev/null || echo 0)"
  if [[ "$exp" =~ ^[0-9]+$ ]] && (( exp > 0 )); then
    echo "Credentials expire in $(( (exp - $(date +%s)) / 60 )) minutes; reinstall or replace the worker before then."
  fi
fi

tar -C "$here" -cf - bb_worker.jsonnet bb_runner.jsonnet run.sh clean.sh install.sh \
  | "${ssh_cmd[@]}" "$dest" 'rm -rf ~/bb-install && mkdir -p ~/bb-install && tar -xf - -C ~/bb-install'
# Credentials go over stdin so they never appear in a command line.
args=("$release" "$worker_id" "$instance" "$frontend" "workers.$domain" "https://browser.$domain")
printf '%s' "$creds" \
  | "${ssh_cmd[@]}" "$dest" "sudo bash ~/bb-install/install.sh $(printf '%q ' "${args[@]}") && rm -rf ~/bb-install"
echo "Installed worker $worker_id on $dest"
