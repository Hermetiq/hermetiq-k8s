# Bazel Client Settings for Buildbarn and Hermetiq

This page shows how to point Bazel at Hermetiq and Buildbarn: sample
`.bazelrc` files for workstations and CI, the build metadata Hermetiq reads,
and which flags and components each feature needs.

It then covers the flags that decide whether a build survives a storage shard
restart, a frontend rollout, a scheduler restart or a slow Hermetiq publisher.
Bazel's defaults give up within seconds. The defaults and behaviour of those
flags are from Bazel 7.4, 8.0 and 9.0 source; where they differ, the table
says so. The last part covers CI jobs and the exit codes a failed build event
upload produces.

- [Sample .bazelrc](#sample-bazelrc)
- [Build metadata](#build-metadata)
- [Features and what they need](#features-and-what-they-need)
- [Credential helpers](#credential-helpers)
- [Starting point](#starting-point), [Retries](#retries),
  [Timeouts and keepalives](#timeouts-and-keepalives),
  [Cache evictions](#cache-evictions)
- [Finding a cache miss](#finding-a-cache-miss)
- [Build event upload](#build-event-upload)
- [CI jobs](#ci-jobs)
- [Gateways in between](#gateways-in-between)

## Sample .bazelrc

Open the project's **Quickstart** in the dashboard. Step 1 covers credentials.
Where [API keys](api-keys.md#create-and-use-a-key) are enabled, the project
admin can install the secret-free helper at `tools/hermetiq-credential-helper`
once for the team. Otherwise follow your organization's sign-in instructions.

In the updated Quickstart, **Step 2** works with either sign-in method.

1. Download the Python 3.9+ metadata script to `tools/set-build-metadata.py`,
   run `chmod +x tools/set-build-metadata.py` and commit it. Check for an
   existing workspace status command before adding the generated block.
2. **Use Buildbarn remote cache** is selected when the installation has a
   cache endpoint. Clear it for build reporting only, for example if you
   already use a different cache. Without a cache endpoint, Quickstart offers
   reporting only.
3. Keep **Use hermetiq.bazelrc** to save the file at the workspace root.
   The default groups the settings under `--config=hermetiq`. Run a build
   from the workspace root with the command Quickstart shows.

```bash
bazel --bazelrc=hermetiq.bazelrc build --config=hermetiq //...
```

Bazel still reads its default rc files first. To keep the settings in an
existing file, select **Add to .bazelrc**, choose **Copy block** and append it
to the workspace's `.bazelrc`. Omit `--bazelrc=hermetiq.bazelrc` in that case.
If you ungroup the flags, omit `--config=hermetiq` with either file.

The examples below show how to maintain the settings by hand.

Replace `<project-id>` with the project ID and `<your-domain>` with the
`hosts.domainBase` of the Hermetiq and Buildbarn charts. The samples assume
both charts share it, which gives `bep.<your-domain>` for build events,
`bb.<your-domain>` for the Buildbarn frontend and `dashboard.<your-domain>`
for the dashboard.

### Workstations

```bazelrc
# Build events and credentials
build:hermetiq --bes_instance_name=<project-id>
build:hermetiq --bes_backend=grpcs://bep.<your-domain>
build:hermetiq --bes_results_url=https://dashboard.<your-domain>/build/
build:hermetiq --bes_upload_mode=wait_for_upload_complete
build:hermetiq --bes_timeout=600s
build:hermetiq --show_progress_rate_limit=5
build:hermetiq --credential_helper="bep.<your-domain>=%workspace%/tools/hermetiq-credential-helper"
build:hermetiq --credential_helper="bb.<your-domain>=%workspace%/tools/hermetiq-credential-helper"

# Build metadata: repository, branch, commit, role and build user
build:hermetiq --workspace_status_command=$(pwd)/tools/set-build-metadata.py

# Trace profiles with per-action detail
build:hermetiq --generate_json_trace_profile
build:hermetiq --experimental_profile_include_primary_output
build:hermetiq --experimental_profile_include_target_label
build:hermetiq --noslim_profile

# Remote cache, with the retry and timeout settings from "Starting point"
build:hermetiq --remote_instance_name=<project-id>
build:hermetiq --remote_cache=grpcs://bb.<your-domain>
build:hermetiq --remote_retries=12
build:hermetiq --remote_retry_max_delay=60s
build:hermetiq --remote_timeout=600s
build:hermetiq --grpc_keepalive_time=60s

# Personal settings, such as "build --config=hermetiq"
try-import %workspace%/user.bazelrc
```

Bazel runs the workspace status command from the workspace root. The shell
expands `$(pwd)` there. Bazel does not expand `%workspace%` in that flag.
Bazel keeps only the last `--workspace_status_command`. If the workspace
already has one, combine the two scripts before enabling this line. See
[Build metadata](#build-metadata) for what the script reports and how to send
the same keys without it.

### CI

CI jobs use the same block, plus a few settings of their own:

```bazelrc
build:ci --config=hermetiq
# Don't upload commands that build nothing, or that run a binary.
cquery:ci --bes_backend=
aquery:ci --bes_backend=
fetch:ci --bes_backend=
run:ci --bes_backend=
```

Run the job's Bazel commands with `--config=ci` when using the extra block
above. For [API keys](api-keys.md#create-and-use-a-key), use a service
account from **Users** and pass the path to its key in
`HERMETIQ_CREDENTIAL_FILE`. Keep secrets out of Bazel's environment. For
Microsoft Entra ID, see [Developers and CI](entra-id.md#developers-and-ci).
The workspace status script reads the Buildkite and GitHub Actions job
variables to report repository, branch, commit, CI job link and build URL.

To group several invocations into one CI build, generate one UUID per job
attempt and pass it as `--build_request_id` to each build and test. Reruns
need a fresh UUID. This example uses Quickstart's default configuration and
runs in one shell with `uuidgen` installed.

```bash
BUILD_ID=$(uuidgen) || exit 1
bazel --bazelrc=hermetiq.bazelrc build --config=hermetiq //... --build_request_id="${BUILD_ID}"
bazel --bazelrc=hermetiq.bazelrc test --config=hermetiq //... --build_request_id="${BUILD_ID}"
```

If your project groups builds by [build URL](#build-metadata), that setting
determines how the dashboard groups invocations.

[CI jobs](#ci-jobs) explains the upload mode, the timeout, the commands left
out above, and what to do about exit codes 38 and 45.

## Build metadata

Hermetiq reads build metadata from three places in the build event stream:

- `--build_metadata=KEY=VALUE` flags, which Bazel sends in a `BuildMetadata`
  event.
- The workspace status: the keys a `--workspace_status_command` prints, one
  `KEY value` pair per line, plus the ones Bazel adds itself, such as
  `BUILD_USER` and `BUILD_HOST`.
- The environment of the Bazel client, which Bazel reports as `--client_env`
  entries in the canonical command line. Hermetiq reads only a fixed list of
  common CI variables from it.

When more than one source sets the repository, branch, commit or role,
`--build_metadata` wins over the workspace status, and the workspace status
wins over the client environment. Within each row, the first key that has a
value is used. Repository, branch, commit, role, tag, visibility and run ID
keys are matched without regard to case.

| Field | Keys | Read from |
|---|---|---|
| Repository | `STABLE_REPO`, `REPO_URL`, `REPO`, `CI_REPOSITORY`, `BUILD_SCM_REMOTE` | Build metadata, workspace status |
| Branch | `STABLE_BRANCH`, `BRANCH_NAME`, `BRANCH`, `GIT_BRANCH`, `BUILD_SCM_BRANCH`. A value of `HEAD` is skipped. | Build metadata, workspace status |
| Commit | `COMMIT_SHA`, `STABLE_COMMIT_SHA`, `BUILD_SCM_REVISION` | Build metadata, workspace status |
| Role, such as `ci` or `developer` | `ROLE` | Build metadata, workspace status |
| Build host, build user, build timestamp | `BUILD_HOST`, `BUILD_USER`, `BUILD_TIMESTAMP`, in exactly this case | Workspace status |
| Tags | `TAGS`, a comma-separated list of `name=value` pairs, where a bare `name` means `true`; and `TAG_<name>=<value>`. Tag names are stored in lower case. Names that start with `md:` are reserved. | Build metadata |
| Promoted metadata | Any key listed in the project's `promotedMetadataKeys`, stored as an `md:` tag | Build metadata |
| Visibility, run ID, parent run ID | `VISIBILITY`, `RUN_ID`, `PARENT_RUN_ID` | Build metadata |
| CI job, Buildkite | `BUILDKITE_BUILD_URL`, `BUILDKITE_BUILD_ID`, `BUILDKITE_BUILD_NUMBER`, `BUILDKITE_PIPELINE_SLUG`, `BUILDKITE_PIPELINE_NAME`, `BUILDKITE_JOB_ID`, `BUILDKITE_LABEL`, `BUILDKITE_STEP_KEY`, `BUILDKITE_PULL_REQUEST`, `BUILDKITE_REPO` | All three |
| CI job, GitHub Actions | `GITHUB_RUN_ID`, `GITHUB_WORKFLOW`, `GITHUB_JOB`, `GITHUB_REPOSITORY`, `GITHUB_SERVER_URL`, `GITHUB_REF` | All three |
| Build URL | `BUILD_URL`, then `BUILDKITE_BUILD_URL` | All three |

From the client environment, Hermetiq also takes the repository, branch,
commit and build user from common CI variables, such as `GITHUB_REPOSITORY`,
`GITHUB_HEAD_REF`, `GITHUB_REF` (for `refs/heads/` branches), `GITHUB_SHA`,
`BUILDKITE_BRANCH` and `BUILDKITE_COMMIT`, and sets the role to `ci` when `CI`
is set. These values only fill fields that are still empty, and the build
user from Bazel's own `BUILD_USER` takes precedence. Set the keys explicitly
when you want a particular value.

The build URL groups invocations into one build when the project's build ID
mode is `BUILD_URL`. The build ID is the path segment after `/builds/` in the
URL, or the match of the project's `buildUrlBuildIdRegex`.

Hermetiq stores the build metadata and shows it with the build. It masks
`EXPLICIT_COMMAND_LINE` and removes credentials from URLs, but stores other
values as sent, so don't put secrets in build metadata.

### Workspace status or build metadata

Keys whose names start with `STABLE_` are part of Bazel's stable status. When
one changes, Bazel reruns every action that stamps, such as release binaries
built with `--stamp`. `STABLE_REPO` and `STABLE_BRANCH` from the Quickstart
script change whenever the branch does. If that matters for your build, leave
the workspace status command out and send the same keys with
`--build_metadata`, which does not affect stamping. Tags, visibility, run IDs
and promoted keys are read only from `--build_metadata`.

A `.bazelrc` does not expand environment variables, so CI jobs write the
values into a file first. This GitHub Actions step writes a file that the
`.bazelrc` imports with `try-import %workspace%/ci-metadata.bazelrc`:

```yaml
- name: Write Hermetiq build metadata
  run: |
    {
      echo "build --build_metadata=REPO_URL=${GITHUB_SERVER_URL}/${GITHUB_REPOSITORY}"
      echo "build --build_metadata=BRANCH_NAME=${GITHUB_HEAD_REF:-${GITHUB_REF_NAME}}"
      echo "build --build_metadata=COMMIT_SHA=${GITHUB_SHA}"
      echo "build --build_metadata=ROLE=ci"
      echo "build --build_metadata=BUILD_URL=${GITHUB_SERVER_URL}/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}"
      echo "build --build_metadata=GITHUB_SERVER_URL=${GITHUB_SERVER_URL}"
      echo "build --build_metadata=GITHUB_REPOSITORY=${GITHUB_REPOSITORY}"
      echo "build --build_metadata=GITHUB_RUN_ID=${GITHUB_RUN_ID}"
      echo "build \"--build_metadata=GITHUB_WORKFLOW=${GITHUB_WORKFLOW}\""
      echo "build --build_metadata=GITHUB_JOB=${GITHUB_JOB}"
      echo "build --build_metadata=GITHUB_REF=${GITHUB_REF}"
    } > ci-metadata.bazelrc
```

The quotes keep a workflow name with spaces in one value. When Bazel runs in a
container, pass the CI variables into it, for example with `docker run -e`.
The workspace status script and the client environment both read them from
the process that runs Bazel.

## Features and what they need

| Feature | Bazel flags | Server side | Without it |
|---|---|---|---|
| Builds, targets and test results | `--bes_backend`, `--bes_instance_name`, and a credential helper for the build event host | The publisher route | Nothing reaches Hermetiq |
| A link to the build in Bazel's output | `--bes_results_url` | None | Bazel prints no link |
| Repository, branch, commit and role filters | The keys in [Build metadata](#build-metadata) | None | The fields are empty |
| CI job links and build grouping | The CI and build URL keys | The project's build ID mode, for grouping | No CI link; builds are grouped by the build ID Bazel sends |
| Trace profile analysis: action timeline, phases and per-action timing | `--remote_cache`, so that Bazel uploads `command.profile.gz` and reports a `bytestream://` URI for it. `--experimental_profile_include_target_label` and `--experimental_profile_include_primary_output` add per-action detail, and `--noslim_profile` keeps short actions. | A project CAS or ByteStream client that can read that cache, with `bytestreamUriHostAliases` covering the host in the URI | No profile analysis. Hermetiq reads no profile from a `file://` URI. |
| Every action of a build, not only failed ones | The two profile flags above, or `--build_event_publish_all_actions` | The project's Store Successful Actions from BEP setting | Only failed actions are listed |
| Cache hits and misses, and why actions missed | `--execution_log_compact_file=<path>` with Bazel 7.4 or later, and `--remote_cache` | Hermetiq 1.3.0 or later, and a project CAS or ByteStream client that can read that cache | No cache hits or misses for the build |
| Remote execution action data | `--remote_executor` | Hermetiq's Buildbarn chart, with `publisher.trustedCalCidrs` covering its workers | No completed-action data |

A remote cache that is not Hermetiq's Buildbarn chart, such as a standalone
bb-storage, still serves trace profiles and execution logs when Hermetiq can
read it. It does not produce completed-action data. The chart README explains
[per-action detail without remote execution](../charts/hermetiq/README.md#per-action-detail-without-remote-execution),
including its cost, and the server side of
[cache-event analytics](../charts/hermetiq/README.md#cache-event-analytics)
and [Completed Action Logger trust](../charts/hermetiq/README.md#completed-action-logger-trust).

The profile flags make profiles larger, and a larger profile takes longer to
upload at the end of the build. Leave `--build_event_publish_all_actions`
out of the default configuration: it sends one more build event for every
action, and the publisher drops those events unless the project setting is
on.

## Credential helpers

Bazel runs the credential helper for each host it names and reuses the answer.
If the answer includes an `expires` time, Bazel asks again after that time.
Otherwise it reuses the answer for `--credential_helper_cache_duration`, 30
minutes by default.

The Entra helper that Quickstart writes returns `expires`. The default helper
does not, so Bazel keeps its token for 30 minutes. If your identity provider
issues machine tokens that live less than 30 minutes, set
`--credential_helper_cache_duration` below that lifetime, or Bazel sends an
expired token and the build event upload fails.

A helper that returns a Hermetiq API key needs no such setting. Run
`bazel shutdown` after changing the key. See [API keys](api-keys.md).

## Starting point

```bazelrc
build:hermetiq --remote_retries=12
# Bazel 6.2 and later. Older releases reject this flag; leave the line out.
build:hermetiq --remote_retry_max_delay=60s
build:hermetiq --remote_timeout=600s
build:hermetiq --bes_timeout=600s
build:hermetiq --bes_upload_mode=wait_for_upload_complete
# Bazel 8 and earlier send no keepalive pings unless this is set.
build:hermetiq --grpc_keepalive_time=60s
# Send and receive cache blobs zstd-compressed.
build:hermetiq --remote_cache_compression
# Bazel 8 and earlier pass the client's PATH to actions unless this is set.
build:hermetiq --incompatible_strict_action_env
```

| Flag | Default | Starting point | What it bounds |
|---|---|---|---|
| `--remote_retries` | `5` | `12` | Attempts for each failed cache or execution call |
| `--remote_retry_max_delay` | `5s`; the flag exists from Bazel 6.2 | `60s` | Longest wait between two attempts |
| `--remote_timeout` | `60s` | `600s` for clients outside the cluster | One cache call, including a whole `ByteStream` upload or download. Not `Execute`. |
| `--grpc_keepalive_time` | none before Bazel 9.0; `60s` from 9.0 | `60s` | How soon Bazel notices a dead connection under an open call |
| `--grpc_keepalive_timeout` | `20s` | default | How long a keepalive ping may go unanswered |
| `--experimental_remote_cache_eviction_retries` | `0` in Bazel 7; `5` from 8.0 | `5` | Whole-invocation restarts after the cache loses an input or output |
| `--bes_timeout` | `0s`, no limit | `300s`–`600s` | How long Bazel waits for the build event upload to finish |
| `--remote_cache_compression` | off | on | Bytes sent to and from the cache. Blobs under 100 bytes stay uncompressed (`--experimental_remote_cache_compression_threshold`). Every example in [`examples/`](../examples/README.md#latest-validation) passed with it on Buildbarn chart 1.2.0 |
| `--incompatible_strict_action_env` | off before Bazel 9.0; on from 9.0 | on | Whether actions see the client's `PATH` and `LD_LIBRARY_PATH`. With it on, two machines with different `PATH`s produce the same cache keys, so they share hits |

## Retries

Bazel retries a failed remote call after waiting 100 ms, doubles the wait each
time with ±10% jitter, and caps it at `--remote_retry_max_delay`. The total
wait before it gives up:

| `--remote_retries` | `--remote_retry_max_delay` | Total wait |
|---|---|---|
| 3 | `5s` | about 0.7 seconds |
| 5 (default) | `5s` (default) | about 3 seconds |
| 12 | `60s` | about 3.7 minutes |

A storage shard or frontend Pod that restarts takes one to two minutes to
answer again, so the defaults fail the build and 12 retries with a 60-second
cap ride it out. When the backend really is down, each call waits the full
3.7 minutes before it fails.

Before Bazel 6.2 the cap is fixed at 5 seconds, so 12 retries wait about 36
seconds. On those releases, `--remote_retries=30` waits about two minutes.

- Bazel retries `UNAVAILABLE`, `UNKNOWN`, `DEADLINE_EXCEEDED`, `ABORTED`,
  `INTERNAL`, `RESOURCE_EXHAUSTED`, and `CANCELLED` when Bazel did not cancel
  the call itself.
- When retries on an `Execute` call that failed with `UNAVAILABLE` run out,
  Bazel treats the failure as catastrophic and stops the build, even with
  `--keep_going`.
- Each time an `Execute` or `WaitExecution` stream breaks, Bazel uses one
  attempt. A long action that sees several frontend rollouts or connection
  resets can exhaust a small retry count.
- If the scheduler restarts, `WaitExecution` returns `NOT_FOUND`, and Bazel
  submits the action again. That also uses an attempt. A planned restart avoids
  this with [scheduler handover](scheduler-handover.md), the default.
- An action that hits its own timeout is not retried, so a higher retry count
  does not re-run timed-out tests.

## Timeouts and keepalives

`--remote_timeout` applies to each cache call: `FindMissingBlobs`, Action
Cache reads and writes, and a whole `ByteStream` transfer. Buildbarn has no
resumable uploads, so an upload cut by the timeout restarts at byte 0. Set it
to cover the largest blob at the slowest client link; 600 seconds suits
clients outside the cluster. It also limits how long a call can hang on a
storage node that stopped answering before the retry loop takes over, so CI
runners inside the cluster can use less, such as 120 seconds.

Bazel sets no deadline on `Execute`, so `--remote_timeout` does not limit how
long an action runs. The scheduler's `defaultExecutionTimeout` and
`maximumExecutionTimeout` do; see the
[Buildbarn scheduler values](../charts/buildbarn/values.yaml).

Because `Execute` has no deadline, only keepalive pings detect a connection
that died under it. Bazel pings after `--grpc_keepalive_time` without reads,
and only while a call is open. Bazel 9 does this by default; set
`--grpc_keepalive_time=60s` on Bazel 8 and earlier. Values from 30 to 60
seconds work. Don't go much lower: a gRPC server may close a connection whose
client pings more often than it allows, with `GOAWAY too_many_pings`.

## Cache evictions

When the cache loses an input that Bazel expected to be there, or an output of
an earlier action, `--experimental_remote_cache_eviction_retries` lets Bazel
restart the whole invocation instead of failing it. The restart gets a new
invocation ID. Bazel 8 and later default to 5; on Bazel 7, set it.

## Finding a cache miss

When a build that should hit the cache doesn't, compare what the two builds
asked for. Run each with an execution log:

```bash
bazel build --execution_log_compact_file=/tmp/exec1.log //your:target
```

Bazel 8 and later have this flag; the log lists every spawn with its inputs,
environment and platform. Bazel's
[remote caching guide](https://bazel.build/remote/cache-remote) describes
how to compare two logs. Differences in environment variables usually mean
`--incompatible_strict_action_env` is off on one side; differences in tool
paths usually mean the toolchain is the client's own rather than a hermetic
one.

## Build event upload

Hermetiq receives build events through the Build Event Service. With
`--bes_upload_mode=wait_for_upload_complete`, Bazel waits at the end of the
build until the publisher has acknowledged every event. `--bes_timeout` bounds
that wait. When it runs out, Bazel exits with code 38
(`BES_UPLOAD_TIMEOUT_ERROR`) even though the build itself succeeded.

The publisher acknowledges an event only after NATS JetStream has stored it.
When JetStream is slow to store events, for example while a NATS server
restarts or its disk is busy, that takes longer, so a short
`--bes_timeout` such as 60 seconds turns a few minutes of backpressure into
failed builds. Use 300 to 600 seconds. The Hermetiq chart's Envoy Gateway and
kgateway policies remove the route timeout from the BES route, so the limit
is Bazel's; see
[Route timeouts](../charts/hermetiq/README.md#route-timeouts) and
[Build event backpressure](../charts/hermetiq/README.md#build-event-backpressure).

## CI jobs

### Upload mode and timeout

Use `--bes_upload_mode=wait_for_upload_complete` in CI. A CI machine or
container often goes away as soon as the job ends, and with the other modes
Bazel finishes the upload in the background or at the start of the next
command, so the last build of a job can be lost. `fully_async` does not wait
for the publisher to acknowledge events, so it can lose some.

Set `--bes_timeout` to 600 seconds, as Quickstart does. The timeout covers
only the wait after the build, while the publisher stores the remaining
events; see [Build event upload](#build-event-upload).

### Commands not to upload

Upload the commands whose results you want in Hermetiq: `build`, `test` and
`coverage`. Other commands inherit `build` options, so a `build:ci` line also
applies to them:

| Command | Uploads build events | Recommendation |
|---|---|---|
| `build`, `test`, `coverage` | Yes | Upload |
| `cquery`, `aquery` | Yes | Turn off: they build nothing, and an upload failure still turns their result into 38 or 45 |
| `fetch` | Yes | Turn off, for the same reason |
| `run` | Yes | Turn off; see below |
| `query`, `info` | No | Nothing to do |

`run` differs between Bazel versions. When the upload fails, Bazel 7.4 and 8.5
exit 38 and don't start the binary. Bazel 9.2 starts the binary once the
upload has finished or failed, and exits with the binary's code, so the
failure doesn't show at all. The `--bes_backend=` lines in the
[CI sample](#ci) turn the upload off for these commands.

### Exit codes 38 and 45

When the upload fails under `wait_for_upload_complete`, Bazel replaces the
build's exit code with 38 or 45. A passing build, a build failure (1) and
failed tests (3) all come out as 38 or 45, so the job can't tell them apart
from the exit code.

- 38 means Bazel gave up after retrying: the publisher was unreachable, the
  upload ran past `--bes_timeout`, or the publisher kept answering with a
  status Bazel retries. Bazel retries `UNAVAILABLE` and `UNAUTHENTICATED`,
  which Hermetiq returns for a missing or invalid token, up to
  `--build_event_upload_max_retries` times, 4 by default.
- 45 means the publisher answered with a status Bazel doesn't retry. Hermetiq
  returns `PERMISSION_DENIED` when the token is valid but may not publish to
  the project in `--bes_instance_name`, or when the project ID is missing,
  and `INVALID_ARGUMENT` for a malformed project ID.

These results are from Bazel 9.2 against a publisher returning each status.
Bazel prints the status on a line starting with
`ERROR: The Build Event Protocol upload failed`. For a refused token, the
status ends with the reason; see
[When the publisher refuses the token](#when-the-publisher-refuses-the-token).

Bazel still writes every event to `--build_event_json_file`, and the
`BuildFinished` event in that file has the build's own exit code. The example
[CI exit code wrapper](../examples/ci/README.md) reads it and returns the
build's code when only the upload failed, so a Hermetiq outage doesn't fail
CI jobs. It keeps 38 or 45 when it can't read the build's result. Bazel still
waits for its configured retries or timeout, and the wrapper doesn't replay
events that didn't reach Hermetiq.

### Check before the build

CI can check two things before it starts Bazel: that the publisher is up, and
that its token may publish to its project. In the commands below,
`bep.example.com` is the host in `--bes_backend`.

The publisher answers the standard gRPC health check on that host without a
token. With
[grpc_health_probe](https://github.com/grpc-ecosystem/grpc-health-probe):

```bash
grpc_health_probe -addr=bep.example.com:443 -tls
```

It prints `status: SERVING` and exits 0 when the publisher accepts uploads.
It reports `SERVING` exactly when the publisher's readiness check passes, and
`NOT_SERVING` as soon as a Pod starts draining. Anything else, including a
connection error or an HTTP 502 or 503 from the ingress when no publisher Pod
is ready, is an outage, not a problem with your token. The check returns
nothing but that status. To require a token for it, set
`publisher.env.GRPC_AUTH_PUBLIC_HEALTH_CHECK: "false"`.

To check the token, call `CheckPublishAccess`. It makes the same decision as
an upload, with the same token checks and project roles, and uploads nothing.
The public host doesn't serve gRPC reflection, so give `grpcurl` the service
definition. Save it as `publish_access.proto`:

```proto
syntax = "proto3";
package hermetiq.publish.v1;

service PublishAccess {
  rpc CheckPublishAccess(CheckPublishAccessRequest) returns (CheckPublishAccessResponse);
}

message CheckPublishAccessRequest {
  string project_id = 1;
}

message CheckPublishAccessResponse {
  string project_id = 1;
  string user_id = 2;
}
```

Then call it with the token from the credential helper Bazel uses:

```bash
TOKEN=$(echo '{"uri":"https://bep.example.com"}' \
  | /path/to/credential-helper get \
  | jq -r '.headers | to_entries[]
           | select(.key | ascii_downcase == "authorization")
           | .value[0]' \
  | sed 's/^[Bb]earer //')

grpcurl -proto publish_access.proto \
  -H "authorization: Bearer ${TOKEN}" \
  -d '{"project_id":"my-project"}' \
  bep.example.com:443 hermetiq.publish.v1.PublishAccess/CheckPublishAccess
```

On success it prints the project and the user ID the publisher resolved for
the token, and exits 0. If `project_id` is left out, the publisher uses the
`x-hermetiq-project-id` header or the project the credential is bound to, as
it does for an upload. On failure grpcurl prints the code and message and
exits non-zero:

| Code | Meaning |
| --- | --- |
| `UNAUTHENTICATED` | The token is missing, invalid or expired. The message says which. |
| `PERMISSION_DENIED` | The token is valid but has no role, scope or binding for this project. A project that doesn't exist gives the same answer. |
| `UNAVAILABLE` | An outage: the publisher is draining, its message stream isn't ready, or it can't reach project authorization. |
| `INVALID_ARGUMENT` | The project ID is malformed. |

The publisher's HTTP `/live` and `/ready` on port 8008 are for the kubelet.
Don't route them outside the cluster: `/ready?full=1` returns each check's
name and error text.

### When the publisher refuses the token

When the publisher refuses an upload or a `CheckPublishAccess` call, the
status message ends with a reason, for example
`UNAUTHENTICATED: unauthenticated: the token's signing key is not in this server's key set`.
Tools can read the same reason from the `google.rpc.ErrorInfo` detail, domain
`hermetiq.com`. The message never includes anything from the token, such as
claim values, key IDs, issuer or audience. Other APIs keep the plain
`unauthenticated` and `permission denied` messages.

| Message ends with | Reason | Usual cause |
| --- | --- | --- |
| no credential was sent | `NO_CREDENTIAL` | No credential helper for the build-event host, or it returned no header |
| more than one credential was sent | `MULTIPLE_CREDENTIALS` | A bearer token and another credential, such as a client certificate or a `--remote_header` token, both reached the publisher |
| the credential is not a well-formed JWT | `MALFORMED_TOKEN` | The header holds an opaque or truncated token |
| this server does not accept the token's issuer | `ISSUER_NOT_ACCEPTED` | The token comes from another tenant or identity provider |
| this server does not accept the token's audience | `AUDIENCE_NOT_ACCEPTED` | The token was requested for another API, for example the dashboard |
| the token's signing key is not in this server's key set | `UNKNOWN_SIGNING_KEY` | The token was issued for another API, or the app registration signs with its own keys (claims mapping), which aren't in the published key set |
| the token's signature or algorithm is not accepted | `SIGNATURE_INVALID` | The token was altered, or signed with an algorithm the profile doesn't allow |
| the token has expired | `TOKEN_EXPIRED` | A cached token past its lifetime, or a wrong clock on the runner |
| the token is not valid yet | `TOKEN_NOT_YET_VALID` | Clock skew between the runner or identity provider and the cluster |
| the token has no "…" claim | `MISSING_CLAIM` | The identity provider doesn't send a claim the profile requires, such as `oid`, or Entra's `idtyp` optional claim |
| the token could not be verified | `TOKEN_NOT_VERIFIED` | Any other verification failure; the publisher log has the detail |
| the token lacks the required scope or app role | `TOKEN_TYPE_NOT_ACCEPTED` | A user token without the delegated scope, or an application token without the app role, such as `Bep.Publish.All` |
| this credential is bound to a different project | `BOUND_TO_OTHER_PROJECT` | A project-bound credential, often one cached by a long-running Bazel server, used for another project |
| this credential does not allow publishing build events | `CREDENTIAL_SCOPE` | A machine credential without build-event write scope |
| no role on this project allows publishing build events | `NO_PROJECT_ROLE` | No role that allows uploads on this project, or the wrong project ID |

## Gateways in between

A Gateway or load balancer between Bazel and Buildbarn adds its own limits:
route timeouts, stream timeouts and connection limits. Envoy-based Gateways
apply a 15-second route timeout unless a policy says otherwise. The timer
starts when the client finishes sending, which for `Execute` and `ByteStream`
reads is right away, so it ends long actions and large downloads. The
policies both charts render for Envoy Gateway and kgateway remove those
limits; see [Gateway policies](../charts/buildbarn/README.md#gateway-policies).
For other implementations, see
[Other Gateway API implementations](../charts/buildbarn/README.md#other-gateway-api-implementations).
