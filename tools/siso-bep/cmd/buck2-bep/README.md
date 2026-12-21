# buck2-bep

`buck2-bep` runs a [Buck2](https://buck2.build/) build and reports it to Hermetiq as Build Event Protocol (BEP) events. Bazel sends BEP on its own; Buck2 doesn't. With `buck2-bep`, a Buck2 build shows up in Hermetiq like a Bazel build: build history, targets, remote-execution and cache counts, a timeline with the critical path, and Barn Owl.

```text
buck2-bep
 ├─ 1. Before the build:  read Buck2's remote execution settings, send "invocation started"
 ├─ 2. Start Buck2:       set BUCK_WRAPPER_UUID, add --event-log and --build-report
 ├─ 3. While it runs:     stream console output
 ├─ 4. After it exits:    read Buck2's files, send targets, tests, metrics, profile, result
 └─ 5. Finish:            send "invocation finished", exit with Buck2's own exit code
```

## Install

```bash
go install github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/cmd/buck2-bep@latest
```

It needs Go 1.26 or later to build, and has no runtime dependencies. It is in the same Go module as [`siso-bep`](../../README.md), which does this for Siso, because they share most of their code.

## Use

In `.buckconfig` or `.buckconfig.local`, set the instance name to your Hermetiq project ID. Hermetiq uses it to match remote actions to the build:

```ini
[buck2_re_client]
engine_address = <your Buildbarn address>:443
action_cache_address = <your Buildbarn address>:443
cas_address = <your Buildbarn address>:443
instance_name = <project ID>
```

Buck2 also accepts a single `address` instead of the three addresses.

Then put `buck2-bep` and its flags in front of the build command, followed by `--`:

```bash
buck2-bep --bes_backend=grpcs://<your Hermetiq BEP endpoint> --project=<project ID> \
  --credential_helper=/path/to/credential-helper -- \
  buck2 build //...
```

The build exits with Buck2's exit code. If Hermetiq can't be reached when the build starts, `buck2-bep` logs it and runs the build without reporting.

It reports `build`, `test`, `run`, `install` and `bxl`.

The credential helper is only for `buck2-bep` itself. Buck2 doesn't support one, and takes its credentials from `http_headers` in `[buck2_re_client]`.

The flags are those of [`siso-bep`](../../README.md#use), except `--no_frontend`.

## What it reports

- **Invocation started**, before Buck2 runs, so the build exists in Hermetiq before the first remote action arrives. Buck2 sends the ID in `BUCK_WRAPPER_UUID` to Buildbarn as the REAPI `tool_invocation_id`. If the variable is already set, `buck2-bep` uses that ID.
- **While the build runs:** console output as Progress events.
- **After the build**, from the files Buck2 writes:
  - Event log: one step per action, with its queue, input fetch, execution and upload time. Becomes a target per Buck2 target, BuildMetrics (remote, local and cache-hit counts), the critical path, and a Bazel-format trace profile uploaded to Buildbarn's CAS.
  - Event log of `buck2 test`: a result for each test target, with its status, duration, exit code and which test cases failed. The logs of tests that didn't pass are uploaded to the CAS, up to 100 for each build. If Buck2 ran a target's tests with more than one command, each command is reported as a shard.
  - Build report: whether each requested target was built, and why not.
- **Finished**, with the build's result. As with `bazel run`, the exit code of a program started by `buck2 run` isn't part of it.

Labels are written the way Bazel writes them: `root//app:main` is reported as `//app:main`, and `prelude//a:b` as `@prelude//a:b`.

The command line is part of the report. Values of `-c` settings whose name contains `header`, `token`, `secret`, `passw`, `credential`, `api_key` or `private_key` are replaced with `REDACTED`.

If you pass your own `--event-log`, its name must end in `.json-lines` or `.json-lines.gz`, and the file must not exist yet.

Tested with Buck2 `2026-12-10-9f6389dc`.
