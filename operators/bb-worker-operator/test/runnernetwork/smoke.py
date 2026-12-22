#!/usr/bin/env python3
"""Exercise a built installer and actual bb_runner on an internal Docker network.

Images must already be cached. Requires Go, Docker and Python 3 in each runner
image. No cluster or external test endpoint is contacted. Example:
  python3 test/runnernetwork/smoke.py --installer-image network-installer:test \
    --runner-image ghcr.io/catthehacker/ubuntu:act-22.04@sha256:...
"""

import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import uuid


CHECK_NETWORK = r'''
import socket
def check(address, family, kind):
    with socket.socket(family, kind) as connection:
        connection.settimeout(2)
        connection.connect((address, 8080 if kind == socket.SOCK_STREAM else 8081))
        connection.sendall(b"probe")
        assert connection.recv(16) == b"probe"
'''

ACTION = CHECK_NETWORK + r'''
import errno, json, os, sys, threading
assert (os.getuid(), os.getgid(), os.getgroups()) == (65534, 0, [])
status = dict(line.split(":", 1) for line in open("/proc/self/status"))
for key in ("CapEff", "CapPrm", "CapInh", "CapAmb"):
    assert int(status[key], 16) == 0, (key, status[key])
assert int(status["NoNewPrivs"]) == 1
try:
    os.setuid(0)
except PermissionError:
    pass
else:
    raise AssertionError("action regained root")
for family, loopback, outside in ((socket.AF_INET, "127.0.0.1", sys.argv[1]),
                                  (socket.AF_INET6, "::1", sys.argv[2])):
    for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
        with socket.socket(family, kind) as server:
            server.settimeout(3)
            server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            server.bind((loopback, 8080 if kind == socket.SOCK_STREAM else 8081))
            if kind == socket.SOCK_STREAM:
                server.listen()
            def echo():
                if kind == socket.SOCK_STREAM:
                    connection, _ = server.accept()
                    with connection:
                        connection.sendall(connection.recv(16))
                else:
                    data, peer = server.recvfrom(16)
                    server.sendto(data, peer)
            thread = threading.Thread(target=echo, daemon=True)
            thread.start()
            check(loopback, family, kind)
            thread.join(3)
            assert not thread.is_alive()
        try:
            check(outside, family, kind)
        except OSError as error:
            assert error.errno in (errno.EPERM, errno.EACCES, errno.ECONNREFUSED,
                                   errno.EHOSTUNREACH, errno.ENETUNREACH), repr(error)
        else:
            raise AssertionError(("action escaped", family, kind))
print(json.dumps({"uid": os.getuid(), "gid": os.getgid(), "dualStackIsolation": True}))
'''

BASELINE = CHECK_NETWORK + r'''
import sys
status = dict(line.split(":", 1) for line in open("/proc/1/status"))
assert list(map(int, status["Uid"].split())) == [0] * 4
for key in ("CapEff", "CapPrm", "CapBnd"):
    assert int(status[key], 16) == 0xe0, (key, status[key])
for key in ("CapInh", "CapAmb"):
    assert int(status[key], 16) == 0
assert int(status["NoNewPrivs"]) == 1
for family, address in ((socket.AF_INET, sys.argv[1]), (socket.AF_INET6, sys.argv[2])):
    for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
        check(address, family, kind)
print("daemon-capabilities-and-network-ok")
'''


def command(args, **kwargs):
    result = subprocess.run(args, check=False, text=True, capture_output=True,
                            timeout=120, **kwargs)
    if result.returncode:
        raise subprocess.CalledProcessError(result.returncode, args,
                                            output=result.stdout, stderr=result.stderr)
    return result.stdout


def docker(*args):
    return command(["docker", *args])


