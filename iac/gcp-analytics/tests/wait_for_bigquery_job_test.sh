#!/bin/sh
# Offline test of scripts/wait-for-bigquery-job.sh against a stub curl that
# replays canned jobs.get responses. Run: sh tests/wait_for_bigquery_job_test.sh
set -eu

here=$(cd "$(dirname "$0")" && pwd)
script="$here/../scripts/wait-for-bigquery-job.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The stub answers each call with the next "<status> <body>" line of
# $STUB_RESPONSES, repeating the last one, and records its argv and stdin.
# "hang" stalls until curl's --max-time and fails as curl does (exit 28).
mkdir "$work/bin"
cat >"$work/bin/curl" <<'EOF'
#!/bin/sh
out= max_time=
while [ $# -gt 0 ]; do
  [ "$1" = -o ] && out=$2
  [ "$1" = --max-time ] && max_time=$2
  printf '%s\n' "$1" >>"$STUB_DIR/argv"
  shift
done
cat >>"$STUB_DIR/stdin"
n=$(($(cat "$STUB_DIR/calls" 2>/dev/null || echo 0) + 1))
echo "$n" >"$STUB_DIR/calls"
line=$(sed -n "${n}p" "$STUB_RESPONSES")
[ -n "$line" ] || line=$(tail -n 1 "$STUB_RESPONSES")
code=${line%% *}
[ "$code" = fail ] && exit 7
if [ "$code" = hang ]; then
  sleep "${max_time:-30}"
  exit 28
fi
printf '%s' "${line#* }" >"$out"
printf '%s' "$code"
EOF
chmod +x "$work/bin/curl"

failures=0
# run <name> <want-exit> <want-output-substring> <response>...
run() {
  name=$1 want=$2 match=$3
  shift 3
  dir="$work/$name"
  mkdir "$dir"
  printf '%s\n' "$@" >"$dir/responses"
  set +e
  output=$(PATH="$work/bin:$PATH" STUB_DIR="$dir" STUB_RESPONSES="$dir/responses" \
    BQ_PROJECT=acme-olap-test BQ_LOCATION=europe-west1 BQ_JOB_ID=acme-ensure-core-landing-abc \
    BQ_ACCESS_TOKEN=secret-token BQ_POLL_SECONDS=0 BQ_TIMEOUT_SECONDS=2 BQ_NOT_FOUND_GRACE_SECONDS=1 \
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

running='200 {"status": {"state": "RUNNING"}}'
done_ok='200 {  "status": {    "state": "DONE"  }}'
done_err='200 {"status": {"state": "DONE", "errorResult": {"reason": "invalidQuery", "message": "Syntax error"}}}'

run waits_until_done 0 "is DONE" '200 {"status": {"state": "PENDING"}}' "$running" "$running" "$done_ok"
run fails_on_error_result 1 "Syntax error" "$running" "$done_err"
run retries_transient_failures 0 "is DONE" fail '503 {}' '429 {}' '200 {"status": {"state": "DONE"}}'
run fails_on_permission_denied 1 "HTTP 403" '403 {"error": {"message": "Access Denied"}}'
run not_found_defers_to_landing_check 0 "landing check decides" '404 {}'
run times_out 1 "didn't finish within 2s" "$running"
run rejects_unexpected_state 1 "unexpected status" '200 {"status": {}}'

# A stalled request ends at the overall deadline, not curl's default of never.
started=$(date +%s)
run bounds_stalled_requests 1 "didn't finish within 2s" hang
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
