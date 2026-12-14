# CI exit codes after a failed build event upload

`bazel-bes-wrapper.sh` runs Bazel in a CI job and, when only the build event
upload failed, exits with the build's own result instead of 38 or 45.

CI jobs run Bazel with `--bes_upload_mode=wait_for_upload_complete`. In that
mode, a failed upload to Hermetiq makes Bazel exit 38 or 45, and that code
replaces the build's own: a passing build, a build failure (1) and failed
tests (3) all come out as 38 or 45. Bazel still writes every event to
`--build_event_json_file` independently of the upload. The wrapper reads
the build's exit code from the `BuildFinished` event in that file.
[CI jobs](../../docs/bazel-client-settings.md#ci-jobs) in the Bazel client
settings explains when Bazel exits 38 or 45.

## Use

Copy the script into the repository and call it in place of `bazel`:

```bash
tools/bazel-bes-wrapper.sh test --config=ci //...
```

Startup options go before the command, in `--name=value` form:

```bash
tools/bazel-bes-wrapper.sh --output_base=/cache/bazel test --config=ci //...
```

The script needs bash and `jq`. It reads these environment variables:

| Variable | Default | Effect |
|---|---|---|
| `BAZEL` | `bazel` | The Bazel binary to run, such as `bazelisk` |
| `HERMETIQ_BEP_JSON_FILE` | unset | Optional path for a copy of the build event JSON file. The last explicit `--build_event_json_file` on the command line takes precedence. |
| `HERMETIQ_BES_STRICT` | unset | `1` never changes the exit code |

The wrapper gives Bazel a private temporary file, even when you request a
retained copy, so it never reads another invocation's result. The copy is
available after Bazel exits. If a `.bazelrc` already names an event file you
want to keep, set `HERMETIQ_BEP_JSON_FILE` to that path; the wrapper's own flag
takes precedence over `.bazelrc` and `--config` settings. Use a distinct path
for each parallel job if you keep the copies. An explicit empty
`--build_event_json_file=` disables recovery for that invocation.

## What it changes

The wrapper changes the exit code only when all of these hold:

- The command is `build`, `test` or `coverage`.
- Bazel exited 38 or 45.
- The event file has a `BuildFinished` event with an integer exit code, read
  with `jq`. Bazel leaves out a code of 0; the wrapper then uses 0 only when
  the event names `SUCCESS`.

Every other code passes through unchanged, and so does 38 or 45 from any
other command. A missing event file, a missing or unreadable `BuildFinished`
event, a failed copy to the requested path, or no `jq` keeps 38 or 45. For
other commands and with `HERMETIQ_BES_STRICT=1`, the wrapper runs Bazel
without adding the event file.

When it changes the code, the wrapper prints one line to standard error that
names both codes:

```text
bazel-bes-wrapper.sh: the build event upload failed (Bazel exit 38); returning the build's own exit code 0.
```

The job then passes or fails on the build alone, so a broken Hermetiq
integration no longer fails it. Watch for that line, or set
`HERMETIQ_BES_STRICT=1` on jobs where a build missing from Hermetiq should
fail the job. The wrapper doesn't shorten `--bes_timeout` or retry the
upload after Bazel exits. A retained file is useful for diagnosis, but isn't
automatically replayed to Hermetiq.

The event file holds every build event, so it grows with the build. With
`--build_event_publish_all_actions` it has one more event for every action.
Set `TMPDIR` to a disk with room for it on large builds. If you request a
copy, budget disk space for both files while the wrapper saves it. Treat
retained files as build logs: they can include build output and metadata.

## Tested with

Bazel 7.4.1, 8.5.0 and 9.2.0 with the upload going to a closed port, and
Bazel 9.2.0 against a publisher that answers `UNAUTHENTICATED`, `UNAVAILABLE`,
`PERMISSION_DENIED` and `INVALID_ARGUMENT`.

Run the wrapper's regression tests from the repository root with
`python3 -B -m unittest discover -s examples/ci`. They need Bash and `jq`, but
do not need a Bazel server or a publisher.
