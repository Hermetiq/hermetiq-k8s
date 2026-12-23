#!/usr/bin/env bash
# Runs the bb_runner_network kernel tests in throwaway Docker containers: the
# launcher under test, with only the runner's bootstrap capabilities, and an
# echo server in a second network namespace for the packet checks. Needs Docker
# on a Linux kernel with nf_tables; Docker Desktop works.
#
#   BUILD_IN_CONTAINER=1               build the test binary in $GO_IMAGE, not with the host's Go
#   RUNNER_NETWORK_KERNEL_TEST_IPV6=0  test IPv4 only, where the Docker host has no IPv6
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
docker_cmd="${CONTAINER_TOOL:-docker}"
go_image="${GO_IMAGE:-golang:1.27.5}"
ipv6="${RUNNER_NETWORK_KERNEL_TEST_IPV6:-1}"
name="bb-runner-network-kernel-${BUILDKITE_JOB_ID:-$$}"
server="${name}-echo"
port=9000
work="$(mktemp -d)"
# mktemp makes the directory 0700. The test's action runs as UID 65534 and the
# containers drop CAP_DAC_OVERRIDE, so the binary must be reachable by others.
chmod 0755 "${work}"

cleanup() {
  "${docker_cmd}" rm -f "${server}" >/dev/null 2>&1 || true
  "${docker_cmd}" network rm "${name}" >/dev/null 2>&1 || true
  rm -rf "${work}"
}
trap cleanup EXIT

arch="$("${docker_cmd}" version --format '{{.Server.Arch}}')"
if [[ "${BUILD_IN_CONTAINER:-0}" == 1 ]]; then
  "${docker_cmd}" run --rm --user "$(id -u):$(id -g)" \
    -v "${repo_root}:/src:ro" -v "${work}:/out" -w /src \
    -e HOME=/tmp -e GOPATH=/tmp/go -e GOCACHE=/tmp/go-cache -e GOFLAGS=-mod=readonly \
    -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH="${arch}" \
    "${go_image}" go test -c -o /out/runnernetwork.test ./internal/runnernetwork
else
  (cd "${repo_root}" && CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" \
    go test -c -o "${work}/runnernetwork.test" ./internal/runnernetwork)
fi

# --internal keeps the test traffic on this host. A random ULA prefix avoids
# clashing with other IPv6 networks on a shared agent.
network_args=(--internal)
if [[ "${ipv6}" == 1 ]]; then
  network_args+=(--ipv6 --subnet "$(printf 'fd%02x:%04x:%04x::/64' $((RANDOM % 256)) "${RANDOM}" "${RANDOM}")")
fi
"${docker_cmd}" network create "${network_args[@]}" "${name}" >/dev/null

"${docker_cmd}" run -d --name "${server}" --network "${name}" --cap-drop=ALL \
  -v "${work}:/t:ro" -e RUNNER_NETWORK_ECHO_SERVER=":${port}" \
  "${go_image}" /t/runnernetwork.test -test.v -test.run='^TestKernelEchoServer$' -test.timeout=0 >/dev/null
server_ready() {
  local logs
  logs="$("${docker_cmd}" logs "${server}" 2>&1)"
  [[ "${logs}" == *'Serving TCP and UDP echo'* ]]
}
for _ in $(seq 60); do
  server_ready && break
  sleep 0.5
done
server_ready || {
  "${docker_cmd}" logs "${server}" >&2
  echo "echo server did not start" >&2
  exit 1
}

targets="$("${docker_cmd}" inspect "${server}" --format \
  "{{range .NetworkSettings.Networks}}{{.IPAddress}}:${port}{{if .GlobalIPv6Address}},[{{.GlobalIPv6Address}}]:${port}{{end}}{{end}}")"
echo "Echo targets: ${targets}"

"${docker_cmd}" run --rm --network "${name}" \
  --cap-drop=ALL --cap-add=NET_ADMIN --cap-add=SETPCAP --cap-add=KILL --cap-add=SETUID --cap-add=SETGID \
  --sysctl net.ipv4.ping_group_range="0 2147483647" \
  -v "${work}:/t:ro" \
  -e RUNNER_NETWORK_KERNEL_TEST=1 \
  -e RUNNER_NETWORK_TARGETS="${targets}" \
  -e RUNNER_NETWORK_KERNEL_TEST_REQUIRE_IPV6="${ipv6}" \
  "${go_image}" /t/runnernetwork.test -test.v -test.count=1
