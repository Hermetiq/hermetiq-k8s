#!/usr/bin/env python3
"""Reconcile a Helm-owned administrator group through Hermetiq's SCIM API."""

import argparse
import http.client
import ipaddress
import json
import os
from pathlib import Path
import re
import ssl
import sys
import time
from urllib import error, parse, request


MAX_BYTES = 1 << 20
USER_SCHEMA = "urn:ietf:params:scim:schemas:core:2.0:User"
PATCH_SCHEMA = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
SERVICE_ACCOUNT = Path("/var/run/secrets/kubernetes.io/serviceaccount")


class ProvisionError(Exception):
    """An operator-facing error whose text contains no credentials or response body."""


class HTTPFailure(ProvisionError):
    def __init__(self, label, status):
        super().__init__(f"{label} rejected request (HTTP {status})")
        self.status = status


class Deadline:
    def __init__(self, seconds, clock=time.monotonic, sleep=time.sleep):
        self.clock, self.sleep = clock, sleep
        self.end = clock() + seconds

    def remaining(self):
        left = self.end - self.clock()
        if left <= 0:
            raise ProvisionError("administrator roster reconciliation timed out")
        return left

    def pause(self, seconds):
        self.sleep(min(seconds, self.remaining()))


class NoRedirect(request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        # Never send either bearer credential to another URL, even on same-host redirects.
        return None


class JSONClient:
    def __init__(self, base_url, token, deadline, label, context=None):
        self.base_url = base_url.rstrip("/")
        self.token, self.deadline, self.label = token, deadline, label
        self.opener = request.build_opener(
            request.ProxyHandler({}), NoRedirect(), request.HTTPSHandler(context=context)
        )

    def call(self, method, path, payload=None, allowed=(200,)):
        if not path.startswith("/") or path.startswith("//"):
            raise ProvisionError("invalid internal API path")
        data = None if payload is None else json.dumps(payload).encode("utf-8")
        if data is not None and len(data) > MAX_BYTES:
            raise ProvisionError("SCIM request exceeds the size limit")
        retry_delay = 0.25
        while True:
            req = request.Request(
                self.base_url + path,
                data=data,
                method=method,
                headers={
                    "Authorization": "Bearer " + self.token,
                    "Accept": "application/json",
                    "Content-Type": "application/scim+json",
                },
            )
            try:
                with self.opener.open(req, timeout=min(10, self.deadline.remaining())) as response:
                    status = response.status
                    raw = bytearray()
                    while True:
                        self.deadline.remaining()
                        chunk = response.read1(min(65536, MAX_BYTES + 1 - len(raw)))
                        if not chunk:
                            break
                        raw.extend(chunk)
                        if len(raw) > MAX_BYTES:
                            raise ProvisionError(f"{self.label} response exceeds the size limit")
            except error.HTTPError as exc:
                status = exc.code
                exc.close()
                if status in allowed:
                    return status, None
                if status != 429 and not 500 <= status <= 599:
                    raise HTTPFailure(self.label, status) from None
            except (error.URLError, TimeoutError, ConnectionError, http.client.HTTPException):
                # Error strings can contain URLs or server-controlled data. Do not log them.
                pass
            else:
                if status not in allowed:
                    raise HTTPFailure(self.label, status)
                try:
                    body = json.loads(raw)
                except (ValueError, UnicodeError, RecursionError):
                    raise ProvisionError(f"{self.label} returned invalid JSON") from None
                if not isinstance(body, dict):
                    raise ProvisionError(f"{self.label} returned an invalid response object")
                return status, body
            self.deadline.pause(retry_delay)
            retry_delay = min(retry_delay * 2, 3)


def identity_value(value, allow_empty=False):
    return (
        isinstance(value, str)
        and (allow_empty or bool(value))
        and value == value.strip()
        and len(value.encode("utf-8")) <= 1024
        and not any(ord(char) < 32 or ord(char) == 127 for char in value)
    )


def validate_config(config):
    required = {
        "apiBaseUrl", "namespace", "deployment", "issuer", "userIdPrefix", "groupId",
        "subjects", "expectedScimConfig", "expectedAuthorizationPolicy", "timeoutSeconds",
    }
    if not isinstance(config, dict) or set(config) != required:
        raise ProvisionError("invalid administrator roster configuration keys")
    for name in ("namespace", "deployment"):
        if not isinstance(config[name], str) or not re.fullmatch(r"[a-z0-9](?:[-a-z0-9.]*[a-z0-9])?", config[name]):
            raise ProvisionError(f"invalid {name} in administrator roster configuration")
    for name in ("issuer", "groupId"):
        if not identity_value(config[name]):
            raise ProvisionError(f"invalid {name} in administrator roster configuration")
    if not identity_value(config["userIdPrefix"], allow_empty=True):
        raise ProvisionError("invalid identity prefix")
    if not isinstance(config["apiBaseUrl"], str):
        raise ProvisionError("invalid SCIM URL")
    try:
        url = parse.urlsplit(config["apiBaseUrl"])
        port = url.port
    except ValueError:
        raise ProvisionError("invalid SCIM URL") from None
    expected_host = config["deployment"] + "." + config["namespace"] + ".svc"
    if (
        url.scheme != "http" or url.hostname not in (expected_host, expected_host + ".cluster.local")
        or url.username is not None or url.password is not None or port not in (None, 80)
        or url.path != "/api/v1/scim/v2" or url.query or url.fragment
    ):
        raise ProvisionError("SCIM URL must name this release's internal API Service")
    subjects = config["subjects"]
    if (
        not isinstance(subjects, list) or len(subjects) > 1000
        or any(not identity_value(subject) for subject in subjects)
        or len(set(subjects)) != len(subjects)
        or any(not identity_value(config["userIdPrefix"] + subject) for subject in subjects)
    ):
        raise ProvisionError("subjects must be distinct, valid stable identity strings")
    timeout = config["timeoutSeconds"]
    if type(timeout) is not int or not 1 <= timeout <= 3600:
        raise ProvisionError("timeoutSeconds must be between 1 and 3600")
    scim = config["expectedScimConfig"]
    policy = config["expectedAuthorizationPolicy"]
    if (
        not isinstance(scim, dict) or scim.get("issuer") != config["issuer"]
        or scim.get("userIdPrefix") != config["userIdPrefix"]
        or not isinstance(scim.get("groups"), list)
        or not any(isinstance(group, dict) and group.get("id") == config["groupId"] for group in scim.get("groups", []))
        or not isinstance(policy, dict) or policy.get("mode") != "enforced"
        or not isinstance(policy.get("administratorGroups"), list)
        or {"issuer": config["issuer"], "group": config["groupId"], "source": "scim"} not in policy.get("administratorGroups", [])
    ):
        raise ProvisionError("roster must reference an enabled SCIM installation-administrator group")
    return config


def read_config(path):
    try:
        with Path(path).open("rb") as config_file:
            raw = config_file.read(MAX_BYTES + 1)
        if len(raw) > MAX_BYTES:
            raise ProvisionError("administrator roster configuration exceeds the size limit")
        return validate_config(json.loads(raw))
    except (OSError, ValueError, TypeError, UnicodeError, RecursionError):
        raise ProvisionError("cannot read a valid administrator roster configuration") from None


def read_token(path, minimum=32):
    try:
        with Path(path).open("rb") as token_file:
            raw = token_file.read(4097)
        token = raw.decode("ascii").strip()
    except (OSError, UnicodeError):
        raise ProvisionError("cannot read the mounted provisioning credential") from None
    if len(raw) > 4096 or len(token) < minimum or any(char.isspace() or ord(char) < 32 for char in token):
        raise ProvisionError("mounted provisioning credential has an invalid format")
    return token


def kube_base_url(environ):
    host = environ.get("KUBERNETES_SERVICE_HOST", "")
    port = environ.get("KUBERNETES_SERVICE_PORT_HTTPS", environ.get("KUBERNETES_SERVICE_PORT", "443"))
    try:
        address = ipaddress.ip_address(host)
        if address.version == 6:
            host = "[" + host + "]"
        if not 1 <= int(port) <= 65535:
            raise ValueError()
    except ValueError:
        raise ProvisionError("invalid Kubernetes Service endpoint") from None
    return "https://" + host + ":" + port


def deployment_ready(deployment, config):
    spec, status = deployment.get("spec", {}), deployment.get("status", {})
    desired = spec.get("replicas", 1)
    if type(desired) is not int or desired < 1:
        raise ProvisionError("administrator provisioning requires at least one API replica")
    containers = spec.get("template", {}).get("spec", {}).get("containers", [])
    api = next((container for container in containers if container.get("name") == "api"), {})
    env = {item.get("name"): item.get("value") for item in api.get("env", [])}
    for name, expected in (
        ("SCIM_CONFIG", config["expectedScimConfig"]),
        ("PROJECT_AUTHORIZATION_CONFIG", config["expectedAuthorizationPolicy"]),
    ):
        try:
            if json.loads(env.get(name, "")) != expected:
                return False
        except (ValueError, TypeError):
            return False
    generation = deployment.get("metadata", {}).get("generation")
    return (
        type(generation) is int and generation > 0
        and status.get("observedGeneration", 0) >= generation
        and all(status.get(key, 0) == desired for key in ("replicas", "updatedReplicas", "readyReplicas", "availableReplicas"))
    )


class Reconciler:
    def __init__(self, config, kube, scim, deadline, log=print):
        self.config, self.kube, self.scim = config, kube, scim
        self.deadline, self.log = deadline, log

    def wait_for_api(self):
        path = "/apis/apps/v1/namespaces/" + parse.quote(self.config["namespace"], safe="")
        path += "/deployments/" + parse.quote(self.config["deployment"], safe="")
        self.log("waiting for the configured API deployment to finish rolling out")
        while True:
            status, deployment = self.kube.call("GET", path, allowed=(200, 404))
            if status == 200 and deployment_ready(deployment, self.config):
                return
            self.deadline.pause(1)

    def group_members(self):
        _, group = self.scim.call("GET", "/Groups/" + parse.quote(self.config["groupId"], safe=""))
        # Hermetiq's SCIM response omits members when a configured group is empty.
        members = group.get("members", [])
        if group.get("id") != self.config["groupId"] or not isinstance(members, list):
            raise ProvisionError("SCIM returned an unexpected administrator group")
        ids = []
        for member in members:
            if not isinstance(member, dict) or not identity_value(member.get("value")):
                raise ProvisionError("SCIM returned an invalid group membership")
            ids.append(member["value"])
        if len(set(ids)) != len(ids):
            raise ProvisionError("SCIM returned duplicate group members")
        return set(ids)

    def lookup_user(self, subject):
        query = parse.urlencode({"filter": "userName eq " + json.dumps(subject), "count": "2"})
        _, result = self.scim.call("GET", "/Users?" + query)
        users = result.get("Resources")
        if not isinstance(users, list) or result.get("totalResults") != len(users) or len(users) > 1:
            raise ProvisionError("SCIM returned an ambiguous subject lookup")
        return users[0] if users else None

    def user_id(self, subject):
        user = self.lookup_user(subject)
        if user is None:
            status, user = self.scim.call(
                "POST", "/Users", {"schemas": [USER_SCHEMA], "userName": subject, "active": True},
                allowed=(201, 409),
            )
            if status == 409:
                user = self.lookup_user(subject)
                if user is None:
                    raise ProvisionError("SCIM user creation conflicted with another identity")
        if (
            not isinstance(user, dict) or user.get("userName") != subject
            or user.get("id") != self.config["userIdPrefix"] + subject
        ):
            raise ProvisionError("SCIM user does not match the configured stable identity mapping")
        if user.get("active") is not True:
            raise ProvisionError("a requested administrator is inactive; roster provisioning does not reactivate users")
        return user["id"]

    def run(self):
        self.wait_for_api()
        current = self.group_members()
        desired = {self.user_id(subject) for subject in self.config["subjects"]}
        if current == desired:
            self.log(f"administrator roster already matches ({len(desired)} member(s)); no changes")
            return
        self.scim.call(
            "PATCH", "/Groups/" + parse.quote(self.config["groupId"], safe=""),
            {"schemas": [PATCH_SCHEMA], "Operations": [{"op": "replace", "path": "members", "value": [{"value": value} for value in sorted(desired)]}]},
        )
        if self.group_members() != desired:
            raise ProvisionError("administrator group verification failed; check for another membership writer")
        self.log(f"administrator roster reconciled: {len(desired - current)} added, {len(current - desired)} removed, {len(desired)} member(s)")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--config", default="/config/admin-roster/roster.json")
    parser.add_argument("--token-file", default="/config/scim/token")
    args = parser.parse_args(argv)
    try:
        config = read_config(args.config)
        deadline = Deadline(config["timeoutSeconds"])
        scim = JSONClient(config["apiBaseUrl"], read_token(args.token_file), deadline, "SCIM API")
        context = ssl.create_default_context(cafile=str(SERVICE_ACCOUNT / "ca.crt"))
        kube = JSONClient(kube_base_url(os.environ), read_token(SERVICE_ACCOUNT / "token", minimum=1), deadline, "Kubernetes API", context)
        Reconciler(config, kube, scim, deadline).run()
    except ProvisionError as exc:
        print("administrator roster failed: " + str(exc), file=sys.stderr)
        return 1
    except (OSError, ValueError, TypeError, KeyError, AttributeError, RecursionError):
        print("administrator roster failed: invalid runtime configuration or response", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
