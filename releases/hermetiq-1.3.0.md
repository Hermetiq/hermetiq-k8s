Hermetiq 1.3.0 adds API keys for builds, and traces cache misses back to the files and flags that changed. Cache data now comes from a log that Bazel writes itself, so nothing has to sit between Bazel and the cache. You can also keep large tables for less time than the rest.

| Chart | Version | Application version |
|---|---:|---:|
| Hermetiq | `1.3.0` | `v1.3.0` |
| Buildbarn | `1.3.0` | `v1.3.1` |
| BB Worker Operator | `1.2.0` | `v1.2.0` |

Upgrading from 1.2.1? See [Upgrading from 1.2.1](#upgrading-from-121): **builds need one more Bazel flag to keep showing cache hits and misses.**

## Highlights

### API keys for builds

A build can now use a Hermetiq API key instead of a token from your identity provider, for build events, the remote cache and remote execution. This suits CI systems that can't get such a token. A key gives either full build access or read-only cache access, and project admins can turn keys off for their project.

API keys are off by default. They also need Buildbarn chart 1.3.0 or later. See [API keys for builds](https://github.com/Hermetiq/hermetiq-k8s/blob/hermetiq-v1.3.0/docs/api-keys.md).

### See where the cache misses started

Hermetiq compares a build with an earlier one and traces its cache misses back to where they started: a source file, an external repository, an environment variable or a flag. The ranked list is on the build's Cache tab and in Change Impact, and Compare Builds shows it for any two builds. The Cache tab now opens with the misses and suggests what to do about them.

### Cache data without a proxy

Cache hits and misses now come from the compact execution log that Bazel can upload with each build. The Buildbarn chart's optional `grpc-cache-proxy` sidecar is gone. This needs Bazel 7.4 or later and one flag; see [Cache-event analytics](https://github.com/Hermetiq/hermetiq-k8s/blob/hermetiq-v1.3.0/charts/hermetiq/README.md#cache-event-analytics).

### Keep large tables for less time

A few tables take most of the database disk. `bootstrap.retentionPerTable` sets how many days PostgreSQL keeps each one, at install and on every upgrade. Installation administrators can see each table's partitions on the Admin page. See [Retention per table](https://github.com/Hermetiq/hermetiq-k8s/blob/hermetiq-v1.3.0/charts/hermetiq/README.md#retention-per-table).

## More improvements

- **Your own S3 bucket for more data.** Execution logs, uploaded trace profiles and Change Impact snapshots can go to a project's S3-compatible bucket, next to its build logs.
- **Replace a worker from RBE Ops.** An administrator can ask for one worker pod to be drained and replaced. This needs BB Worker Operator 1.2.0 with `scaleDownProtection.schedulerAddress` set.
- **More careful Barn Owl answers.** Barn Owl checks more of a build's evidence before it draws a conclusion, for example whether a failed action passed on a retry, and says what it couldn't measure.
- **Shared remote execution reports.** The built-in remote execution checks, when started from the dashboard, are shared with the project.
- **From a failure count to its builds.** Exit codes, failure messages and abort reasons in Failure Analysis now open the builds behind them.
- **ClickHouse through its operator (preview).** The chart can deploy the server for ClickHouse analytics. See [Deploy ClickHouse with the operator](https://github.com/Hermetiq/hermetiq-k8s/blob/hermetiq-v1.3.0/charts/hermetiq/README.md#deploy-clickhouse-with-the-operator).

## Fixes

- With `gateway.policies=kgateway`, a build that sends no build events for 5 minutes no longer loses its upload.
- New installs accept the public Buildbarn host in Bazel's `bytestream://` links, so Hermetiq can read their trace profiles and execution logs.

## Security

- The dashboard no longer ships source maps, and its error pages no longer show nginx and `oauth2-proxy` versions.
- Updated dependencies in the dashboard and prompt runtime images to patched versions.

## Behavior changes

- **Builds without an execution log show no cache hits or misses.** `app.cacheEventsEnabled` is gone, and cache views are always on.
- **Worker replacement is allowed by default** where RBE Ops and fleet reads are on: the service account that the API shares with the publisher and subscribers may then create replacement requests. To prevent that, set `rbe.workerReplacement.enabled: false` before you upgrade.

## Upgrading from 1.2.1

1. Delete `app.cacheEventsEnabled` from your values. If they pin image tags or `*Digest` values from 1.2.1, remove those too.
2. Upgrade with your values file. `--reuse-values` stops with an error unless your values already set `clickhouseCluster.enabled`; use `--reset-then-reuse-values` instead.

   ```bash
   helm upgrade hmq oci://ghcr.io/hermetiq/hermetiq \
     --namespace hermetiq --version 1.3.0 \
     --values hermetiq-values.yaml
   ```

3. Have builds upload their execution log. Add this to `.bazelrc`:

   ```text
   build --execution_log_compact_file=/tmp/execution_log.binpb.zst
   ```

4. If **Admin > Managed Namespaces** shows no Bytestream URI Host Aliases, add your `--remote_cache` host there. Otherwise Hermetiq can't read the logs.
5. Once every publisher and subscriber pod runs 1.3.0, [delete the old cache event streams](https://github.com/Hermetiq/hermetiq-k8s/blob/hermetiq-v1.3.0/charts/hermetiq/README.md#remove-the-old-cache-event-streams) to free their JetStream memory.

If you use the `grpc-cache-proxy` sidecar, upgrade Hermetiq before Buildbarn.

The database changes are small and don't rewrite existing tables.

[Buildbarn 1.3.0](https://github.com/Hermetiq/hermetiq-k8s/releases/tag/buildbarn-v1.3.0) and [BB Worker Operator 1.2.0](https://github.com/Hermetiq/hermetiq-k8s/releases/tag/bb-worker-operator-v1.2.0) are released alongside this version.

## Verify the chart

The chart is signed with cosign. See [Chart and image integrity](https://github.com/Hermetiq/hermetiq-k8s/blob/hermetiq-v1.3.0/docs/image-integrity.md#helm-charts).
