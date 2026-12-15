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
#   HERMETIQ_BEP_JSON_FILE  Optional path for a copy of the build event JSON
#                           file. --build_event_json_file on the command
#                           line takes precedence.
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

# Honor the last explicit output path without reading it back. It may
# contain events from another invocation.
output="${HERMETIQ_BEP_JSON_FILE:-}"
explicit_output=0
args=()
while [ "$#" -gt 0 ] && [ "$1" != "--" ]; do
  case "$1" in
    --build_event_json_file=*)
      output="${1#--build_event_json_file=}"
      explicit_output=1
      ;;
    --build_event_json_file)
      if [ "$#" -lt 2 ] || [ "$2" = "--" ]; then
        exec "${bazel_bin}" ${startup[@]+"${startup[@]}"} "${command}" ${args[@]+"${args[@]}"} "$@"
      fi
      args+=("$1")
      shift
      output="$1"
      explicit_output=1
      ;;
  esac
  args+=("$1")
  shift
done

if { [ "${explicit_output}" = "1" ] && [ -z "${output}" ]; } ||
   ! json_file="$(mktemp "${TMPDIR:-/tmp}/bazel-bep.XXXXXX")"; then
  exec "${bazel_bin}" ${startup[@]+"${startup[@]}"} "${command}" ${args[@]+"${args[@]}"} "$@"
fi
trap 'rm -f -- "${json_file}"' EXIT

# Put the private file after any --config expansions, but before the
# end-of-options marker.
"${bazel_bin}" ${startup[@]+"${startup[@]}"} "${command}" ${args[@]+"${args[@]}"} \
  "--build_event_json_file=${json_file}" "$@"
rc=$?

if [ -n "${output}" ] && [ -s "${json_file}" ] &&
   { [ -d "${output}" ] || ! cp -- "${json_file}" "${output}"; }; then
  echo "${prog}: could not save the build event file to ${output}; keeping Bazel exit ${rc}." >&2
  exit "${rc}"
fi

if [ "${rc}" -eq 38 ] || [ "${rc}" -eq 45 ]; then
  if code="$(jq -nr '
    first(inputs | select(.id.buildFinished != null)) | .finished.exitCode
    | if .name == "SUCCESS" and (.code == null or .code == 0) then 0
      else .code | numbers | select(. >= 1 and . <= 255 and . == floor)
      end
  ' "${json_file}" 2>/dev/null)" && [ -n "${code}" ]; then
    echo "${prog}: the build event upload failed (Bazel exit ${rc});" \
      "returning the build's own exit code ${code}." >&2
    exit "${code}"
  fi
  echo "${prog}: Bazel exited ${rc} and the build's own result could" \
    "not be read from the build event file; keeping ${rc}." >&2
fi

exit "${rc}"
