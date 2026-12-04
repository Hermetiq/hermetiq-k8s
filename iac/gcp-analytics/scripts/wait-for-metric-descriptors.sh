#!/bin/sh
# Waits until Cloud Monitoring knows each log-based metric. A new metric can
# take minutes to become visible, and creating an alert policy on it before
# then fails with 404 "Cannot find metric(s)", so alerting.tf runs this first.
#
# Environment: MON_PROJECT, MON_METRICS (space-separated metric names) and
# MON_ACCESS_TOKEN. Optional: MON_API (default
# https://monitoring.googleapis.com/v3), MON_TIMEOUT_SECONDS (600) and
# MON_POLL_SECONDS (10). The token goes to curl on stdin, never argv.
set -eu

: "${MON_PROJECT:?}" "${MON_METRICS:?}" "${MON_ACCESS_TOKEN:?}"
api=${MON_API:-https://monitoring.googleapis.com/v3}
timeout=${MON_TIMEOUT_SECONDS:-600}
poll=${MON_POLL_SECONDS:-10}

now() { date +%s; }
deadline=$(($(now) + timeout))

for metric in $MON_METRICS; do
  url="$api/projects/$MON_PROJECT/metricDescriptors/logging.googleapis.com%2Fuser%2F$metric"
  while :; do
    remaining=$((deadline - $(now)))
    [ "$remaining" -ge 1 ] || remaining=1
    code=$(printf 'Authorization: Bearer %s\n' "$MON_ACCESS_TOKEN" |
      curl -sS --max-time "$remaining" -o /dev/null -w '%{http_code}' -H @- "$url") || code=000
    case $code in
    200)
      echo "Cloud Monitoring knows metric $metric."
      break
      ;;
    404 | 000 | 429 | 5??) ;; # not visible yet, or retryable
    *)
      echo "Reading metric $metric returned HTTP $code." >&2
      exit 1
      ;;
    esac
    if [ "$(now)" -ge "$deadline" ]; then
      echo "Cloud Monitoring didn't know metric $metric within ${timeout}s (last HTTP status $code). Rerun the apply to wait again." >&2
      exit 1
    fi
    sleep "$poll"
  done
done
