# PostgreSQL upgrade from Hermetiq 1.0.4

Use this guide when upgrading an existing Helm installation from 1.0.4 to 1.1.0, which introduces per-build target, critical-path and test rollups. The main cutover is the replacement of the target-trend tables. The old API and refresh job query those tables, and Helm runs the schema hook while the old workloads are still running. Schedule the upgrade after a refresh finishes and allow for a brief interruption to Trends. Raw build events remain available to the new application.

## Before the upgrade

1. Confirm you have a restorable PostgreSQL backup or point-in-time recovery position from before the upgrade. A Helm rollback changes the workload images. It cannot restore the previous rollup schema or its contents. If you have custom views or reports on `public.target_trend_rollups` or `public.target_trend_rollup_buckets`, plan their migration first. A dependent view can stop the hook.
2. Check the database's actual partition policy with the query below. Expect one row. Five new tables copy the invocation partition settings and create children across retained history (`olap_shipped`, `target_trend_folded`, `test_trend_folded`, `test_tags` and `test_tags_resolved`). A large child count means more DDL during the hook, even with analytics served entirely by PostgreSQL. If the row is missing, repair the invocation partition configuration before upgrading.
3. Review your values against the target chart. Use the release's matching bootstrap, maintenance, API and ingest images. In particular, an old `images.bepNats.bootstrapDigest` takes precedence over a new `bootstrapTag`. Keep the default `bootstrap.hook.enabled: true` for pre-upgrade ordering. If your deployer disables Helm hooks, arrange for the new schema Job to finish before rolling workloads.
4. Check for active trend refresh Jobs and long-running database transactions. Choose a quieter ingest period, away from the next scheduled refresh, and allow the active refresh to finish. The default schedule is five minutes past each hour. Check both schedules if you enabled the optional second refresh.

Run the read-only SQL in this guide against the Hermetiq application database.

```sql
SELECT partition_interval, premake, retention,
       (SELECT count(*) FROM pg_inherits
         WHERE inhparent = 'public.invocations'::regclass) AS invocation_children
FROM public.part_config
WHERE parent_table = 'public.invocations';
```

## Run the upgrade

Set the release, namespace, values file and target chart version for your installation. Set the Helm timeout to cover schema migrations and required indexes for your partition count. Analytics index builds run in the separate background Job in chart releases containing that Job and the matching bootstrap command. For a large installation, time the upgrade on a restored copy first. The default bootstrap Job deadline is two hours and each database migration command has a one-hour timeout.

```bash
helm upgrade "$release" oci://ghcr.io/hermetiq/hermetiq \
  --namespace "$namespace" --version "$chart_version" \
  --values "$values_file" --wait --timeout "$helm_timeout"
```

From another terminal with the same namespace setting, inspect the hook while it runs.

```bash
kubectl -n "$namespace" get jobs
kubectl -n "$namespace" logs -f job/database-schema-bootstrap -c bootstrap
```

On an initialized database the hook skips baseline creation, applies pending migrations and validates the resulting schema. The default hook Job has no automatic Kubernetes retries. Its log reports the migration filename on failure. Save that log before repeating the upgrade, because Helm replaces the previous hook Job.

## What changes during migration

