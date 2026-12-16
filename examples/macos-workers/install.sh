#!/bin/bash
# Runs on the Mac as root (invoked by install-remote.sh):
#   sudo bash install.sh <release> <worker-id> <instance-name-prefix> <frontend-host> <scheduler-host> <browser-url> < helper-output.json
# Installs bb_worker and bb_runner as root launchd daemons under /var/bb;
# bb_runner runs actions as the unprivileged _bbrunner account.
set -euo pipefail
die() { echo "$*" >&2; exit 1; }
[[ $# -eq 6 ]] || die "usage: install.sh <release> <worker-id> <instance-name-prefix> <frontend-host> <scheduler-host> <browser-url> < helper-output.json"
[[ "$(id -u)" -eq 0 ]] || die "run as root"
release="$1"
worker_id="$2"
instance_name_prefix="$3"
frontend_host="$4"
scheduler_host="$5"
browser_url="$6"
[[ "$release" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid release"
[[ "$worker_id" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid worker ID"
[[ "$instance_name_prefix" =~ ^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$ ]] || die "invalid instance name prefix"
[[ "$frontend_host" =~ ^[A-Za-z0-9.-]+$ && "$scheduler_host" =~ ^[A-Za-z0-9.-]+$ ]] || die "invalid host"
[[ "$browser_url" =~ ^https://[A-Za-z0-9.-]+$ ]] || die "invalid browser URL"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root=/var/bb
runner_user=_bbrunner
base="https://github.com/buildbarn/bb-remote-execution/releases/download/$release"

# Pinned digests for the default release (matches the chart worker image).
pinned() {
  case "$release/$1" in
    20261210T165730Z-ce0f233/bb_worker) echo f3e17520211f91fdd571568d572149d0952ac9b15dc3dfd0387b156bda77b1d4 ;;
    20261210T165730Z-ce0f233/bb_runner) echo ebda07575c4f3b4597b6720c3de53f17cacd02a5e0007f7794f7fdb6dd989845 ;;
  esac
}

# Unprivileged account for the actions bb_runner runs.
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
  dscl . -create "/Users/$runner_user" RealName "Buildbarn runner"
  dscl . -create "/Users/$runner_user" IsHidden 1
fi
# No writable home: actions keep nothing there between runs.
dscl . -create "/Users/$runner_user" NFSHomeDirectory /var/empty
# Every boundary below assumes _bbrunner has no privileges, including on an
# image that grants sudo broadly or a Mac where _bbrunner already existed.
[[ "$(id -u "$runner_user")" -ne 0 ]] || die "$runner_user has UID 0"
for group in admin wheel staff; do
  if dseditgroup -o checkmember -m "$runner_user" "$group" >/dev/null 2>&1; then
    die "$runner_user is a member of $group"
  fi
done
sudo -l -U "$runner_user" 2>&1 | grep -q "is not allowed to run sudo" \
  || die "$runner_user can run sudo: $(sudo -l -U "$runner_user" 2>&1)"
# No cron or at jobs, which would run between actions.
for f in /usr/lib/cron/cron.deny /usr/lib/cron/at.deny; do
  grep -qx "$runner_user" "$f" 2>/dev/null || echo "$runner_user" >> "$f"
done
crontab -u "$runner_user" -r 2>/dev/null || true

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
# If bb_worker stopped without unmounting the build directory (processes
# left in it keep it busy), anything that touches the dead mount hangs. Kill
# what actions left behind and force the unmount.
pkill -9 -U "$runner_user" 2>/dev/null || true
if mount | grep -q " on /private$root/build "; then
  umount -f "/private$root/build"
fi

# Spotlight indexes the build directory churn and costs a couple of cores.
mdutil -a -i off >/dev/null 2>&1 || true

# /var/bb is traverse-only for other users; only build/ and bin/ are
# reachable by _bbrunner. sock/ holds the runner and NFSv4 sockets, and log/
# records every action's instance name and digests, so both are root-only.
install -d -o root -g wheel -m 0711 "$root"
install -d -o root -g wheel -m 0755 "$root/bin" "$root/build"
install -d -o root -g wheel -m 0700 "$root/worker" "$root/cas" "$root/cas/persistent_state" "$root/log"
# Earlier versions of this script gave _bbrunner sock/ and a home here, left
# log/ readable, and created the file pool world-writable.
rm -rf "$root/sock" "$root/home" "$root/nfsv4.sock" "$root/filepool"
install -d -o root -g wheel -m 0700 "$root/sock"
chmod 0700 "$root/log"

(umask 077 && jq -e '.headers | select(type == "object" and length > 0)' > "$root/worker/headers.json") \
  || die "expected credential helper JSON with headers on stdin"
(umask 077 && cat > "$root/worker/env" <<ENV
BB_WORKER_ID=$worker_id
BB_INSTANCE_NAME_PREFIX=$instance_name_prefix
BB_FRONTEND_HOST=$frontend_host
BB_SCHEDULER_HOST=$scheduler_host
BB_BROWSER_URL=$browser_url
ENV
)
install -o root -g wheel -m 0600 "$here/bb_worker.jsonnet" "$root/worker/bb_worker.jsonnet"
install -o root -g wheel -m 0644 "$here/bb_runner.jsonnet" "$root/bin/bb_runner.jsonnet"
install -o root -g wheel -m 0755 "$here/run.sh" "$root/bin/run.sh"
install -o root -g wheel -m 0755 "$here/clean.sh" "$root/bin/clean.sh"
# Directories any user can write to, where clean.sh looks for files actions
# left behind. Listing them once here keeps each cleanup fast.
find /System/Volumes/Data -xdev -type d -perm -0002 \
  ! -path "/System/Volumes/Data/private$root/build" -print0 2>/dev/null \
  > "$root/bin/clean-dirs" || true
chmod 0644 "$root/bin/clean-dirs"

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
  touch "$root/log/$job.log"
  chown root:wheel "$root/log/$job.log"
  chmod 0600 "$root/log/$job.log"
  cat > "$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>UserName</key><string>root</string>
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
