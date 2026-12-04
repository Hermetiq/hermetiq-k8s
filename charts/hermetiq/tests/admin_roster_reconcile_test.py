#!/usr/bin/env python3
"""Local HTTP contract tests; no cluster, database or credentials are used."""

from contextlib import contextmanager, redirect_stderr
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import importlib.util
import io
import json
from pathlib import Path
import tempfile
import threading
import unittest
from unittest import mock
from urllib import parse


SCRIPT = Path(__file__).resolve().parents[1] / "files/admin-roster/reconcile.py"
SPEC = importlib.util.spec_from_file_location("admin_roster_reconcile", SCRIPT)
roster = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(roster)
TOKEN = "dummy-provisioning-token-that-is-not-a-secret"
KUBE_TOKEN = "dummy-kubernetes-token"


def config(subjects=None, prefix=""):
    return {
        "apiBaseUrl": "http://grpc-api.hermetiq.svc/api/v1/scim/v2",
        "namespace": "hermetiq", "deployment": "grpc-api",
        "issuer": "https://accounts.google.com", "userIdPrefix": prefix,
        "groupId": "hermetiq-helm-admin", "subjects": ["1001", "1002"] if subjects is None else subjects,
        "expectedScimConfig": {
            "issuer": "https://accounts.google.com", "userIdPrefix": prefix,
            "groups": [{"id": "hermetiq-helm-admin", "displayName": "Administrators"}],
            "bearerTokenFile": "/config/scim/token",
        },
        "expectedAuthorizationPolicy": {
            "mode": "enforced", "defaultAccess": "viewer",
            "administratorGroups": [{"issuer": "https://accounts.google.com", "group": "hermetiq-helm-admin", "source": "scim"}],
        },
        "timeoutSeconds": 20,
    }


def deployment(cfg):
    return {
        "metadata": {"name": "grpc-api", "namespace": "hermetiq", "generation": 4},
        "spec": {"replicas": 2, "template": {"spec": {"containers": [{"name": "api", "env": [
            {"name": "SCIM_CONFIG", "value": json.dumps(cfg["expectedScimConfig"])},
            {"name": "PROJECT_AUTHORIZATION_CONFIG", "value": json.dumps(cfg["expectedAuthorizationPolicy"])},
        ]}]}}},
        "status": {"observedGeneration": 4, "replicas": 2, "updatedReplicas": 2, "readyReplicas": 2, "availableReplicas": 2},
    }


class Clock:
    def __init__(self):
        self.now = 0

    def monotonic(self):
        return self.now

    def sleep(self, delay):
        self.now += delay


class Fixture:
    def __init__(self, cfg):
        self.config = cfg
        self.users = {}
        self.members = set()
        self.events = []
        self.deployments = [deployment(cfg)]
        self.errors = {}
        self.create_conflict = False
        self.create_response_lost = False
        self.invalid_lookup = False
        self.ignore_patch = False
        self.redirect = None
        self.oversized = False
        self.invalid_json = False

    def add_user(self, subject, active=True, other_groups=()):
        user = {"id": self.config["userIdPrefix"] + subject, "userName": subject, "active": active, "otherGroups": list(other_groups)}
        self.users[subject] = user
        return user

    def handle(self, handler):
        url = parse.urlsplit(handler.path)
        self.events.append((handler.command, url.path))
        expected_token = KUBE_TOKEN if url.path.startswith("/kube/") else TOKEN
        if handler.headers.get("Authorization") != "Bearer " + expected_token:
            return handler.respond(401, {"detail": "wrong credential"})
        if self.redirect:
            handler.send_response(302)
            handler.send_header("Location", self.redirect)
            handler.end_headers()
            return
        error_key = (handler.command, url.path)
        pending = self.errors.get(error_key)
        if pending:
            code = pending.pop(0)
            if code:
                return handler.respond(code, {"detail": TOKEN + " sensitive server response"})
        if url.path.startswith("/kube/"):
            result = self.deployments.pop(0) if len(self.deployments) > 1 else self.deployments[0]
            return handler.respond(404 if result is None else 200, result or {})
        if self.oversized:
            return handler.respond(200, {"padding": "x" * roster.MAX_BYTES})
        if self.invalid_json:
            handler.send_response(200)
            handler.end_headers()
            handler.wfile.write(b"not JSON " + TOKEN.encode())
            return
        if url.path == "/scim/Users":
            if handler.command == "GET":
                value = parse.parse_qs(url.query)["filter"][0]
                if not value.startswith("userName eq "):
                    return handler.respond(400, {})
                subject = json.loads(value[len("userName eq "):])
                user = self.users.get(subject)
                users = [user] if user and not user.get("deleted") else []
                if self.invalid_lookup:
                    users = users * 2
                return handler.respond(200, {"Resources": users, "totalResults": len(users)})
            if handler.command == "POST":
                body = handler.body()
                if body.get("schemas") != [roster.USER_SCHEMA]:
                    return handler.respond(400, {})
                subject = body["userName"]
                previous = self.users.get(subject)
                if previous and not previous.get("deleted"):
                    return handler.respond(409, {})
                user = self.add_user(subject)
                if self.create_conflict:
                    self.create_conflict = False
                    return handler.respond(409, {})
                if self.create_response_lost:
                    self.create_response_lost = False
                    return handler.respond(503, {})
                return handler.respond(201, user)
        if url.path == "/scim/Groups/" + parse.quote(self.config["groupId"], safe=""):
            if handler.command == "PATCH":
                body = handler.body()
                if body.get("schemas") != [roster.PATCH_SCHEMA] or len(body.get("Operations", [])) != 1:
                    return handler.respond(400, {})
                operation = body["Operations"][0]
                if operation.get("op") != "replace" or operation.get("path") != "members":
                    return handler.respond(400, {})
                wanted = {member["value"] for member in operation["value"]}
                if not wanted.issubset({user["id"] for user in self.users.values()}):
                    return handler.respond(400, {})
                if not self.ignore_patch:
                    self.members = wanted
            group = {"id": self.config["groupId"]}
            # Match cloud-native's scimGroup `members,omitempty` JSON response.
            if self.members:
                group["members"] = [{"value": value} for value in sorted(self.members)]
            return handler.respond(200, group)
        return handler.respond(404, {})


