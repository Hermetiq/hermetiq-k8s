#!/usr/bin/env python3
"""Bazel credential helper for Hermetiq and Buildbarn signed in with Okta.

It sends the ID token of an Okta native application, issued by the org
authorization server, as a bearer token to the hosts in ALLOWED_HOSTS. Set the
three constants below for your installation (docs/okta.md in hermetiq-k8s).

Run `login` once per machine and approve the displayed code in a browser, or
`login-browser` to sign in through a browser on this machine. Bazel invokes
`get` without user interaction. In CI, set HERMETIQ_API_KEY to a Hermetiq API key
instead of signing in. Only Python's standard library is required.
"""

import base64
import contextlib
import fcntl
import hashlib
import http.server
import json
import math
import os
from pathlib import Path
import re
import secrets
import stat
import sys
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.parse import parse_qs, urlencode, urlparse
from urllib.request import Request, urlopen
import webbrowser


# Your Okta org, the native application's client ID, and the Buildbarn and BEP
# hosts that receive the token.
ISSUER = "https://<org>.okta.com"
CLIENT_ID = "<bazel-client-id>"
ALLOWED_HOSTS = frozenset({"bb.<domain>", "bep.<domain>"})

# The native application's registered sign-in redirect. Okta matches it
# exactly, port included.
LOOPBACK_PORT = 8765
DISCOVERY_URL = ISSUER + "/.well-known/openid-configuration"
DEVICE_GRANT = "urn:ietf:params:oauth:grant-type:device_code"
# The org authorization server adds the application's groups claim only when
# the groups scope is requested; offline_access returns a refresh token.
LOGIN_SCOPES = "openid email profile groups offline_access"
LOGIN_TIMEOUT_SECONDS = 180
# Bazel caches a helper's answer for --credential_helper_cache_duration (30
# minutes by default), so a token must outlive that cache. Okta's ID tokens
# last an hour: refresh once fewer than 40 minutes remain, which leaves 10
# minutes of margin over the default cache.
REFRESH_BEFORE_SECONDS = 40 * 60
API_KEY = re.compile(r"hmq_[0-9a-f]{32}_[0-9a-f]{64}")


class HelperError(Exception):
    pass


def credential_path():
    config_home = Path(os.environ.get("XDG_CONFIG_HOME", "~/.config")).expanduser()
    host = urlparse(ISSUER).hostname or "okta"
    return config_home / "hermetiq" / host / f"bazel-{CLIENT_ID}.json"


def private_directory(path):
    path.mkdir(parents=True, mode=0o700, exist_ok=True)
    info = path.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise HelperError(f"Credential directory must be owned by you with mode 0700: {path}")


@contextlib.contextmanager
def credential_lock(path):
    private_directory(path.parent)
    flags = os.O_CREAT | os.O_RDWR | getattr(os, "O_NOFOLLOW", 0)
    fd = os.open(str(path) + ".lock", flags, 0o600)
    try:
        info = os.fstat(fd)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
            raise HelperError("Credential lock file must be owned by you with mode 0600")
        fcntl.flock(fd, fcntl.LOCK_EX)
        yield
    finally:
        fcntl.flock(fd, fcntl.LOCK_UN)
        os.close(fd)


def read_credentials(path):
    try:
        fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    except FileNotFoundError:
        raise HelperError("No Okta login found. Run this helper with `login` first.") from None
    with os.fdopen(fd, "r", encoding="utf-8") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
            raise HelperError("Credential file must be owned by you with mode 0600")
        credentials = json.load(stream)
    if not isinstance(credentials, dict) or not isinstance(credentials.get("refresh_token"), str):
        raise HelperError("Invalid credential file. Run `login` again.")
    return credentials


def save_credentials(path, credentials):
    private_directory(path.parent)
    temporary = None
    try:
        with tempfile.NamedTemporaryFile("w", encoding="utf-8", dir=path.parent, delete=False) as stream:
            temporary = Path(stream.name)
            os.fchmod(stream.fileno(), 0o600)
            json.dump(credentials, stream)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        if temporary is not None:
            temporary.unlink(missing_ok=True)