def await_ready(probe, timeout=20):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            if probe():
                return
        except subprocess.CalledProcessError:
            pass
        time.sleep(0.2)
    raise AssertionError("timed out waiting for test fixture")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--installer-image", required=True)
    parser.add_argument("--runner-image", action="append", required=True)
    parser.add_argument("--platform", choices=("linux/amd64", "linux/arm64"), default="linux/amd64")
    parser.add_argument("--report-dir", type=Path)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[2]
    report = args.report_dir or Path(tempfile.mkdtemp(prefix="runner-network-"))
    report.mkdir(parents=True, exist_ok=True)
    report = report.resolve()
    report.chmod(0o755)
    env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH=args.platform.split("/")[1])
    for binary in ("client", "collector"):
        command(["go", "build", "-o", str(report / binary),
                 f"./test/runnernetwork/{binary}"], cwd=root, env=env)
    for image in (args.installer_image, *args.runner_image):
        docker("image", "inspect", image)
    prefix = "runner-network-" + uuid.uuid4().hex[:10]
    network, volume, collector = prefix + "-net", prefix + "-bb", prefix + "-collector"
    containers = [collector]
    results = []
    try:
        docker("network", "create", "--internal", "--ipv6", "--subnet",
               f"fdac:{uuid.uuid4().hex[:4]}::/64", network)
        docker("volume", "create", volume)
        common = ["--pull=never", f"--platform={args.platform}", "--read-only", "--cap-drop=ALL",
                  "--security-opt=no-new-privileges", "--cpus=2", "--memory=256m", "--pids-limit=128"]
        # Model kubelet's writable emptyDir without granting the installer root.
        docker("run", "--rm", *common, "--network=none", "--user=0:0",
               "--mount", f"type=volume,source={volume},target=/bb",
               "--entrypoint=/bin/chmod", args.runner_image[0], "0777", "/bb")
        for _ in range(2):
            docker("run", "--rm", *common, "--network=none", "--user=65534:65534",
                   "--mount", f"type=volume,source={volume},target=/bb", args.installer_image)
        docker("run", "-d", "--name", collector, *common, "--network", network,
               "--network-alias=collector", "--user=65534:65534",
               "--mount", f"type=bind,source={report},target=/harness,readonly",
               "--entrypoint=/harness/collector", args.runner_image[0])
        await_ready(lambda: "collector-ready" in docker("logs", collector))
        addresses = json.loads(docker("inspect", collector))[0]["NetworkSettings"]["Networks"][network]
        ipv4, ipv6 = addresses["IPAddress"], addresses["GlobalIPv6Address"]
        assert ipv4 and ipv6, addresses
        config = {"buildDirectoryPath": "/worker/build", "runCommandsAs": {"userId": 65534, "groupId": 0},
                  "grpcServers": [{"listenAddresses": [":8984"], "authenticationPolicy": {"allow": {}},
                                   "stopGracefully": True}],
                  "global": {"tracing": {"backends": [{"otlpSpanExporter": {"address": "collector:4317"},
                         "batchSpanProcessor": {"batchTimeout": "0.1s"}}], "sampler": {"always": {}},
                         "resourceAttributes": [{"key": "service.name", "value": {"stringValue": prefix}}]}}}
        (report / "runner.json").write_text(json.dumps(config))
        for index, image in enumerate(args.runner_image):
            name = f"{prefix}-runner-{index}"
            containers.append(name)
            work = report / f"work-{index}"
            for path in (work, work / "build", work / "build/input", work / "build/tmp", work / "build/logs"):
                path.mkdir(exist_ok=True)
                path.chmod(0o777)
            options = [*common, "--network", network, "--user=0:0",
                       "--mount", f"type=volume,source={volume},target=/bb,readonly",
                       "--mount", f"type=bind,source={report},target=/harness,readonly",
                       "--mount", f"type=bind,source={work},target=/worker"]
            for cap in ("NET_ADMIN", "SETPCAP", "KILL", "SETUID", "SETGID"):
                options.append("--cap-add=" + cap)
            docker("run", "-d", "--name", name, *options,
                   "--entrypoint=/bb/bb_runner_network", image,
                   "--uid", "65534", "--", "/bb/bb_runner", "/harness/runner.json")
            def rpc(arguments, suffix, timeout="10s"):
                request = {"inputRootDirectory": "input", "temporaryDirectory": "tmp", "serverLogsDirectory": "logs",
                           "stdoutPath": suffix + ".stdout", "stderrPath": suffix + ".stderr", "arguments": arguments}
                request_path = f"request-{index}-{suffix}.json"
                (report / request_path).write_text(json.dumps(request))
                return json.loads(docker("run", "--rm", *common, "--network", network,
                    "--mount", f"type=bind,source={report},target=/harness,readonly",
                    "--entrypoint=/harness/client", image, name + ":8984", "/harness/" + request_path, timeout))
            for attempt in range(2):
                await_ready(lambda: docker("exec", name, "/usr/bin/python3", "-c",
                    "import socket; socket.create_connection(('127.0.0.1',8984),1).close()" ) == "")
                baseline = docker("exec", name, "/usr/bin/python3", "-c", BASELINE, ipv4, ipv6)
                result = rpc(["/usr/bin/python3", "-c", ACTION, ipv4, ipv6], f"network-{attempt}")
                assert result.get("exitCode") == 0, (result, (work / f"build/network-{attempt}.stderr").read_text())
                if attempt == 0:
                    docker("restart", "--time=2", name)
            cancelled = rpc(["/bin/sh", "-ec", "echo $$ > /worker/build/input/cancel.pid; exec /bin/sleep 30"], "cancel", "1s")
            assert cancelled["code"] == "DeadlineExceeded" and cancelled["elapsedSeconds"] < 3, cancelled
            await_ready(lambda: docker("exec", name, "/usr/bin/python3", "-c",
                "from pathlib import Path; p=Path('/worker/build/input/cancel.pid'); "
                "assert p.exists() and not Path('/proc/'+p.read_text().strip()).exists()") == "", timeout=5)
            # The final cancellation span is exported asynchronously. Keep the
            # daemon alive until the collector has received all three RPC spans.
            await_ready(lambda: docker("logs", collector).count(
                '"span":"buildbarn.runner.Runner/Run"') >= 3 * (index + 1))
            results.append({"image": image, "baseline": baseline.strip(), "network": result, "cancellation": cancelled})
            (report / f"runner-{index}.log").write_text(docker("logs", name))
            docker("rm", "-f", name)
            containers.remove(name)
            print(f"PASS {image}: real runner, dual-stack TCP/UDP, restart, cancellation", flush=True)
        await_ready(lambda: docker("logs", collector).count('"span":"buildbarn.runner.Runner/Run"') >= 3 * len(args.runner_image))
        (report / "collector.log").write_text(docker("logs", collector))
        (report / "results.json").write_text(json.dumps(results, indent=2) + "\n")
        print(f"PASS actual OTLP spans; evidence: {report}", flush=True)
    finally:
        for container in containers:
            logs = subprocess.run(["docker", "logs", container], capture_output=True,
                                  text=True, check=False)
            if logs.returncode == 0:
                (report / f"{container}.log").write_text(logs.stdout + logs.stderr)
            subprocess.run(["docker", "rm", "-f", container], capture_output=True, check=False)
        subprocess.run(["docker", "network", "rm", network], capture_output=True, check=False)
        subprocess.run(["docker", "volume", "rm", volume], capture_output=True, check=False)


if __name__ == "__main__":
    main()