@contextmanager
def server(fixture):
    class Handler(BaseHTTPRequestHandler):
        def respond(self, status, body):
            raw = json.dumps(body).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/scim+json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def body(self):
            return json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0"))))

        def log_message(self, *args):
            pass

        def do_GET(self):
            fixture.handle(self)

        do_POST = do_PATCH = do_PUT = do_DELETE = do_GET

    httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=httpd.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
    thread.start()
    try:
        yield "http://127.0.0.1:" + str(httpd.server_port)
    finally:
        httpd.shutdown()
        httpd.server_close()
        thread.join()


def run_fixture(fixture, base, logs=None):
    clock = Clock()
    deadline = roster.Deadline(fixture.config["timeoutSeconds"], clock.monotonic, clock.sleep)
    kube = roster.JSONClient(base + "/kube", KUBE_TOKEN, deadline, "Kubernetes API")
    scim = roster.JSONClient(base + "/scim", TOKEN, deadline, "SCIM API")
    reconciler = roster.Reconciler(fixture.config, kube, scim, deadline, (logs if logs is not None else []).append)
    reconciler.run()


class ReconciliationTest(unittest.TestCase):
    def test_first_install_repeat_upgrade_removal_and_empty_roster(self):
        cfg = config()
        fixture = Fixture(cfg)
        existing = fixture.add_user("1001", other_groups=["engineering", "reviewers"])
        with server(fixture) as base:
            run_fixture(fixture, base)
            self.assertEqual(fixture.members, {"1001", "1002"})
            self.assertEqual(existing["otherGroups"], ["engineering", "reviewers"])
            before = list(fixture.events)
            run_fixture(fixture, base)
            self.assertTrue(all(method == "GET" for method, _ in fixture.events[len(before):]))
            cfg["subjects"] = ["1002"]
            run_fixture(fixture, base)
            self.assertEqual(fixture.members, {"1002"})
            self.assertTrue(fixture.users["1001"]["active"])
            cfg["subjects"] = []
            run_fixture(fixture, base)
            self.assertEqual(fixture.members, set())
            self.assertEqual(set(fixture.users), {"1001", "1002"})
            self.assertFalse(any(method in ("PUT", "DELETE") for method, _ in fixture.events))

    def test_quoted_subject_filter_and_prefixed_returned_ids(self):
        subject = 'google/subject "quoted" + & ?'
        cfg = config([subject], prefix="google:")
        fixture = Fixture(cfg)
        with server(fixture) as base:
            run_fixture(fixture, base)
        self.assertEqual(fixture.members, {"google:" + subject})

    def test_waits_for_complete_matching_deployment_before_any_scim_call(self):
        cfg = config()
        fixture = Fixture(cfg)
        wrong_config = deployment(cfg)
        wrong_config["spec"]["template"]["spec"]["containers"][0]["env"][0]["value"] = "{}"
        unobserved = deployment(cfg)
        unobserved["status"]["observedGeneration"] = 3
        extra_old_pod = deployment(cfg)
        extra_old_pod["status"]["replicas"] = 3
        not_ready = deployment(cfg)
        not_ready["status"]["readyReplicas"] = 1
        fixture.deployments = [None, wrong_config, unobserved, extra_old_pod, not_ready, deployment(cfg)]
        with server(fixture) as base:
            run_fixture(fixture, base)
        self.assertTrue(all(path.startswith("/kube/") for _, path in fixture.events[:6]))
        self.assertTrue(fixture.events[6][1].startswith("/scim/"))

    def test_unready_deployment_times_out_without_reading_or_writing_scim(self):
        cfg = config()
        cfg["timeoutSeconds"] = 2
        fixture = Fixture(cfg)
        fixture.deployments[0]["status"]["availableReplicas"] = 0
        with server(fixture) as base, self.assertRaisesRegex(roster.ProvisionError, "timed out"):
            run_fixture(fixture, base)
        self.assertTrue(all(path.startswith("/kube/") for _, path in fixture.events))

    def test_inactive_user_is_not_reactivated_or_granted_membership(self):
        cfg = config(["1001"])
        fixture = Fixture(cfg)
        fixture.add_user("1001", active=False)
        with server(fixture) as base, self.assertRaisesRegex(roster.ProvisionError, "inactive"):
            run_fixture(fixture, base)
        self.assertFalse(fixture.users["1001"]["active"])
        self.assertFalse(any(method != "GET" for method, _ in fixture.events))

    def test_create_conflict_is_resolved_by_subject_lookup(self):
        fixture = Fixture(config(["1001"]))
        fixture.create_conflict = True
        with server(fixture) as base:
            run_fixture(fixture, base)
        self.assertEqual(fixture.members, {"1001"})

    def test_deleted_subject_is_reprovisioned_by_existing_scim_create_behavior(self):
        fixture = Fixture(config(["1001"]))
        user = fixture.add_user("1001", active=False)
        user["deleted"] = True
        with server(fixture) as base:
            run_fixture(fixture, base)
        self.assertTrue(fixture.users["1001"]["active"])
        self.assertEqual(fixture.members, {"1001"})
        self.assertIn(("POST", "/scim/Users"), fixture.events)

    def test_lost_create_response_retries_without_duplicate_users(self):
        fixture = Fixture(config(["1001"]))
        fixture.create_response_lost = True
        with server(fixture) as base:
            run_fixture(fixture, base)
        self.assertEqual(len(fixture.users), 1)
        self.assertEqual(fixture.members, {"1001"})

    def test_transient_api_failures_retry_but_permanent_error_does_not(self):
        fixture = Fixture(config(["1001"]))
        group = "/scim/Groups/" + fixture.config["groupId"]
        fixture.errors[("GET", group)] = [503, 429]
        with server(fixture) as base:
            run_fixture(fixture, base)
        fixture = Fixture(config(["1001"]))
        fixture.errors[("GET", group)] = [403, 200]
        with server(fixture) as base, self.assertRaisesRegex(roster.ProvisionError, "HTTP 403") as caught:
            run_fixture(fixture, base)
        self.assertNotIn(TOKEN, str(caught.exception))
        self.assertEqual(fixture.errors[("GET", group)], [200])
        self.assertFalse(any(method != "GET" for method, _ in fixture.events))

    def test_missing_configured_group_fails_before_creating_users(self):
        fixture = Fixture(config())
        fixture.errors[("GET", "/scim/Groups/" + fixture.config["groupId"])] = [404]
        with server(fixture) as base, self.assertRaisesRegex(roster.ProvisionError, "HTTP 404"):
            run_fixture(fixture, base)
        self.assertFalse(any(method != "GET" for method, _ in fixture.events))

    def test_network_failures_retry_until_deadline_without_logging_exception_details(self):
        clock = Clock()
        deadline = roster.Deadline(1, clock.monotonic, clock.sleep)
        client = roster.JSONClient("http://unused.invalid", TOKEN, deadline, "SCIM API")
        with mock.patch.object(client.opener, "open", side_effect=roster.error.URLError(TOKEN)) as opened:
            with self.assertRaisesRegex(roster.ProvisionError, "timed out") as caught:
                client.call("GET", "/Groups/group")
        self.assertGreater(opened.call_count, 1)
        self.assertNotIn(TOKEN, str(caught.exception))

    def test_mapping_mismatch_and_ambiguous_lookup_do_not_patch_group(self):
        for ambiguous in (False, True):
            with self.subTest(ambiguous=ambiguous):
                fixture = Fixture(config(["1001"]))
                user = fixture.add_user("1001")
                fixture.invalid_lookup = ambiguous
                if not ambiguous:
                    user["id"] = "some-other-issuer:1001"
                with server(fixture) as base, self.assertRaises(roster.ProvisionError):
                    run_fixture(fixture, base)
                self.assertFalse(any(method != "GET" for method, _ in fixture.events))

    def test_membership_write_is_verified_and_server_body_is_not_logged(self):
        fixture = Fixture(config(["1001"]))
        fixture.ignore_patch = True
        logs = []
        with server(fixture) as base, self.assertRaisesRegex(roster.ProvisionError, "verification failed"):
            run_fixture(fixture, base, logs)
        self.assertNotIn(TOKEN, "\n".join(logs))

    def test_redirect_is_not_followed_and_credentials_never_reach_target(self):
        source = Fixture(config())
        target = Fixture(config())
        with server(target) as target_url, server(source) as source_url:
            source.redirect = target_url + "/stolen"
            with self.assertRaisesRegex(roster.ProvisionError, "HTTP 302"):
                run_fixture(source, source_url)
        self.assertEqual(target.events, [])

    def test_http_proxy_environment_is_ignored(self):
        fixture = Fixture(config(["1001"]))
        with server(fixture) as base, mock.patch.dict("os.environ", {"http_proxy": "http://127.0.0.1:1", "HTTP_PROXY": "http://127.0.0.1:1", "NO_PROXY": ""}):
            run_fixture(fixture, base)
        self.assertEqual(fixture.members, {"1001"})

    def test_oversized_or_invalid_response_is_rejected_without_leaking_content(self):
        for field in ("oversized", "invalid_json"):
            with self.subTest(field=field):
                fixture = Fixture(config())
                setattr(fixture, field, True)
                with server(fixture) as base, self.assertRaises(roster.ProvisionError) as caught:
                    run_fixture(fixture, base)
                self.assertNotIn(TOKEN, str(caught.exception))