def token_claims(token, nonce=None):
    try:
        payload = token.split(".")[1]
        claims = json.loads(base64.urlsafe_b64decode(payload + "=" * (-len(payload) % 4)))
    except (IndexError, ValueError, TypeError):
        raise HelperError("Okta returned an invalid ID token") from None
    audience = claims.get("aud")
    if claims.get("iss") != ISSUER or CLIENT_ID not in (audience if isinstance(audience, list) else [audience]):
        raise HelperError("Okta ID token has the wrong issuer or audience")
    if not isinstance(claims.get("exp"), (int, float)) or not math.isfinite(claims["exp"]) or claims["exp"] <= time.time():
        raise HelperError("Okta ID token is expired")
    if nonce is not None and claims.get("nonce") != nonce:
        raise HelperError("Okta ID token has the wrong login nonce")
    return claims


_discovery = None


def discovery():
    global _discovery
    if _discovery is None:
        try:
            with urlopen(DISCOVERY_URL, timeout=15) as response:
                result = json.load(response)
        except (HTTPError, URLError, ValueError) as error:
            raise HelperError(f"Cannot read Okta discovery: {error}") from None
        if not isinstance(result, dict) or result.get("issuer") != ISSUER:
            raise HelperError("Okta discovery is for a different issuer; check ISSUER")
        for key in ("authorization_endpoint", "token_endpoint"):
            if not isinstance(result.get(key), str) or not result[key].startswith(ISSUER + "/"):
                raise HelperError(f"Okta discovery has no usable {key}")
        _discovery = result
    return _discovery


def exchange_token(fields, previous_refresh_token=None):
    request = Request(
        discovery()["token_endpoint"],
        data=urlencode({"client_id": CLIENT_ID, **fields}).encode("ascii"),
        headers={"Content-Type": "application/x-www-form-urlencoded"},
    )
    try:
        with urlopen(request, timeout=15) as response:
            result = json.load(response)
    except HTTPError as error:
        raise HelperError(f"Okta token request failed (HTTP {error.code}); run `login` again if the session expired") from None
    except URLError as error:
        raise HelperError(f"Cannot reach Okta token endpoint: {error.reason}") from None
    return credentials_from_response(result, previous_refresh_token)


def credentials_from_response(result, previous_refresh_token=None):
    if not isinstance(result, dict) or not isinstance(result.get("id_token"), str):
        raise HelperError("Okta did not return an ID token")
    # Okta returns the same or a rotated refresh token, depending on the
    # application's refresh token setting; keep the previous one if absent.
    refresh_token = result.get("refresh_token") or previous_refresh_token
    if not isinstance(refresh_token, str) or not refresh_token:
        raise HelperError("Okta did not return a refresh token; allow the Refresh Token grant on the application")
    return {"id_token": result["id_token"], "refresh_token": refresh_token}


def start_device_authorization():
    endpoint = discovery().get("device_authorization_endpoint")
    if not isinstance(endpoint, str) or not endpoint.startswith(ISSUER + "/"):
        raise HelperError("Okta does not advertise a device authorization endpoint; use login-browser")
    request = Request(
        endpoint,
        data=urlencode({"client_id": CLIENT_ID, "scope": LOGIN_SCOPES}).encode("ascii"),
        headers={"Content-Type": "application/x-www-form-urlencoded"},
    )
    try:
        with urlopen(request, timeout=15) as response:
            result = json.load(response)
    except HTTPError as error:
        raise HelperError(f"Okta device login request failed (HTTP {error.code})") from None
    except (URLError, ValueError) as error:
        raise HelperError(f"Cannot start Okta device login: {error}") from None
    required = ("device_code", "user_code", "verification_uri")
    if not isinstance(result, dict) or any(not isinstance(result.get(key), str) or not result[key] for key in required):
        raise HelperError("Okta returned an invalid device login response")
    expiry = result.get("expires_in")
    interval = result.get("interval", 5)
    if not isinstance(expiry, (int, float)) or not math.isfinite(expiry) or expiry <= 0:
        raise HelperError("Okta returned an invalid device login expiry")
    if not isinstance(interval, (int, float)) or not math.isfinite(interval) or interval <= 0:
        raise HelperError("Okta returned an invalid device login polling interval")
    return result


