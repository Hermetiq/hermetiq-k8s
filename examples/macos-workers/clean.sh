#!/bin/bash
# bb_runner (root) runs this each time no action is running (runCommandCleaner
# in bb_runner.jsonnet). It removes what an action can leave behind outside
# its build directory: _bbrunner processes, and _bbrunner's files in the
# directories every user can write to. A failure fails the next action
# instead of letting it run alongside the leftovers.
set -euo pipefail
user=_bbrunner

# kill(-1) as _bbrunner signals all of its processes in one call, so a process
# that forks while being killed doesn't escape.
for _ in $(seq 20); do
  pgrep -qU "$user" || break
  sudo -n -u "$user" /bin/kill -9 -1 2>/dev/null || true
  sleep 0.1
done
if pgrep -qU "$user"; then
  echo "clean.sh: $user processes survived" >&2
  exit 1
fi

# _bbrunner's home is /var/empty. It can write to its per-user temporary
# directories under /private/var/folders and to the directories install.sh
# listed in clean-dirs. Clear the flags an owner can set to block removal,
# then remove each entry it owns, without following symlinks.
dirs=(/private/var/folders)
while IFS= read -r -d '' d; do dirs+=("$d"); done < /var/bb/bin/clean-dirs
owned() { find "${dirs[@]}" -xdev -mindepth 1 -user "$user" -prune -print0 2>/dev/null || true; }
owned | xargs -0 chflags -R nouchg,nouappnd 2>/dev/null || true
owned | xargs -0 rm -rf 2>/dev/null || true
if [[ -n "$(owned | head -c 1)" ]]; then
  echo "clean.sh: could not remove $user files:" >&2
  owned | tr '\0' '\n' >&2
  exit 1
fi
