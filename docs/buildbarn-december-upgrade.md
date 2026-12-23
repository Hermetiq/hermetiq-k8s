# Qualifying the December 2026 Buildbarn images

This candidate updates the upstream remote-asset and portal images and the chart's
configuration schema fixture. The chart keeps main's coordinated Hermetiq fork
images for storage, scheduler, worker and runner-installer. Those defaults support
storage HA, scheduler handover and persistent workers; replacing them with the
older upstream candidate would remove that functionality. Qualification spans three PRs: this chart change,
[cloud-native #1566](https://github.com/Hermetiq/cloud-native/pull/1566), and
[buildbarn-forms #151](https://github.com/Hermetiq/buildbarn-forms/pull/151).
The backend descriptor and forms schema must match so the Config Editor can
read and validate the same options. The published chart versions and the
README's supported bundle stay unchanged until qualification and a release PR.
Do not publish or deploy this change as an independent Buildbarn image bump.

## Candidate versions

| Components | Upstream release |
| --- | --- |
| Storage, frontend, JWKS sync | Hermetiq fork `v1.2.1-beta.2` (from main) |
| Scheduler, worker, runner-installer | Hermetiq fork `v1.2.1-beta.2` (from main) |
| Remote asset | `20261209T003011Z-14fbab0` |
| Portal | `20261211T134819Z-96a729e` |

The upstream schema snapshot uses storage `12a331c` and remote-execution
`ce0f233`. Both are ancestors of the maintained Hermetiq forks; these source pins
do not select the chart's default images. The native macOS example continues to
use a matching upstream worker/runner pair from `ce0f233`.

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

## Helm validation before cluster testing

Run all three chart lint/template/schema/unit-test gates from the exact tracked
PR tree, including `helm unittest charts/buildbarn` and the full
`charts/buildbarn/tests/config_schema_test.sh` profile matrix. CI must also pass
the storage/frontend shutdown and browser gateway integration jobs. Render the
actual test-cluster values and review the diff for image changes, worker/runner
pairing, persistent-worker routing, storage HA and scheduler handover settings.
Helm render and unit tests do not prove the running images accept the config.

## Manual test before merging

Qualify in EKS `test-use2`, namespace `hermetiq`, using cloud-native's
`deployments/eks_test-use2/hermetiq` scripts and complete values overlays,
including `persistent-workers-rbe-ubuntu/buildbarn-values.yaml`. This environment
replaced GKE `test-uss1`. Record the imported worker overlay checkout commit and
review both rendered Buildbarn and RbeWorker resources before applying.
The environment's normal values disable portal and remote asset, so that
render does not exercise either updated image. Test them with reviewed test
overrides as well, or leave their live qualification explicitly outstanding.

The user schedules the test-cluster maintenance window and decides when these
PRs merge. Do not merge, publish, or perform a live upgrade during branch/CI
refresh. Complete and record the following test-cluster qualification before
merging; downtime is expected when changing the live Buildbarn images.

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