def poll_device_token(device_code):
    request = Request(
        discovery()["token_endpoint"],
        data=urlencode({"client_id": CLIENT_ID, "grant_type": DEVICE_GRANT, "device_code": device_code}).encode("ascii"),
        headers={"Content-Type": "application/x-www-form-urlencoded"},
    )
    try:
        with urlopen(request, timeout=15) as response:
            return credentials_from_response(json.load(response))
    except HTTPError as error:
        try:
            result = json.load(error)
        except ValueError:
            raise HelperError(f"Okta device token request failed (HTTP {error.code})") from None
        reason = result.get("error") if isinstance(result, dict) else None
        if reason in ("authorization_pending", "slow_down"):
            return reason
        detail = result.get("error_description") if isinstance(result, dict) else None
        message = reason or f"HTTP {error.code}"
        raise HelperError(f"Okta device login failed: {message}" + (f" ({detail})" if detail else "")) from None
    except (URLError, ValueError) as error:
        raise HelperError(f"Cannot poll Okta device login: {error}") from None


def login():
    authorization = start_device_authorization()
    uri = authorization.get("verification_uri_complete") or authorization["verification_uri"]
    print(f"Open this URL in a browser: {uri}", file=sys.stderr)
    print(f"Enter this code if prompted: {authorization['user_code']}", file=sys.stderr)
    interval = max(1, int(authorization.get("interval", 5)))
    deadline = time.monotonic() + authorization["expires_in"]
    while time.monotonic() < deadline:
        time.sleep(min(interval, max(0, deadline - time.monotonic())))
        if time.monotonic() >= deadline:
            break
        result = poll_device_token(authorization["device_code"])
        if result == "authorization_pending":
            continue
        if result == "slow_down":
            interval += 5
            continue
        token_claims(result["id_token"])
        path = credential_path()
        with credential_lock(path):
            save_credentials(path, result)
        print(f"Okta sign-in saved to {path}", file=sys.stderr)
        return
    raise HelperError("Okta device login timed out; run `login` again")


def login_browser():
    state = secrets.token_urlsafe(32)
    nonce = secrets.token_urlsafe(32)
    verifier = secrets.token_urlsafe(64)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode("ascii")).digest()).rstrip(b"=").decode("ascii")
    callback = {}

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            parsed = urlparse(self.path)
            if parsed.path != "/callback":
                self.send_error(404)
                return
            values = parse_qs(parsed.query)
            if values.get("state") != [state]:
                self.send_error(400, "Invalid login state")
                return
            callback["code"] = values.get("code", [None])[0]
            callback["error"] = values.get("error", [None])[0]
            callback["error_description"] = values.get("error_description", [None])[0]
            body = b"Okta sign-in complete. You can return to the terminal."
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_args):
            pass

    with http.server.HTTPServer(("127.0.0.1", LOOPBACK_PORT), Handler) as server:
        redirect_uri = f"http://localhost:{LOOPBACK_PORT}/callback"
        url = discovery()["authorization_endpoint"] + "?" + urlencode({
            "client_id": CLIENT_ID,
            "redirect_uri": redirect_uri,
            "response_type": "code",
            "scope": LOGIN_SCOPES,
            "state": state,
            "nonce": nonce,
            "code_challenge": challenge,
            "code_challenge_method": "S256",
        })
        print("Opening Okta sign-in in your browser...", file=sys.stderr)
        if not webbrowser.open(url):
            print(f"Open this URL in your browser: {url}", file=sys.stderr)
        deadline = time.monotonic() + LOGIN_TIMEOUT_SECONDS
        while "code" not in callback and "error" not in callback and time.monotonic() < deadline:
            server.timeout = min(1, max(0, deadline - time.monotonic()))
            server.handle_request()

    if callback.get("error"):
        detail = f" ({callback['error_description']})" if callback.get("error_description") else ""
        raise HelperError(f"Okta sign-in failed: {callback['error']}{detail}")
    if not callback.get("code"):
        raise HelperError("Okta sign-in timed out; run `login` again")
    credentials = exchange_token({
        "grant_type": "authorization_code",
        "code": callback["code"],
        "redirect_uri": redirect_uri,
        "code_verifier": verifier,
    })
    token_claims(credentials["id_token"], nonce=nonce)
    path = credential_path()
    with credential_lock(path):
        save_credentials(path, credentials)
    print(f"Okta sign-in saved to {path}", file=sys.stderr)