| Change | Operational impact |
| --- | --- |
| Target, critical-path and test rollups | The target migration drops the two old derived tables and resets their progress markers. A long-running reader or the previous refresh job can hold up the drop. This migration waits for the lock and must finish before workloads roll. Old API trend requests can fail between the schema change and the application rollout. The new rollups start counting at the next whole UTC hour. The scheduled job fills retained history after the upgrade. |
| Redundant indexes | The hook retires 14 parent indexes across `remote_actions`, `cache_events` and `targets`, including attached partition indexes. Writers can queue while each table and its children are locked. Lock acquisition has a five-second budget per attempt, with up to five attempts per table. The runner can warn and continue with the cleanup still pending. |
| Test tags | A direct upgrade from 1.0.4 creates the tag and resolution tables. Builds predating the tag coverage marker have unknown tags. Installations that ran intermediate images may still have `tests.tags` and `test_summaries.tags`. The hook drops those columns, including their values, with bounded lock retries. If an intermediate image still reads or writes those columns, move that workload and any custom consumers to the tag tables before the drop. |
| Member invitation setup | Two nullable columns are added, followed by a one-time update of eligible existing human memberships. The completion timestamp marks the upgrade so existing members keep their onboarding state. The update generates writes and WAL proportional to the qualifying rows. The schema step can retry its table lock 30 times at five seconds per wait with five-second pauses. Exhaustion fails the hook. |
| Investigation source constraint | The hook replaces the source check, then validates it in a separate transaction. Validation scans existing investigations under a weaker lock. A five-second lock timeout or an invalid existing source fails the hook. The accepted sources are `DASHBOARD`, `MCP`, `ALERTMANAGER` and `SLACK`. |
| Test and target tag indexes | After the migrations, the hook builds three GIN indexes on the labels of each retained target and test ledger partition with `CREATE INDEX CONCURRENTLY`. Writers are not blocked, but on a large database this can be the longest step of the hook. Each statement has a 50-minute timeout. A failed or interrupted build logs a warning and is retried by the next `dbadmin migrate`. Chart releases with the background index Job build these indexes after the hook instead; see [Follow background index provisioning](#follow-background-index-provisioning). |
| Analytics shipping metadata | The hook creates PostgreSQL bookkeeping tables and a sequence, including one of the five new partitioned tables. This DDL runs on PostgreSQL-only installations and requires no external analytics service. |

## Verify and recover

Look for `migrations applied and verified` in the hook log. Check separately for deferred cleanup. After a successful hook, this query should return no rows. A listed filename means its cleanup is still pending.

```sql
SELECT expected.name AS pending_cleanup
FROM (VALUES ('202612091200_drop_redundant_high_volume_indexes.sql'),
             ('202612121800_drop_test_tag_columns.sql')) AS expected(name)
WHERE NOT EXISTS (
    SELECT 1 FROM public.schema_migrations AS applied
    WHERE applied.name = expected.name
);
```

For a deferred cleanup, let the competing transaction finish and repeat the same Helm upgrade in a quieter period. For a failed hook, resolve the error in the log first and retry with the same target version and values. The runner resumes by migration filename. Leave its ledger intact. If restoring 1.0.4 is necessary, coordinate the previous application version with a database restore and account for builds ingested since the restore point.

After the API rolls out, verify the schema with the new application image. With the default workload names, run

```bash
kubectl -n "$namespace" rollout status deployment/grpc-api
kubectl -n "$namespace" exec deployment/grpc-api -c api -- /app/dbadmin verify
```

Confirm that the `target-trends-refresh-short` CronJob is enabled and its Jobs start successfully. By default it runs hourly and counts builds closed for at least two hours. The two freshness markers below appear when their respective refreshes catch up. Target and critical-path trends share the target freshness marker. The three trend coverage starts can move backward as later passes finish retained hours, newest first. A shorter trend window during catch-up is expected. Test-tag coverage starts at upgrade and applies to new builds.

```bash
kubectl -n "$namespace" get cronjobs,jobs
```

```sql
SELECT name, completed_at
FROM public.data_backfills
WHERE name IN ('target-trends-rollup', 'test-trends-rollup',
               'target-trends-rollup:covered-from', 'critical-path-rollup:covered-from',
               'test-trends-rollup:covered-from', 'test-tags:covered-from')
ORDER BY name;
```

If the freshness markers stay absent or stop advancing across scheduled runs, inspect the latest refresh Job log for timeouts, skipped builds or an exhausted run budget. The next scheduled pass resumes from committed work.

## Follow background index provisioning

The separate Job requires a bootstrap image containing `dbadmin provision-indexes`
(cloud-native PR #1630). The chart release introducing it must pin that matching
image; chart 1.1.0 and its v1.1.0 images retain the earlier in-hook behavior.
Keep `indexProvisioning.enabled: true` and omit `--wait-for-jobs` to avoid waiting
for analytics indexes as part of upgrade completion. Required indexes still run
inside the schema hook, so schema changes can still need a longer Helm timeout.

Find the Job for your release revision and follow its per-partition progress:

```bash
kubectl -n "$namespace" get jobs | grep database-index-provisioning
kubectl -n "$namespace" logs -f job/database-index-provisioning-<revision>
```

A later upgrade replaces the previous index Job. The old process yields to schema
migrations, and the new process skips indexes already valid. If retries exhaust,
inspect the summary before rerunning the release; indexes explicitly reported as
requiring manual repair do not become valid through automatic retries.