class ConfigurationTest(unittest.TestCase):
    def test_valid_config_and_explicit_empty_roster(self):
        self.assertEqual(roster.validate_config(config())["subjects"], ["1001", "1002"])
        self.assertEqual(roster.validate_config(config([]))["subjects"], [])

    def test_bad_identity_or_url_is_rejected(self):
        cases = [
            ("subjects", ["1001", "1001"]), ("subjects", [1001]),
            ("subjects", [" user"]), ("subjects", ["bad\nsubject"]),
            ("subjects", ["x" * 1025]), ("subjects", ["é" * 513]),
            ("apiBaseUrl", "http://attacker.example/api/v1/scim/v2"),
            ("apiBaseUrl", "http://name:secret@grpc-api.hermetiq.svc/api/v1/scim/v2"),
            ("apiBaseUrl", "http://grpc-api.hermetiq.svc/api/v1/scim/v2?other=true"),
            ("apiBaseUrl", None), ("apiBaseUrl", "http://[broken"),
            ("timeoutSeconds", False), ("timeoutSeconds", 0),
        ]
        for field, value in cases:
            with self.subTest(field=field, value=value):
                cfg = config()
                cfg[field] = value
                with self.assertRaises(roster.ProvisionError):
                    roster.validate_config(cfg)

    def test_group_binding_and_scim_identity_must_match(self):
        for field in ("expectedScimConfig", "expectedAuthorizationPolicy"):
            cfg = config()
            cfg[field] = {}
            with self.assertRaisesRegex(roster.ProvisionError, "SCIM installation-administrator"):
                roster.validate_config(cfg)
        for field, key in (("expectedScimConfig", "groups"), ("expectedAuthorizationPolicy", "administratorGroups")):
            cfg = config()
            cfg[field][key] = None
            with self.assertRaises(roster.ProvisionError):
                roster.validate_config(cfg)

    def test_token_validation_and_cli_errors_do_not_print_credentials(self):
        with tempfile.TemporaryDirectory() as tmp:
            token = Path(tmp) / "token"
            token.write_text(TOKEN + "\n")
            self.assertEqual(roster.read_token(token), TOKEN)
            token.write_text(TOKEN + " bad")
            with self.assertRaises(roster.ProvisionError) as caught:
                roster.read_token(token)
            self.assertNotIn(TOKEN, str(caught.exception))
            config_file = Path(tmp) / "roster.json"
            config_file.write_text(TOKEN)
            output = io.StringIO()
            with redirect_stderr(output):
                self.assertEqual(roster.main(["--config", str(config_file)]), 1)
            self.assertNotIn(TOKEN, output.getvalue())

    def test_kubernetes_endpoint_requires_in_cluster_ip_and_tls(self):
        self.assertEqual(roster.kube_base_url({"KUBERNETES_SERVICE_HOST": "10.0.0.1"}), "https://10.0.0.1:443")
        self.assertEqual(roster.kube_base_url({"KUBERNETES_SERVICE_HOST": "fd00::1"}), "https://[fd00::1]:443")
        with self.assertRaises(roster.ProvisionError):
            roster.kube_base_url({"KUBERNETES_SERVICE_HOST": "attacker.example"})


if __name__ == "__main__":
    unittest.main()
