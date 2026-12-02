#!/usr/bin/env bash
# Destroys Namespace Mac workers by instance ID. With no arguments, lists the
# instances up.sh created so you can pick IDs; it never destroys by label.
#
# Usage: down.sh <instance-id>...
set -euo pipefail
nsc="${NSC:-nsc}"

# Plain `nsc list` output needs a TTY once instances exist, so print JSON.
list() {
  "$nsc" list --label hermetiq.role=bb-mac-worker -o json \
    | jq -r '.[]? | "\(.cluster_id)\t\(.shape.virtual_cpu)x\(.shape.memory_megabytes / 1024)\tcreated \(.created_at)"'
}

if (( $# == 0 )); then
  list
  echo "Pass the instance IDs to destroy." >&2
  exit 1
fi

for id in "$@"; do
  [[ "$id" =~ ^[A-Za-z0-9._-]+$ ]] || { echo "invalid instance ID: $id" >&2; exit 1; }
  "$nsc" ssh "$id" -T -- 'sudo launchctl bootout system/com.hermetiq.bb_worker; sudo launchctl bootout system/com.hermetiq.bb_runner' || true
  "$nsc" destroy "$id" --force
  echo "Destroyed $id"
done
echo "Remaining Mac workers:"
list
