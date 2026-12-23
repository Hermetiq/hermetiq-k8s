# buck2-bep

`buck2-bep` runs a [Buck2](https://buck2.build/) build and reports it to Hermetiq as Build Event Protocol (BEP) events. Bazel sends BEP on its own; Buck2 doesn't. With `buck2-bep`, a Buck2 build shows up in Hermetiq like a Bazel build: build history, targets, remote-execution and cache counts, a timeline with the critical path, and Barn Owl.

> **Experimental.** Tested on Linux with Buck2 `2026-12-10-9f6389dc`. `buck2-bep` reads Buck2's event log, whose format can change between Buck2 releases. See [Known limitations](#known-limitations).

```text
buck2-bep
 ├─ 1. Before the build:  read Buck2's remote execution settings, send "invocation started"
 ├─ 2. Start Buck2:       set BUCK_WRAPPER_UUID, add --event-log and --build-report
 ├─ 3. While it runs:     stream console output
 ├─ 4. After it exits:    read Buck2's files, send targets, tests, metrics, profile, result
 └─ 5. Finish:            send "invocation finished", then exit with Buck2's exit code,
                          or start the program for "buck2 run"
```

## Install

```bash
go install github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep@latest
```

Pin a release in scripts and CI, for example `@v0.1.0` (git tag `tools/buck2-bep/v0.1.0`). It needs Go 1.26 or later to build, and has no runtime dependencies.

## Use

In `.buckconfig` or `.buckconfig.local`, set the instance name to your Hermetiq project ID. Hermetiq uses it to match remote actions to the build:

```ini
[buck2_re_client]
engine_address = <your Buildbarn address>:443
action_cache_address = <your Buildbarn address>:443
cas_address = <your Buildbarn address>:443
instance_name = <project ID>
http_headers = x-hermetiq-m2m-access-token: $HERMETIQ_TOKEN
```

Buck2 also accepts a single `address` instead of the three addresses. Write addresses without `grpcs://`; `tls = true`, the default, encrypts the connection.

Then put `buck2-bep` and its flags in front of the build command, followed by `--`:

```bash
buck2-bep --bes_backend=grpcs://<your Hermetiq BEP endpoint> --project=<project ID> \
  --credential_helper=/path/to/credential-helper -- \
  buck2 build //...
```

The build exits with Buck2's exit code. If Hermetiq can't be reached when the build starts, `buck2-bep` logs it and runs the build without reporting.

It reports `build`, `test`, `run`, `install` and `bxl`.

For `buck2 run`, the build is reported first and the program starts after that, as with `bazel run`. The program replaces `buck2-bep`, so it can use the terminal, and its exit code is the one you get. Its output isn't sent to Hermetiq.

| Flag | Meaning |
| --- | --- |
| `--bes_backend` | Hermetiq's BEP endpoint: `grpcs://host:port` (TLS) or `grpc://host:port` (plaintext). Empty runs the build without reporting. |
| `--project` | Hermetiq project ID. `instance_name` in `[buck2_re_client]` must be the same ID. |
| `--credential_helper` | Bazel-style credential helper for Hermetiq, the uploads to the CAS, and Buck2's own remote requests (see [Logging in](#logging-in)). Its headers are sent only over TLS, and refreshed when they expire. |
| `--metadata KEY=VALUE` | Build metadata, like Bazel's `--build_metadata`. Repeatable. |
| `--bes_header NAME=VALUE` | Extra request header. Repeatable. |
| `--all_actions` | Report every action, not only failed ones. Hermetiq keeps successful actions only for projects that enable it. |
| `--no_profile` | Skip the trace profile upload. Hermetiq's timeline and per-action timing need it. |
| `--results_url` | Printed with the invocation ID appended, as a link to the build. |
| `--flush_timeout` | How long to wait for Hermetiq after the build finishes (default 60s). |
| `--user` | Sent as `x-forwarded-user`, for endpoints that trust a forwarded identity. |

### Logging in

With `--credential_helper`, `buck2-bep` logs in both itself and Buck2 with a [Bazel credential helper](https://github.com/EngFlow/credential-helper-spec).

Buck2 can't run a credential helper. It sends the headers in `http_headers`, and replaces each `$VAR` in them with that variable from the environment its daemon started with. The daemon keeps that value for as long as it runs. So `buck2-bep`:

1. Runs the helper for the remote execution address, and sets each variable that `http_headers` uses to the value of the helper's header of the same name. A value can have text around the variable, such as `Authorization: Bearer $TOKEN`.
2. Restarts Buck2's daemon with those variables, unless the running daemon is one it started with a token that is still valid for at least 15 minutes. It doesn't restart a daemon that is running other commands.

A token is valid until the helper's `expires` time, or else the `exp` claim of a JWT, or else for 30 minutes, as in Bazel. `buck2-bep` keeps a file for each daemon it started, with only that time in it, in the user's cache directory. It never writes the token.

Other `buck2` commands use the same daemon, and its token, until the daemon stops. `buck2 clean` and `buck2 kill` stop it, so run the next build through `buck2-bep`. A build that outlasts its token fails, because Buck2 can't get a new one while it runs. For builds longer than a token lasts, or to use plain `buck2` and editor plugins, use [the local proxy](#the-local-proxy).

Buck2 doesn't expand `${VAR}`, and ignores `http_headers` given with `-c`. The headers go only to remote addresses with `tls = true`, and the program that `buck2 run` starts doesn't get the variables.

### The local proxy

`buck2-bep proxy` runs on your machine between Buck2 and Buildbarn. Buck2 sends its remote execution calls to the proxy with no credentials. The proxy passes each call on unchanged, and adds the credential helper's current headers to it. It runs the helper again shortly before the token expires, so builds and Buck2's daemon can run for as long as they need to, and every `buck2` command works, not only those run through `buck2-bep`.

Set it up once for each Buildbarn address and project:

```bash
buck2-bep proxy init --upstream=grpcs://<your Buildbarn address>:443 \
  --credential_helper=/path/to/credential-helper --instance_name=<project ID>
buck2-bep proxy service    # Linux: a systemd socket and service; macOS: a launchd agent
```

`service` prints the command that turns the proxy on. The service manager then holds the proxy's port, and starts the proxy only when Buck2 first connects, so it doesn't run until a build needs it.

`init` prints the lines for `.buckconfig`, which replace the Buildbarn addresses and `http_headers`:

```ini
[buck2_re_client]
address = 127.0.0.1:8981
tls = true
tls_ca_certs = $HOME/.config/buck2-bep/proxy/ca.pem
tls_client_cert = $HOME/.config/buck2-bep/proxy/client.pem
instance_name = <project ID>
```

These lines hold no secret, so they can be committed. Run `buck2 kill` once after changing them. Keep using `buck2-bep` in front of builds to report them: it notices the proxy, and reports and uploads to the Buildbarn address behind it. Before each build, it warns if the proxy isn't running.

Buck2 can only reach the proxy over TCP, so any process on the machine can connect to its port, and another user could take the port if nothing holds it. Buck2 and the proxy therefore check each other with certificates:

- `init` creates a CA used only by this proxy, a certificate for the proxy, and one for Buck2, in `~/.config/buck2-bep/proxy/` with mode `0600`.
- Buck2 trusts only that CA for `127.0.0.1`, so it won't send anything to another process on the port.
- The proxy accepts only Buck2's certificate. On Linux, it also refuses connections from other users.

The proxy:

- forwards only to the one `--upstream` address, over TLS with its certificate checked, and won't start with a `grpc://` address;
- drops any credentials a client sends, and passes on only gRPC's own headers and Buck2's request metadata, so Buildbarn sees only the helper's headers;
- listens on loopback only, and exits if its port is taken;
- keeps tokens in memory, and never logs headers, tokens or message contents. It logs failed calls, without their contents;
- runs the helper for one call at a time, waits longer after each failure before running it again, and discards the helper's stderr;
- refuses to start if anyone else can change its configuration, its directory or the helper, or read its keys, as ssh does.
- allows 100 calls at a time on each of Buck2's connections, as Hermetiq's load balancer does, and pings Buildbarn every 30 seconds, as Buck2 does. Calls beyond that wait in Buck2, not in the proxy's memory, and idle connections don't go stale.

The proxy holds each message until Buildbarn takes it, so a large upload costs memory: about 600 MB while Buck2 uploaded 1 GiB at once over a slow uplink. It gives the memory back within a few minutes of going idle.

Running `init` again renews the two certificates, which last a year, and keeps the CA, so Buck2's configuration stays the same. Restart the proxy and run `buck2 kill` afterwards. The proxy warns 30 days before they expire.

| Flag | Meaning |
| --- | --- |
| `--upstream` | Buildbarn's address, as `grpcs://host:port`. |
| `--credential_helper` | Bazel-style credential helper for that address. |
| `--listen` | Loopback address for Buck2 (default `127.0.0.1:8981`). |
| `--dir` | Where the proxy keeps its files (default `~/.config/buck2-bep/proxy`). Use one directory, port and service `--name` per Buildbarn address and project. |
| `--upstream_ca` | PEM file of the CA that Buildbarn's certificate chains to, instead of the system roots. |
| `--connections` | HTTP/2 connections to Buildbarn (default 16). One connection can be reset under a large build's load. |

On a shared CI host, give each job its own `--dir` and port, and remove the directory when the job ends.

## What it reports

- **Invocation started**, before Buck2 runs, so the build exists in Hermetiq before the first remote action arrives. Buck2 sends the ID in `BUCK_WRAPPER_UUID` to Buildbarn as the REAPI `tool_invocation_id`. If the variable is already set, `buck2-bep` uses that ID.
- **While the build runs:** console output as Progress events.
- **After the build**, from the files Buck2 writes:
  - Event log: one step per action, with its queue, input fetch, execution and upload time. Becomes a target per Buck2 target, BuildMetrics (remote, local and cache-hit counts), the critical path, and a Bazel-format trace profile uploaded to Buildbarn's CAS.
  - Event log of `buck2 test`: a result for each test target, with its status, duration, exit code and which test cases failed. The logs of tests that didn't pass are uploaded to the CAS, up to 100 for each build. If Buck2 ran a target's tests with more than one command, each command is reported as a shard.
  - Build report: whether each requested target was built, and why not.
- **Finished**, with the build's result. The exit code of a program started by `buck2 run` isn't part of it.

Labels are written the way Bazel writes them: `root//app:main` is reported as `//app:main`, and `prelude//a:b` as `@prelude//a:b`.

The command line is part of the report. Values of `-c` settings whose name contains `header`, `token`, `secret`, `passw`, `credential`, `api_key` or `private_key` are replaced with `REDACTED`.

If you pass your own `--event-log`, its name must end in `.json-lines` or `.json-lines.gz`, and the file must not exist yet.

## Known limitations

- Remote actions reported by the Buildbarn workers have no target or mnemonic, because Buck2 doesn't send them. They are matched to the build, but not to a target.
- A target built in more than one configuration is reported as one target.
- Test runs have their own results, but aren't in the build's remote, local and cache-hit counts.
- Output files of targets aren't reported.
- `buck2-bep` captures Buck2's console output, so Buck2 prints plain lines instead of its interactive console.
- `buck2 run` doesn't accept `--chdir` from an `@argfile`. Put it on the command line.
- Windows isn't supported.
- The proxy checks which user is connecting only on Linux. Elsewhere, only the client certificate decides.

## Develop

```bash
go vet ./...
go test ./...
```

`pb/` holds Go code generated from Bazel's BEP protos in `proto/` (Apache 2.0, © The Bazel Authors; each file notes what was changed). Regenerate it with `buf generate` from this directory.
