#!/bin/bash
# Runs on the Mac as root, from up.sh:
#   sudo bash install.sh <release> <instance-id> <frontend-host> <scheduler-host> <browser-url>
# with the credential helper's JSON ({"headers": {...}}) on stdin.
# Installs bb_worker and bb_runner as launchd daemons:
#
# - bb_worker runs as root. The credentials, local CAS and worker config live
#   under /var/bb and are readable by root only. (A Namespace
#   login user has passwordless sudo, so it is no weaker a boundary than root.)
# - bb_runner, and so every action, runs as _bbrunner: no sudo, no access to
#   the credentials or the worker's local CAS. Actions see their inputs
#   read-only through bb_worker's NFSv4 build directory.
set -euo pipefail
die() { echo "$*" >&2; exit 1; }
[[ $# -eq 5 ]] || die "usage: install.sh <release> <instance-id> <frontend-host> <scheduler-host> <browser-url> < helper-output.json"
[[ "$(id -u)" -eq 0 ]] || die "run as root"
release="$1"
instance_id="$2"
frontend_host="$3"
scheduler_host="$4"
browser_url="$5"
[[ "$release" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid release"
[[ "$instance_id" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid instance ID"
[[ "$frontend_host" =~ ^[A-Za-z0-9.-]+$ && "$scheduler_host" =~ ^[A-Za-z0-9.-]+$ ]] || die "invalid host"
[[ "$browser_url" =~ ^https://[A-Za-z0-9.-]+$ ]] || die "invalid browser URL"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root=/var/bb
runner_user=_bbrunner
base="https://github.com/buildbarn/bb-remote-execution/releases/download/$release"

# Digests of the default release (the bb-worker image in Buildbarn chart 1.0.x), so the check doesn't rely only on the
# sha256 file published next to the binaries.
pinned() {
  case "$release/$1" in
    20261113T075319Z-f22e022/bb_worker) echo 5da8e6427c8d4b28b7738eaa443ad48419f3e41f4d47e8f068b4f868523fa930 ;;
    20261113T075319Z-f22e022/bb_runner) echo 2410fef4f51d7bc64ea9c0678af3235e70b2e1ccb5f6b5b3725668f8031dd02e ;;
  esac
}

# Unprivileged account for bb_runner and the actions it runs.
if ! id "$runner_user" >/dev/null 2>&1; then
  uid=420
  while dscl . -list /Users UniqueID | awk -v u="$uid" '$2 == u {f=1} END {exit !f}' \
     || dscl . -list /Groups PrimaryGroupID | awk -v u="$uid" '$2 == u {f=1} END {exit !f}'; do
    uid=$((uid + 1))
  done
  dscl . -create "/Groups/$runner_user" PrimaryGroupID "$uid"
  dscl . -create "/Users/$runner_user" UniqueID "$uid"
  dscl . -create "/Users/$runner_user" PrimaryGroupID "$uid"
  dscl . -create "/Users/$runner_user" UserShell /usr/bin/false
  dscl . -create "/Users/$runner_user" NFSHomeDirectory "$root/home"
  dscl . -create "/Users/$runner_user" RealName "Buildbarn runner"
  dscl . -create "/Users/$runner_user" IsHidden 1
fi

# Stop the worker before the runner, so in-flight actions can finish.
for job in worker runner; do
  label="com.hermetiq.bb_$job"
  launchctl bootout "system/$label" 2>/dev/null || true
  # bootout returns before the process exits; bootstrap fails until it has.
  for _ in $(seq 120); do
    launchctl print "system/$label" >/dev/null 2>&1 || break
    sleep 1
  done
done

# Spotlight indexes the build directory churn and costs a couple of cores.
mdutil -a -i off >/dev/null 2>&1 || true

# /var/bb is traverse-only for other users; only build/, sock/ and bin/ are
# reachable by _bbrunner.
install -d -o root -g wheel -m 0711 "$root"
install -d -o root -g wheel -m 0755 "$root/bin" "$root/build" "$root/log"
install -d -o root -g wheel -m 0700 "$root/worker" "$root/cas" "$root/cas/persistent_state"
install -d -o "$runner_user" -g "$runner_user" -m 0755 "$root/sock"
install -d -o "$runner_user" -g "$runner_user" -m 0700 "$root/home"

(umask 077 && jq -e '.headers | select(type == "object" and length > 0)' > "$root/worker/headers.json") \
  || die "expected credential helper JSON with headers on stdin"
(umask 077 && cat > "$root/worker/env" <<ENV
BB_INSTANCE_ID=$instance_id
BB_FRONTEND_HOST=$frontend_host
BB_SCHEDULER_HOST=$scheduler_host
BB_BROWSER_URL=$browser_url
ENV
)
install -o root -g wheel -m 0600 "$here/bb_worker.jsonnet" "$root/worker/bb_worker.jsonnet"
install -o root -g wheel -m 0644 "$here/bb_runner.jsonnet" "$root/bin/bb_runner.jsonnet"
install -o root -g wheel -m 0755 "$here/run.sh" "$root/bin/run.sh"

curl -fsSL -o "$root/bin/sha256" "$base/sha256"
for b in bb_worker bb_runner; do
  curl -fsSL -o "$root/bin/$b" "$base/$b.darwin_arm64"
  want="$(pinned "$b")"
  published="$(awk -v f="assets/$b.darwin_arm64" '$2 == f {print $1}' "$root/bin/sha256")"
  if [[ -z "$want" ]]; then
    echo "warning: no pinned digest for $release; using the release's sha256 file" >&2
    want="$published"
  fi
  got="$(shasum -a 256 "$root/bin/$b" | awk '{print $1}')"
  if [[ -z "$want" || "$want" != "$got" || "$published" != "$got" ]]; then
    echo "sha256 mismatch for $b: want '$want', published '$published', got '$got'" >&2
    exit 1
  fi
  chown root:wheel "$root/bin/$b"
  chmod 0755 "$root/bin/$b"
done

# Map Bazel's XCODE_VERSION_OVERRIDE values ("16.0.0.16A242d": version padded
# to three parts, then the build) to each installed Xcode, for bb_runner.
shopt -s nullglob
for app in /Applications/Xcode*.app; do
  [[ -d "$app" && ! -L "$app" ]] || continue
  v="$(defaults read "$app/Contents/Info" CFBundleShortVersionString)"
  b="$(defaults read "$app/Contents/version" ProductBuildVersion)"
  IFS=. read -r major minor patch <<<"$v"
  jq -n --arg k "$major.${minor:-0}.${patch:-0}.$b" --arg v "$app/Contents/Developer" '{($k): $v}'
done | jq -s 'add // {}' > "$root/bin/xcode.json"
shopt -u nullglob
chmod 0644 "$root/bin/xcode.json"

# System LaunchDaemons: `launchctl submit` and the user domain aren't
# available from an SSH session. Start the runner before the worker.
for job in runner worker; do
  label="com.hermetiq.bb_$job"
  plist="/Library/LaunchDaemons/$label.plist"
  user=root
  [[ "$job" == runner ]] && user="$runner_user"
  touch "$root/log/$job.log"
  chown "$user" "$root/log/$job.log"
  cat > "$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>UserName</key><string>$user</string>
  <key>ProgramArguments</key>
  <array><string>/bin/bash</string><string>$root/bin/run.sh</string><string>$job</string></array>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardOutPath</key><string>$root/log/$job.log</string>
  <key>StandardErrorPath</key><string>$root/log/$job.log</string>
</dict>
</plist>
PLIST
  chmod 0644 "$plist"
  launchctl bootstrap system "$plist"
done
sleep 5
launchctl list | grep com.hermetiq.bb_ || true
tail -n 20 "$root/log/runner.log" "$root/log/worker.log" || true