def environment_api_key():
    api_key = os.environ.get("HERMETIQ_API_KEY", "").strip()
    # Never fall back from a bad key: the job would use another credential.
    if api_key and not API_KEY.fullmatch(api_key):
        raise HelperError("HERMETIQ_API_KEY isn't a complete Hermetiq API key; copy the whole key, which starts with hmq_")
    return api_key


def print_api_key(api_key):
    json.dump({"headers": {"x-hermetiq-api-key": [api_key]}}, sys.stdout)
    sys.stdout.write("\n")


def get():
    raw = sys.stdin.buffer.read()
    if not raw.strip():
        # A script that uploads to Hermetiq may give no URI. Only a key answers that.
        api_key = environment_api_key()
        if api_key:
            print_api_key(api_key)
            return
    try:
        request = json.loads(raw)
    except (ValueError, TypeError):
        raise HelperError("Bazel sent invalid credential-helper JSON") from None
    uri_value = request.get("uri") if isinstance(request, dict) else None
    uri = urlparse(uri_value) if isinstance(uri_value, str) else None
    if uri is None or uri.scheme not in ("grpcs", "https") or uri.hostname not in ALLOWED_HOSTS:
        raise HelperError("This helper only provides credentials for the hosts in ALLOWED_HOSTS")
    api_key = environment_api_key()
    if api_key:
        print_api_key(api_key)
        return
    path = credential_path()
    with credential_lock(path):
        credentials = read_credentials(path)
        token = credentials.get("id_token")
        try:
            claims = token_claims(token) if isinstance(token, str) else None
        except HelperError:
            claims = None
        if claims is None or claims["exp"] <= time.time() + REFRESH_BEFORE_SECONDS:
            credentials = exchange_token({
                "grant_type": "refresh_token",
                "refresh_token": credentials["refresh_token"],
                "scope": LOGIN_SCOPES,
            }, previous_refresh_token=credentials["refresh_token"])
            token_claims(credentials["id_token"])
            save_credentials(path, credentials)
            token = credentials["id_token"]
    # expires caps Bazel's cache at the token's own expiry where Bazel supports it.
    expires = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(token_claims(token)["exp"]))
    json.dump({"headers": {"Authorization": ["Bearer " + token]}, "expires": expires}, sys.stdout)
    sys.stdout.write("\n")


def logout():
    path = credential_path()
    with credential_lock(path):
        path.unlink(missing_ok=True)
    print("Okta Bazel login removed", file=sys.stderr)


def main():
    if len(sys.argv) != 2 or sys.argv[1] not in ("login", "login-browser", "get", "logout"):
        print(f"Usage: {sys.argv[0]} {{login|login-browser|get|logout}}", file=sys.stderr)
        return 2
    try:
        {"login": login, "login-browser": login_browser, "get": get, "logout": logout}[sys.argv[1]]()
    except (HelperError, OSError, ValueError) as error:
        print(f"Okta Bazel helper: {error}", file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        print("Okta Bazel helper: sign-in cancelled", file=sys.stderr)
        return 130
    return 0


if __name__ == "__main__":
    sys.exit(main())
