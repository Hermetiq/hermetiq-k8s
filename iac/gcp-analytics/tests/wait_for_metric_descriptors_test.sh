#!/bin/sh
# Offline test of scripts/wait-for-metric-descriptors.sh against a stub curl
# that replays HTTP statuses. Run: sh tests/wait_for_metric_descriptors_test.sh
set -eu

here=$(cd "$(dirname "$0")" && pwd)
script="$here/../scripts/wait-for-metric-descriptors.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The stub answers each call with the next line of $STUB_RESPONSES (an HTTP
# status, or "hang" to stall until --max-time), repeating the last, and
# records its argv, stdin and URLs.
mkdir "$work/bin"
cat >"$work/bin/curl" <<'STUB'
#!/bin/sh
max_time=
for arg in "$@"; do
  printf '%s\n' "$arg" >>"$STUB_DIR/argv"
  case $arg in https://*) printf '%s\n' "$arg" >>"$STUB_DIR/urls" ;; esac
done
while [ $# -gt 0 ]; do
  [ "$1" = --max-time ] && max_time=$2
  shift
done
cat >>"$STUB_DIR/stdin"
n=$(($(cat "$STUB_DIR/calls" 2>/dev/null || echo 0) + 1))
echo "$n" >"$STUB_DIR/calls"
code=$(sed -n "${n}p" "$STUB_RESPONSES")
[ -n "$code" ] || code=$(tail -n 1 "$STUB_RESPONSES")
if [ "$code" = hang ]; then
  sleep "${max_time:-30}"
  exit 28
fi
printf '%s' "$code"
STUB
chmod +x "$work/bin/curl"

failures=0
# run <name> <want-exit> <want-output-substring> <status>...
run() {
  name=$1 want=$2 match=$3
  shift 3
  dir="$work/$name"
  mkdir "$dir"
  printf '%s\n' "$@" >"$dir/responses"
  set +e
  output=$(PATH="$work/bin:$PATH" STUB_DIR="$dir" STUB_RESPONSES="$dir/responses" \
    MON_PROJECT=acme-analytics MON_METRICS="acme-analytics-refresh-failures acme-analytics-refresh-submit-failures" \
    MON_ACCESS_TOKEN=secret-token MON_POLL_SECONDS=0 MON_TIMEOUT_SECONDS=2 \
    sh "$script" 2>&1)
  got=$?
  set -e
  if [ "$got" -ne "$want" ] || ! printf '%s' "$output" | grep -q -- "$match"; then
    echo "FAIL $name: exit $got (want $want), output: $output"
    failures=$((failures + 1))
  elif grep -q secret-token "$dir/argv"; then
    echo "FAIL $name: the token reached curl's argv"
    failures=$((failures + 1))
  elif ! grep -q 'Authorization: Bearer secret-token' "$dir/stdin"; then
    echo "FAIL $name: the token didn't reach curl's stdin"
    failures=$((failures + 1))
  else
    echo "ok   $name"
  fi
}

run waits_for_both_metrics 0 "knows metric acme-analytics-refresh-submit-failures" 404 404 200 200
if ! grep -qx 'https://monitoring.googleapis.com/v3/projects/acme-analytics/metricDescriptors/logging.googleapis.com/user/acme-analytics-refresh-failures' "$work/waits_for_both_metrics/urls" ||
  ! grep -qx 'https://monitoring.googleapis.com/v3/projects/acme-analytics/metricDescriptors/logging.googleapis.com/user/acme-analytics-refresh-submit-failures' "$work/waits_for_both_metrics/urls"; then
  echo "FAIL waits_for_both_metrics: didn't read both metric descriptors at their unencoded paths"
  failures=$((failures + 1))
fi
run retries_transient_failures 0 "knows metric" 503 429 200 200
run fails_on_permission_denied 1 "HTTP 403" 403
run times_out 1 "didn't know metric acme-analytics-refresh-failures within 2s" 404

started=$(date +%s)
run bounds_stalled_requests 1 "within 2s" hang
elapsed=$(($(date +%s) - started))
if [ "$elapsed" -gt 4 ]; then
  echo "FAIL bounds_stalled_requests: took ${elapsed}s with a 2s timeout"
  failures=$((failures + 1))
fi

if [ "$failures" -ne 0 ]; then
  echo "$failures failed"
  exit 1
fi
echo "all passed"
