# Qualifying the December 2026 Buildbarn images

This candidate updates the upstream Buildbarn images and the chart's configuration
schema fixture. Qualification spans three PRs: this chart change,
[cloud-native #1566](https://github.com/Hermetiq/cloud-native/pull/1566), and
[buildbarn-forms #151](https://github.com/Hermetiq/buildbarn-forms/pull/151).
The backend descriptor and forms schema must match so the Config Editor can
read and validate the same options. The published chart versions and the
README's supported bundle stay unchanged until qualification and a release PR.
Do not publish or deploy this change as an independent Buildbarn image bump.

## Candidate versions

| Components | Upstream release |
| --- | --- |
| Storage, frontend, JWKS sync | `20261204T144057Z-12a331c` |
| Scheduler, worker, runner-installer | `20261210T165730Z-ce0f233` |
| Remote asset | `20261209T003011Z-14fbab0` |
| Portal | `20261211T134819Z-96a729e` |

The legacy browser stays at `20260903T094142Z-6d856c8`. The configuration
changes in this set add optional fields; existing chart values do not need new
settings. Hermetiq still needs the refreshed descriptor to recognize the new
options. The worker/runner RPC changes its argument and environment representation:
old runners reject new requests. Update `bb-worker` and `bb-runner-installer`
together, including explicit `RbeWorker` image overrides. The chart preflight
rejects recognizable timestamp tags on opposite sides of the RPC transition
(`b8de922`, `20261206T130404Z`), using the effective ConfigMap defaults for
omitted pins. Digest-only references and custom tags cannot establish a binary
version: verify those pairs manually before the upgrade. Native workers must
update both binaries from the same remote-execution release. The custom runner
container's OS/toolchain image can stay unchanged when `bb_runner` is injected
by the runner-installer; check any image that embeds the binary itself.

## Manual test before merging

Use the test environment, not the automatic merge-to-main dev deployment, to
qualify all three PRs. Record the exact candidate commits and immutable image
digests, the current Helm revisions, values, and image overrides before starting.
No future Hermetiq release tag is assumed by this change.

1. First resolve the reviewed buildbarn-forms dependency in cloud-native and its
   real package lock. The generated local 1.14.2 forms artifact is unpublished;
   it is not a registry dependency that CI or the candidate image can consume
   yet. Build matching backend and web UI candidates through the existing PR
   image build workflow, with the same backend/forms schema hash. Deploy both
   manually to test with immutable digests while leaving Buildbarn on its
   current version. When overriding chart image tags,
   replace the corresponding nonempty digest too: the digest takes precedence.
2. Check Hermetiq readiness, configuration validation of the current Buildbarn
   configs, ingestion, a build, and its action details. Open and save the same
   config through the candidate web UI; confirm its forms/backend schema hashes
   match. This proves the refreshed
   Hermetiq can run before the Buildbarn change.
3. Pause new builds and let active work finish. Render the candidate chart using
   the deployment's `bb-render.sh --local-chart-dir <chart-directory>`. Review
   image overrides and ensure worker/runner pins move together. Upgrade manually
   with `bb-upgrade.sh --local-chart-dir <chart-directory>`; merging either PR
   does not run this Buildbarn upgrade.
4. Check core pods and workers are Ready, then run a small remote build and a
   repeat build with cache hits. Open action/blob details, check browser and
   portal access where enabled, and validate a configuration through Hermetiq.
   Check logs for parse errors, runner RPC failures, and CAS read/write failures.
5. Restart storage in a controlled test and verify previously uploaded blobs and
   cache entries remain readable. Measure the interruption, then resume builds.

A single storage replica or scheduler can interrupt builds and cache requests
when restarted. Scheduler handover is disabled in the current bbdev deployment;
Helm waiting for readiness does not establish uninterrupted service. This refresh
is not another pre-CDC migration and does not prescribe a cache reset. Keep the
existing volumes, do not change shard topology, and stop if storage compatibility
checks fail. Keep rollback values/images available; Helm rollback alone is not
proof of storage-format rollback safety.

After test passes and review approves the PRs, deploy the compatible Hermetiq
change to dev first, verify it against existing Buildbarn, then manually upgrade
bbdev in the same order. Publish the Hermetiq images before the release PR pins
them and updates the affected chart versions and supported bundle together.
Re-test the published bundle before production. Publishing images alone can use
cloud-native's images-only pipeline; a normal cloud-native release tag also
triggers its SaaS production deployment.
