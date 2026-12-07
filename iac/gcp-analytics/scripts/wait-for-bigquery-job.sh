#!/bin/sh
# Waits for a BigQuery job to finish and fails if it finished with an error.
# google_bigquery_job returns as soon as the job exists, so landing.tf runs
# this before it reads the tables the job creates. It polls jobs.get.
#
# Environment: BQ_PROJECT, BQ_LOCATION, BQ_JOB_ID and BQ_ACCESS_TOKEN.
# Optional: BQ_API (default https://bigquery.googleapis.com/bigquery/v2),
# BQ_TIMEOUT_SECONDS (600), BQ_POLL_SECONDS (2) and BQ_NOT_FOUND_GRACE_SECONDS
# (30). Needs curl 7.55 or later; the token goes to curl on stdin, never argv.
set -eu

: "${BQ_PROJECT:?}" "${BQ_LOCATION:?}" "${BQ_JOB_ID:?}" "${BQ_ACCESS_TOKEN:?}"
api=${BQ_API:-https://bigquery.googleapis.com/bigquery/v2}
timeout=${BQ_TIMEOUT_SECONDS:-600}
poll=${BQ_POLL_SECONDS:-2}
grace=${BQ_NOT_FOUND_GRACE_SECONDS:-30}
recovery="Fix the cause, then set a new landing_job_nonce to rerun the landing DDL."

url="$api/projects/$BQ_PROJECT/jobs/$BQ_JOB_ID?location=$BQ_LOCATION&fields=status"
body=$(mktemp)
trap 'rm -f "$body"' EXIT

now() { date +%s; }
deadline=$(($(now) + timeout))
not_found_deadline=

while :; do
  # A stalled request must not outlive the overall deadline.
  remaining=$((deadline - $(now)))
  [ "$remaining" -ge 1 ] || remaining=1
  code=$(printf 'Authorization: Bearer %s\n' "$BQ_ACCESS_TOKEN" |
    curl -sS --max-time "$remaining" -o "$body" -w '%{http_code}' -H @- "$url") || code=000

  case $code in
  200)
    state=$(tr -d '\n' <"$body" | sed -n 's/.*"state"[[:space:]]*:[[:space:]]*"\([A-Z]*\)".*/\1/p')
    case $state in
    DONE)
      if grep -q '"errorResult"' "$body"; then
        echo "BigQuery job $BQ_JOB_ID failed. $recovery" >&2
        cat "$body" >&2
        exit 1
      fi
      echo "BigQuery job $BQ_JOB_ID is DONE."
      exit 0
      ;;
    PENDING | RUNNING) ;;
    *)
      echo "BigQuery job $BQ_JOB_ID returned an unexpected status:" >&2
      cat "$body" >&2
      exit 1
      ;;
    esac
    ;;
  404)
    # A job older than BigQuery's 180-day job history is gone; the landing
    # check then decides alone.
    if [ -z "$not_found_deadline" ]; then
      not_found_deadline=$(($(now) + grace))
    elif [ "$(now)" -ge "$not_found_deadline" ]; then
      echo "BigQuery job $BQ_JOB_ID was not found within ${grace}s (its job history may have expired); the landing check decides."
      exit 0
    fi
    ;;
  000 | 429 | 5??) ;; # transport failure or a retryable status: poll again
  *)
    echo "Reading BigQuery job $BQ_JOB_ID returned HTTP $code:" >&2
    cat "$body" >&2
    exit 1
    ;;
  esac

  if [ "$(now)" -ge "$deadline" ]; then
    echo "BigQuery job $BQ_JOB_ID didn't finish within ${timeout}s (last HTTP status $code). Rerun the apply to wait again." >&2
    exit 1
  fi
  sleep "$poll"
done
