#!/bin/bash
# Runs under launchd (see install.sh): bb_worker and bb_runner as root, with
# the environment the Jsonnet configs read. bb_runner starts actions as
# _bbrunner.
# Usage: run.sh worker|runner
set -euo pipefail
export BB_ROOT=/var/bb
case "${1:-}" in
  worker)
    # KEY=VALUE lines written and validated by install.sh.
    set -a
    # shellcheck source=/dev/null
    . "$BB_ROOT/worker/env"
    set +a
    BB_CONCURRENCY="${BB_CONCURRENCY:-$(sysctl -n hw.ncpu)}"
    export BB_CONCURRENCY
    exec "$BB_ROOT/bin/bb_worker" "$BB_ROOT/worker/bb_worker.jsonnet"
    ;;
  runner)
    BB_RUNNER_UID="$(id -u _bbrunner)"
    BB_RUNNER_GID="$(id -g _bbrunner)"
    export BB_RUNNER_UID BB_RUNNER_GID
    exec "$BB_ROOT/bin/bb_runner" "$BB_ROOT/bin/bb_runner.jsonnet"
    ;;
  *)
    echo "usage: $0 worker|runner" >&2
    exit 2
    ;;
esac
