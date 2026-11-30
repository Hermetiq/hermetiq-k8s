#!/usr/bin/env bash
# Runs a throwaway PostgreSQL cluster until the service manager stops it.
#
#   run_postgres.sh POSTGRES PORT
#
# POSTGRES is the runfiles path of the distribution's bin/postgres
# ($(rlocationpath ...)); the service manager exports RUNFILES_DIR to every
# process it starts.
set -euo pipefail

runfiles="${RUNFILES_DIR:-${TEST_SRCDIR:-$0.runfiles}}"
bindir="$(dirname "${runfiles}/$1")"
port="$2"

# initdb and postgres refuse a data directory that is not owned by the current
# user or that group or other users can access. Buildbarn's FUSE build
# directory reports every file as owned by root with mode 0777, so the cluster
# cannot live in TEST_TMPDIR on a FUSE worker. Create it in a private directory
# on the runner container's own filesystem instead. Set PGDATA_PARENT to
# TEST_TMPDIR to see the failure.
parent="${PGDATA_PARENT:-/tmp}"

# A test that hits its timeout is killed with SIGKILL, which skips the cleanup
# trap below and leaves its cluster (about 40 MB) in the runner container until
# the pod restarts. Before creating a cluster, remove this user's clusters that
# are over ten minutes old and whose postmaster is no longer running.
for stale in "${parent%/}"/itest-pg.*; do
  [[ -d "${stale}" && -O "${stale}" ]] || continue
  pidfile="${stale}/data/postmaster.pid"
  if [[ -f "${pidfile}" ]]; then
    # Only "No such process" means the postmaster is gone; a sandbox that
    # forbids signalling it does not.
    err="$(kill -0 "$(head -n 1 "${pidfile}")" 2>&1)" && continue
    [[ "${err}" == *"No such process"* ]] || continue
  fi
  if [[ -n "$(find "${stale}" -maxdepth 0 -mmin +10)" ]]; then
    rm -rf "${stale}"
  fi
done

workdir="$(mktemp -d "${parent%/}/itest-pg.XXXXXX")"
trap 'rm -rf "${workdir}"' EXIT

if ! "${bindir}/initdb" \
    --pgdata="${workdir}/data" \
    --username=postgres \
    --auth=trust \
    --encoding=UTF8 \
    --no-locale \
    --no-sync \
    >"${workdir}/initdb.log" 2>&1; then
  cat "${workdir}/initdb.log" >&2
  exit 1
fi

# TCP on 127.0.0.1 only, no UNIX socket (so concurrent clusters on the same
# worker never share a socket or lock file), and no durability: the cluster is
# deleted when the test ends.
"${bindir}/postgres" \
  -D "${workdir}/data" \
  -c listen_addresses=127.0.0.1 \
  -c port="${port}" \
  -c unix_socket_directories= \
  -c fsync=off \
  -c synchronous_commit=off \
  -c full_page_writes=off \
  -c max_connections=20 \
  -c shared_buffers=16MB &
pid=$!

# The service manager sends SIGTERM, which is PostgreSQL's "smart" shutdown and
# waits for clients to disconnect. Ask for a fast shutdown instead.
trap 'kill -INT "${pid}" 2>/dev/null || true' TERM INT
while :; do
  set +e
  wait "${pid}"
  status=$?
  set -e
  kill -0 "${pid}" 2>/dev/null || break
done
exit "${status}"
