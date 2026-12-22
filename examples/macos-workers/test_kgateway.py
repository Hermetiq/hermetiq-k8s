"""Exercise the generated worker policies in the chart tests' disposable cluster."""

import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

import yaml


NGINX = "nginx:1.28.0-alpine@sha256:30f1c0d78e0ad60901648be663a710bdadf19e4c10ac6782c235200619158284"
GENERATOR = Path(__file__).with_name("gateway.sh")
RPC = "/buildbarn.remoteworker.OperationQueue/Synchronize"


def run(*args, data=None, env=None):
    return subprocess.run(args, input=data, stdout=subprocess.PIPE,
                          check=True, env=env).stdout


def b64url(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=")


def token(key, subject, audience):
    header = {"alg": "RS256", "kid": "worker-test"}
    claims = {"iss": "worker-test", "aud": audience, "sub": subject, "exp": int(time.time()) + 300}
    signing_input = b".".join(b64url(json.dumps(part).encode()) for part in (header, claims))
    sig = run("openssl", "dgst", "-sha256", "-sign", key, data=signing_input)
    return (signing_input + b"." + b64url(sig)).decode()


def resources(provider, namespace, gateway, cidrs, jwks_url):
    env = dict(os.environ, GATEWAY_POLICIES=provider, RELEASE_NAMESPACE=namespace,
               GATEWAY_NAME=gateway, BB_DOMAIN="example.test", WORKER_SUB="fixture-worker",
               WORKER_CIDRS=cidrs, JWT_ISSUER="worker-test", JWT_AUDIENCE="scheduler",
               JWKS_URI=jwks_url)
    return list(yaml.safe_load_all(run(GENERATOR, env=env)))


def test_generator():
    args = ("workers", "gateway", "192.0.2.0/24,2001:db8::/32", "https://id.example.test:8443/keys")
    envoy = resources("envoyGateway", *args)
    kg = resources("kgateway", *args)
    assert [o["kind"] for o in envoy] == ["BackendTrafficPolicy", "SecurityPolicy", "GRPCRoute"]
    assert [o["kind"] for o in kg] == ["Backend", "BackendTLSPolicy", "GatewayExtension", "TrafficPolicy", "GRPCRoute"]
    assert kg[-1] == envoy[-1]
    assert kg[0]["spec"]["static"]["hosts"] == [{"host": "id.example.test", "port": 8443}]
    assert kg[1]["spec"]["validation"] == {"hostname": "id.example.test", "wellKnownCACertificates": "System"}
    acl = kg[3]["spec"]["acl"]
    assert acl["defaultAction"] == "deny"
    assert acl["rules"][0]["cidrs"] == envoy[1]["spec"]["authorization"]["rules"][0]["principal"]["clientCIDRs"]


def main():
    namespace = os.environ["TEST_NAMESPACE"]
    gateway = os.environ["TEST_GATEWAY"]
    address = os.environ["TEST_GATEWAY_URL"]
    if not os.environ.get("KUBECONFIG") or not address.startswith("http://127.0.0.1:"):
        raise SystemExit("Run with the disposable cluster's KUBECONFIG and local Gateway port-forward")

    def kubectl(*args, data=None):
        return run("kubectl", "-n", namespace, *args, data=data)

    jwks_host = f"worker-test-jwks.{namespace}.svc.cluster.local"
    with tempfile.TemporaryDirectory() as temp:
        d = Path(temp)
        key, cert = d / "tls.key", d / "tls.crt"
        run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-sha256", "-nodes",
            "-keyout", key, "-out", cert, "-days", "1", "-subj", "/CN=" + jwks_host,
            "-addext", "subjectAltName=DNS:" + jwks_host)
        modulus = bytes.fromhex(run("openssl", "rsa", "-in", key, "-noout", "-modulus")
                                .decode().strip().split("=")[1])
        jwk = {"kty": "RSA", "alg": "RS256", "kid": "worker-test", "e": "AQAB", "n": b64url(modulus).decode()}
        (d / "jwks.json").write_text(json.dumps({"keys": [jwk]}))
        (d / "default.conf").write_text("""
server {
    listen 8443 ssl;
    ssl_certificate /tls/tls.crt;
    ssl_certificate_key /tls/tls.key;
    location = /jwks.json { root /etc/nginx/conf.d; }
}
""")
        kubectl("create", "secret", "tls", "worker-test-jwks", "--cert", cert, "--key", key)
        kubectl("create", "configmap", "worker-test-ca", "--from-file=ca.crt=" + str(cert))
        kubectl("create", "configmap", "worker-test-jwks", "--from-file=" + str(d / "jwks.json"),
                "--from-file=" + str(d / "default.conf"))
        overrides = {"spec": {
            "containers": [{"name": "nginx", "image": NGINX, "volumeMounts": [
                {"name": "web", "mountPath": "/etc/nginx/conf.d"}, {"name": "tls", "mountPath": "/tls"}]}],
            "volumes": [{"name": "web", "configMap": {"name": "worker-test-jwks"}},
                        {"name": "tls", "secret": {"secretName": "worker-test-jwks"}}]}}
        kubectl("run", "worker-test-jwks", "--image=" + NGINX, "--overrides=" + json.dumps(overrides))
        kubectl("expose", "pod", "worker-test-jwks", "--port=8443")
        kubectl("wait", "--for=condition=Ready", "pod/worker-test-jwks", "--timeout=180s")

        def install(cidrs):
            objects = resources("kgateway", namespace, gateway, cidrs, f"https://{jwks_host}:8443/jwks.json")
            tls = next(o["spec"]["validation"] for o in objects if o["kind"] == "BackendTLSPolicy")
            assert tls.pop("wellKnownCACertificates") == "System" and tls["hostname"] == jwks_host
            tls["caCertificateRefs"] = [{"group": "", "kind": "ConfigMap", "name": "worker-test-ca"}]
            kubectl("apply", "-f", "-", data=yaml.safe_dump_all(objects).encode())

        def expect(status, bearer="", message=""):
            # A valid Synchronize message with an invalid instance name is rejected
            # by the scheduler before any worker is registered.
            protobuf = b"\x12\x01/"
            frame = b"\0" + len(protobuf).to_bytes(4, "big") + protobuf
            args = ["curl", "--http2-prior-knowledge", "--silent", "--show-error", "--max-time", "5",
                    "-D", "-", "-o", "/dev/null", "-H", "host: workers.example.test",
                    "-H", "content-type: application/grpc", "-H", "te: trailers", "--data-binary", "@-"]
            if bearer:
                args += ["-H", "authorization: Bearer " + bearer]
            deadline = time.monotonic() + 60
            while True:
                try:
                    headers = run(*args, address + RPC, data=frame).decode().lower()
                except subprocess.CalledProcessError as error:
                    # The gateway can drop or stall a request while it applies a
                    # policy. Ask again, as for an answer it has yet to change.
                    headers = f"curl exit status {error.returncode}"
                if f"grpc-status: {status}" in headers.splitlines() and message.lower() in headers:
                    return
                if time.monotonic() > deadline:
                    raise AssertionError(f"wanted grpc-status {status} and {message!r}, got {headers}")
                time.sleep(1)

        install("127.0.0.1/32,::1/128")
        good = token(key, "fixture-worker", "scheduler")
        expect(16)
        expect(7, token(key, "fixture-worker", "other-audience"), "audiences")
        expect(7, token(key, "other-worker", "scheduler"))
        expect(3, good, "instance name")
        install("192.0.2.0/24")
        expect(7, good)


if __name__ == "__main__":
    test_generator()
    if sys.argv[1:] != ["--render-only"]:
        main()
