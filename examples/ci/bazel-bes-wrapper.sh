#!/usr/bin/env bash
# Runs Bazel and, when only the build event upload failed, exits with the
# build's own result instead of 38 or 45.
#
# Usage: bazel-bes-wrapper.sh [startup options] <command> [args...]
#
# Startup options must use the --name=value form. The wrapper changes the exit
# code only when all of these hold:
#   - the command is build, test or coverage;
#   - Bazel exited 38 or 45 (build event upload failed);
#   - the build event JSON file has a BuildFinished event with an integer exit
#     code, read with jq.
# In every other case, Bazel's own exit code is returned unchanged.
#
# Environment:
#   BAZEL                   Bazel binary to run (default: bazel).
#   HERMETIQ_BEP_JSON_FILE  Where to write the build event JSON file. By
#                           default the wrapper uses a temporary file and
#                           deletes it. A --build_event_json_file flag on the
#                           command line is used as is.
#   HERMETIQ_BES_STRICT     Set to 1 to never change the exit code.

set -u

bazel_bin="${BAZEL:-bazel}"
prog="${0##*/}"

startup=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    --*) startup+=("$1"); shift ;;
    *) break ;;
  esac
done

if [ "$#" -eq 0 ]; then
  echo "usage: ${prog} [startup options] <command> [args...]" >&2
  exit 2
fi

command="$1"
shift

case "${command}" in
  build | test | coverage) ;;
  *) exec "${bazel_bin}" ${startup[@]+"${startup[@]}"} "${command}" "$@" ;;
esac

if [ "${HERMETIQ_BES_STRICT:-0}" = "1" ]; then
  exec "${bazel_bin}" ${startup[@]+"${startup[@]}"} "${command}" "$@"
fi

# Use the caller's event file if the command line already names one; the
# last value wins in Bazel, so take the last.
json_file=""
for arg in "$@"; do
  [ "${arg}" = "--" ] && break
  case "${arg}" in
    --build_event_json_file=*) json_file="${arg#--build_event_json_file=}" ;;
  esac
done

extra=()
cleanup=""
if [ -z "${json_file}" ]; then
  if [ -n "${HERMETIQ_BEP_JSON_FILE:-}" ]; then
    json_file="${HERMETIQ_BEP_JSON_FILE}"
  else
    json_file="$(mktemp "${TMPDIR:-/tmp}/bazel-bep.XXXXXX")" || json_file=""
    cleanup="${json_file}"
  fi
  if [ -n "${json_file}" ]; then
    extra=("--build_event_json_file=${json_file}")
  fi
fi

"${bazel_bin}" ${startup[@]+"${startup[@]}"} "${command}" ${extra[@]+"${extra[@]}"} "$@"
rc=$?

build_rc() {
  # Prints the exit code from the BuildFinished event, or nothing.
  [ -n "${json_file}" ] && [ -s "${json_file}" ] || return 0
  command -v jq >/dev/null 2>&1 || return 0
  grep -m1 '^{"id":{"buildFinished":' "${json_file}" 2>/dev/null |
    jq -r 'select(.id.buildFinished != null) | .finished.exitCode
           | if .code != null then .code
             elif .name == "SUCCESS" then 0
             else empty end' 2>/dev/null
}

final=${rc}
if [ "${rc}" -eq 38 ] || [ "${rc}" -eq 45 ]; then
  code="$(build_rc)"
  case "${code}" in
    '' | *[!0-9]*)
      echo "${prog}: Bazel exited ${rc} and the build's own result could" \
        "not be read from ${json_file:-the build event file}; keeping ${rc}." >&2
      ;;
    *)
      if [ "${code}" -le 255 ]; then
        final=${code}
        echo "${prog}: the build event upload failed (Bazel exit ${rc});" \
          "returning the build's own exit code ${code}." >&2
      fi
      ;;
  esac
fi

[ -n "${cleanup}" ] && rm -f "${cleanup}"
exit "${final}"
