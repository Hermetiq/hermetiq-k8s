"""Verify chart routes, their policies and requests through the kgateway proxy."""
from pathlib import Path
import json
import os
import subprocess
import tempfile
import time

NS = os.environ["TEST_NAMESPACE"]
GATEWAY = os.environ["TEST_GATEWAY"]
URL = os.environ["TEST_GATEWAY_URL"]
EXPECTED = {
    "HTTPRoute": {"api-web", "dashboard", "grafana", "mcp", "browser-bb", "rbe-web-bb"},
    "GRPCRoute": {"bep-cloud-grpc", "api-cloud-grpc", "frontend-bb-cloud-grpc"},
    "TrafficPolicy": {"api-web-traffic", "dashboard-traffic", "mcp-traffic",
                      "bep-cloud-grpc-traffic", "api-cloud-grpc-traffic",
                      "frontend-bb-cloud-grpc-timeouts", "browser-bb-cors"},
    "BackendConfigPolicy": {"frontend-bb-cloud-grpc-timeouts"},
}


def check_status():
    resources = subprocess.check_output(["kubectl", "-n", NS, "get",
        "httproute,grpcroute,trafficpolicies.gateway.kgateway.dev,backendconfigpolicies.gateway.kgateway.dev",
        "-l", "app.kubernetes.io/instance in (buildbarn,hmq)", "-o", "json"])
    seen = {kind: set() for kind in EXPECTED}
    for obj in json.loads(resources)["items"]:
        kind, name = obj["kind"], obj["metadata"]["name"]
        seen[kind].add(name)
        route = kind.endswith("Route")
        expected = {"Accepted", "ResolvedRefs", "kgateway.dev/Programmed"} if route else {"Accepted", "Attached"}
        key, ref = ("parents", "parentRef") if route else ("ancestors", "ancestorRef")
        target = "frontend-grpc" if kind == "BackendConfigPolicy" else GATEWAY
        entries = [entry for entry in obj.get("status", {}).get(key, [])
                   if entry[ref]["name"] == target]
        assert len(entries) == 1, (kind, name, target, entries)
        ready = {c["type"] for c in entries[0]["conditions"]
                 if c["status"] == "True" and c.get("observedGeneration") == obj["metadata"]["generation"]}
        assert expected <= ready, (kind, name, expected, entries)
    assert seen == EXPECTED, seen


def request(host, path, *options, data=None):
    with tempfile.TemporaryDirectory() as directory:
        headers = Path(directory, "headers")
        response = subprocess.run([
            "curl", "--fail-with-body", "--silent", "--show-error", "--max-time", "12",
            "-D", headers, "-H", f"Host: {host}.example.test", *options,
            *(["--data-binary", "@-"] if data is not None else []), URL + path
        ], input=data, capture_output=True)
        if response.returncode:
            raise AssertionError((host, response.stderr, response.stdout[:300]))
        fields = {}
        for line in headers.read_text().splitlines():
            if ":" in line:
                key, value = line.split(":", 1)
                fields[key.lower()] = value.strip()
        return fields, response.stdout


def check_traffic():
    headers, body = request("bb", "/build.bazel.remote.execution.v2.Capabilities/GetCapabilities",
        "--http2-prior-knowledge", "-H", "Content-Type: application/grpc", "-H", "TE: trailers", data=bytes(5))
    assert headers.get("grpc-status") == "0" and len(body) > 5, (headers, body)
    assert body[0] == 0 and int.from_bytes(body[1:5], "big") == len(body) - 5, body
    for allowed, origin in ((True, "https://dashboard.example.test"), (False, "https://other.example.test")):
        headers, _ = request("browser", "/", "-X", "OPTIONS", "-H", "Origin: " + origin,
                             "-H", "Access-Control-Request-Method: GET")
        if allowed:
            assert headers.get("access-control-allow-origin") == origin, headers
        else:
            assert "access-control-allow-origin" not in headers, headers
    headers, body = request("dashboard", "/grpc/fixture.Dashboard/Read", "--http1.1",
        "-H", "Content-Type: application/grpc-web+proto", data=bytes(5))
    assert headers.get("content-type") == "application/grpc-web+proto", headers
    assert body == bytes(5) + b"\x80\x00\x00\x00\x10grpc-status: 0\r\n", body
    assert request("rbe-web", "/")[1], "empty scheduler web response"


for check in (check_status, check_traffic):
    deadline = time.monotonic() + 90
    while True:
        try:
            check()
            break
        except AssertionError:
            if time.monotonic() >= deadline:
                raise
            time.sleep(2)
    print(f"{check.__name__} passed", flush=True)
