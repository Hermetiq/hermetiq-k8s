DECLARE refresh_started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP();
DECLARE refresh_id STRING DEFAULT GENERATE_UUID();
DECLARE refresh_dates ARRAY<DATE>;
DECLARE refresh_dates_sql STRING;
CREATE TEMP TABLE test_fact_source_hours AS
SELECT project_id, bucket_start FROM (SELECT project AS project_id, TIMESTAMP_TRUNC(invocation_start_time, HOUR) AS bucket_start
FROM `${project}.${landing_dataset}.${source_schema}_tests`
WHERE project IS NOT NULL AND invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND invocation_start_time < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
GROUP BY project_id, bucket_start
UNION ALL
SELECT project AS project_id, TIMESTAMP_TRUNC(invocation_start_time, HOUR) AS bucket_start
FROM `${project}.${landing_dataset}.${source_schema}_test_summaries`
WHERE project IS NOT NULL AND invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND invocation_start_time < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
GROUP BY project_id, bucket_start
UNION ALL
SELECT project AS project_id, TIMESTAMP_TRUNC(invocation_start_time, HOUR) AS bucket_start
FROM `${project}.${landing_dataset}.${source_schema}_test_ledger`
WHERE project IS NOT NULL AND invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND invocation_start_time < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
GROUP BY project_id, bucket_start) GROUP BY project_id, bucket_start;
CREATE TEMP TABLE test_fact_invocation_hours AS
SELECT project AS project_id, TIMESTAMP_TRUNC(start_time, HOUR) AS bucket_start,
    LOGICAL_OR(finish_time IS NULL AND start_time >= TIMESTAMP_SUB(refresh_started_at, INTERVAL 24 HOUR)) AS running, MAX(finish_time) AS finished
FROM `${project}.${landing_dataset}.${source_schema}_invocations`
WHERE project IS NOT NULL AND start_time > TIMESTAMP '1970-01-01 00:00:00+00'
    AND start_time < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
GROUP BY project_id, bucket_start;
CREATE TEMP TABLE test_fact_live_hours AS
SELECT h.project_id, h.bucket_start, COALESCE(i.running, FALSE) AS running, i.finished
FROM test_fact_source_hours h LEFT JOIN test_fact_invocation_hours i USING (project_id, bucket_start);
CREATE TEMP TABLE test_fact_headers AS
SELECT project_id, bucket_start, snapshot_at, had_running FROM `${project}.${analytics_dataset}.test_fact_snapshots_v1`
WHERE project_id IS NOT NULL AND had_running IS NOT NULL AND bucket_start >= TIMESTAMP '1970-01-01 00:00:00+00'
    AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR);
CREATE TEMP TABLE test_fact_missing_hours AS
SELECT h.project_id, h.bucket_start
FROM test_fact_live_hours h LEFT JOIN test_fact_headers b USING (project_id, bucket_start)
WHERE b.project_id IS NULL;
CREATE TEMP TABLE test_fact_selected_missing_hours AS
(SELECT project_id, bucket_start FROM test_fact_missing_hours
WHERE bucket_start >= TIMESTAMP_SUB(TIMESTAMP_TRUNC(refresh_started_at, HOUR), INTERVAL 48 HOUR)
ORDER BY bucket_start DESC, project_id LIMIT 256)
UNION DISTINCT
(SELECT project_id, bucket_start FROM test_fact_missing_hours ORDER BY bucket_start, project_id LIMIT 256);
CREATE TEMP TABLE test_fact_held_projects AS
SELECT DISTINCT m.project_id FROM test_fact_missing_hours AS m
LEFT JOIN test_fact_selected_missing_hours AS s
    ON s.project_id = m.project_id AND s.bucket_start = m.bucket_start
WHERE s.bucket_start IS NULL;
CREATE TEMP TABLE test_fact_refresh_candidates AS
WITH cold AS (
    SELECT project_id, bucket_start FROM test_fact_headers
    WHERE snapshot_at < TIMESTAMP_SUB(refresh_started_at, INTERVAL 24 HOUR)
    ORDER BY snapshot_at, project_id, bucket_start LIMIT 128
)
SELECT COALESCE(h.project_id, b.project_id) AS project_id,
    COALESCE(h.bucket_start, b.bucket_start) AS bucket_start
FROM test_fact_live_hours h FULL OUTER JOIN test_fact_headers b USING (project_id, bucket_start)
WHERE b.project_id IS NOT NULL AND (h.project_id IS NULL OR h.running OR b.had_running
    OR h.finished >= TIMESTAMP_SUB(b.snapshot_at, INTERVAL 1 HOUR)
    OR h.bucket_start >= TIMESTAMP_TRUNC(TIMESTAMP_SUB(refresh_started_at, INTERVAL 1 HOUR), HOUR))
UNION DISTINCT SELECT project_id, bucket_start FROM test_fact_selected_missing_hours
UNION DISTINCT SELECT project_id, bucket_start FROM cold;
BEGIN TRANSACTION;
ASSERT NOT EXISTS (SELECT 1 FROM `${project}.${analytics_dataset}.test_fact_refresh_state_v1` AS state WHERE state.started_at > refresh_started_at)
 AS 'A newer analytics refresh has already claimed publication';
ASSERT NOT EXISTS (SELECT 1 FROM `${project}.${analytics_dataset}.test_fact_snapshots_v1` WHERE project_id IS NULL AND bucket_start >= TIMESTAMP '1970-01-01' AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR) AND snapshot_at > refresh_started_at)
 AS 'A newer analytics refresh has already published';
DELETE FROM `${project}.${analytics_dataset}.test_fact_refresh_state_v1` WHERE TRUE;
INSERT INTO `${project}.${analytics_dataset}.test_fact_refresh_state_v1` (started_at, owner_id, invalidated_at)
 VALUES (refresh_started_at, refresh_id, NULL);
INSERT INTO `${project}.${analytics_dataset}.test_fact_snapshots_v1` (project_id, bucket_start, snapshot_at, had_running)
SELECT project_id, TIMESTAMP_TRUNC(refresh_started_at, HOUR), refresh_started_at, NULL
FROM test_fact_held_projects;
COMMIT TRANSACTION;
SET refresh_dates = (SELECT ARRAY_AGG(DISTINCT DATE(bucket_start)) FROM test_fact_refresh_candidates);
IF ARRAY_LENGTH(refresh_dates) > 0 THEN
    SET refresh_dates_sql = (SELECT STRING_AGG(FORMAT("DATE '%t'", d), ', ' ORDER BY d) FROM UNNEST(refresh_dates) d);
    EXECUTE IMMEDIATE REPLACE(r"""CREATE TEMP TABLE test_summary_refresh_rows AS
SELECT `project_id`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `status`, `first_start_time`, `total_run_duration_ms`, `total_num_cached`, `total_run_count`, `id`, `compact`, `tags` FROM (SELECT merged.* EXCEPT (compact), tag_rows.tags, merged.compact FROM (
WITH expanded AS (
SELECT id, project, invocation_id, invocation_start_time, configuration_id,
 cached_locally, cached_remotely, execution_strategy, start_micros, duration_ms,
 runs, shards, attempts, total_run_counts, total_num_cached,
 JSON_VALUE(label) AS label, ordinal,
 IF(JSON_TYPE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) = 'string',
  SAFE.PARSE_JSON(JSON_VALUE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)])),
  JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) AS detail
FROM (SELECT `id`, `project`, `invocation_id`, `invocation_start_time`, `level`, `configuration_id`, `cached_locally`, `cached_remotely`, `execution_strategy`, `labels`, `start_micros`, `duration_ms`, `runs`, `shards`, `attempts`, `total_run_counts`, `total_num_cached`, `analytics_details`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_ledger` AS source
WHERE source.invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND source.invocation_start_time < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR)
  AND DATE(source.invocation_start_time) IN (__TEST_FACT_PARTITION_DATES__)
  AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
    WHERE c.project_id = source.project AND c.bucket_start = TIMESTAMP_TRUNC(source.invocation_start_time, HOUR))) CROSS JOIN UNNEST(JSON_QUERY_ARRAY(labels)) AS label WITH OFFSET AS ordinal
WHERE level = 'summary'
), entries AS (
SELECT CAST(NULL AS INT64) AS id, id AS source_id, project, invocation_id, invocation_start_time, label, configuration_id, 'PASSED' AS status, ordinal,
 LAX_INT64(JSON_QUERY_ARRAY(total_run_counts)[SAFE_OFFSET(ordinal)]) AS total_run_count,
 LAX_INT64(JSON_QUERY_ARRAY(total_num_cached)[SAFE_OFFSET(ordinal)]) AS total_num_cached,
 TIMESTAMP_MICROS(LAX_INT64(JSON_QUERY_ARRAY(start_micros)[SAFE_OFFSET(ordinal)])) AS first_start_time,
 LAX_INT64(JSON_QUERY_ARRAY(duration_ms)[SAFE_OFFSET(ordinal)]) AS total_run_duration_ms,
 SAFE_CAST(REGEXP_REPLACE(JSON_VALUE(detail, '$.last_stop_time'), r'(\.\d{6})\d+', r'\1') AS TIMESTAMP) AS last_stop_time,
 LAX_INT64(detail.run_count) AS run_count,
 LAX_INT64(detail.attempt_count) AS attempt_count,
 LAX_INT64(detail.shard_count) AS shard_count FROM expanded
), combined AS (
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, total_run_count, total_num_cached, first_start_time, total_run_duration_ms, last_stop_time, run_count, attempt_count, shard_count, id AS source_id, FALSE AS compact, 0 AS ordinal FROM (SELECT `id`, `project`, `invocation_start_time`, `invocation_id`, `label`, `configuration_id`, `status`, `total_run_count`, `run_count`, `attempt_count`, `shard_count`, `total_num_cached`, `first_start_time`, `last_stop_time`, `total_run_duration_ms`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_summaries` AS source
WHERE source.invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND source.invocation_start_time < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR)
  AND DATE(source.invocation_start_time) IN (__TEST_FACT_PARTITION_DATES__)
  AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
    WHERE c.project_id = source.project AND c.bucket_start = TIMESTAMP_TRUNC(source.invocation_start_time, HOUR)))
UNION ALL
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, total_run_count, total_num_cached, first_start_time, total_run_duration_ms, last_stop_time, run_count, attempt_count, shard_count, source_id, TRUE AS compact, ordinal FROM entries
), ranked AS (
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, total_run_count, total_num_cached, first_start_time, total_run_duration_ms, last_stop_time, run_count, attempt_count, shard_count, compact,
 COUNTIF(NOT compact) OVER (PARTITION BY project, invocation_id, invocation_start_time, label, configuration_id) AS raw_count,
 ROW_NUMBER() OVER (PARTITION BY project, invocation_id, invocation_start_time, label, configuration_id ORDER BY source_id DESC, ordinal DESC) AS entry_rank
FROM combined
)
SELECT id, project, project AS project_id, invocation_id, invocation_start_time, label, configuration_id, status, total_run_count, total_num_cached, first_start_time, total_run_duration_ms, last_stop_time, run_count, attempt_count, shard_count, compact FROM ranked
WHERE NOT compact OR (raw_count = 0 AND entry_rank = 1)
) merged
LEFT JOIN (SELECT `project`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `tags`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_tags` AS source
WHERE source.invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND source.invocation_start_time < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR)
  AND DATE(source.invocation_start_time) IN (__TEST_FACT_PARTITION_DATES__)
  AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
    WHERE c.project_id = source.project AND c.bucket_start = TIMESTAMP_TRUNC(source.invocation_start_time, HOUR))) tag_rows ON tag_rows.project = merged.project AND tag_rows.invocation_id = merged.invocation_id
 AND tag_rows.invocation_start_time = merged.invocation_start_time AND tag_rows.label = merged.label
 AND tag_rows.configuration_id = merged.configuration_id)""", '__TEST_FACT_PARTITION_DATES__', refresh_dates_sql) USING refresh_started_at AS refresh_started_at;
    EXECUTE IMMEDIATE REPLACE(r"""CREATE TEMP TABLE test_attempt_refresh_rows AS
SELECT `project_id`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `status`, `start_time`, `duration_ms`, `cached_locally`, `cached_remotely`, `execution_wall_time_nanos`, `setup_time_nanos`, `network_time_nanos`, `parse_time_nanos`, `fetch_time_nanos`, `queue_time_nanos`, `upload_time_nanos`, `process_outputs_time_nanos`, `id`, `run`, `shard`, `attempt`, `compact`, `tags` FROM (SELECT merged.* EXCEPT (compact), tag_rows.tags, merged.compact FROM (
WITH expanded AS (
SELECT id, project, invocation_id, invocation_start_time, configuration_id,
 cached_locally, cached_remotely, execution_strategy, start_micros, duration_ms,
 runs, shards, attempts, total_run_counts, total_num_cached,
 JSON_VALUE(label) AS label, ordinal,
 IF(JSON_TYPE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) = 'string',
  SAFE.PARSE_JSON(JSON_VALUE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)])),
  JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) AS detail
FROM (SELECT `id`, `project`, `invocation_id`, `invocation_start_time`, `level`, `configuration_id`, `cached_locally`, `cached_remotely`, `execution_strategy`, `labels`, `start_micros`, `duration_ms`, `runs`, `shards`, `attempts`, `total_run_counts`, `total_num_cached`, `analytics_details`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_ledger` AS source
WHERE source.invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND source.invocation_start_time < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR)
  AND DATE(source.invocation_start_time) IN (__TEST_FACT_PARTITION_DATES__)
  AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
    WHERE c.project_id = source.project AND c.bucket_start = TIMESTAMP_TRUNC(source.invocation_start_time, HOUR))) CROSS JOIN UNNEST(JSON_QUERY_ARRAY(labels)) AS label WITH OFFSET AS ordinal
WHERE level = 'attempt'
), entries AS (
SELECT CAST(NULL AS INT64) AS id, id AS source_id, project, invocation_id, invocation_start_time, label, configuration_id, 'PASSED' AS status, ordinal,
 LAX_INT64(JSON_QUERY_ARRAY(attempts)[SAFE_OFFSET(ordinal)]) AS attempt,
 LAX_INT64(JSON_QUERY_ARRAY(runs)[SAFE_OFFSET(ordinal)]) AS run,
 LAX_INT64(JSON_QUERY_ARRAY(shards)[SAFE_OFFSET(ordinal)]) AS shard,
 TIMESTAMP_MICROS(LAX_INT64(JSON_QUERY_ARRAY(start_micros)[SAFE_OFFSET(ordinal)])) AS start_time,
 LAX_INT64(JSON_QUERY_ARRAY(duration_ms)[SAFE_OFFSET(ordinal)]) AS duration_ms,
 cached_locally,
 cached_remotely,
 execution_strategy,
 LAX_INT64(detail.execution_wall_time_nanos) AS execution_wall_time_nanos,
 LAX_INT64(detail.setup_time_nanos) AS setup_time_nanos,
 LAX_INT64(detail.network_time_nanos) AS network_time_nanos,
 LAX_INT64(detail.parse_time_nanos) AS parse_time_nanos,
 LAX_INT64(detail.fetch_time_nanos) AS fetch_time_nanos,
 LAX_INT64(detail.queue_time_nanos) AS queue_time_nanos,
 LAX_INT64(detail.upload_time_nanos) AS upload_time_nanos,
 LAX_INT64(detail.process_outputs_time_nanos) AS process_outputs_time_nanos,
 LAX_INT64(detail.exit_code) AS exit_code FROM expanded
), combined AS (
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, attempt, run, shard, start_time, duration_ms, cached_locally, cached_remotely, execution_strategy, execution_wall_time_nanos, setup_time_nanos, network_time_nanos, parse_time_nanos, fetch_time_nanos, queue_time_nanos, upload_time_nanos, process_outputs_time_nanos, exit_code, id AS source_id, FALSE AS compact, 0 AS ordinal FROM (SELECT `id`, `project`, `invocation_start_time`, `invocation_tests`, `label`, `configuration_id`, `status`, `attempt`, `run`, `shard`, `start_time`, `duration_ms`, `cached_locally`, `execution_wall_time_nanos`, `setup_time_nanos`, `network_time_nanos`, `parse_time_nanos`, `fetch_time_nanos`, `queue_time_nanos`, `upload_time_nanos`, `process_outputs_time_nanos`, `execution_strategy`, `exit_code`, `cached_remotely`, `project` AS `project_id`, `invocation_tests` AS `invocation_id` FROM `${project}.${landing_dataset}.${source_schema}_tests` AS source
WHERE source.invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND source.invocation_start_time < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR)
  AND DATE(source.invocation_start_time) IN (__TEST_FACT_PARTITION_DATES__)
  AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
    WHERE c.project_id = source.project AND c.bucket_start = TIMESTAMP_TRUNC(source.invocation_start_time, HOUR)))
UNION ALL
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, attempt, run, shard, start_time, duration_ms, cached_locally, cached_remotely, execution_strategy, execution_wall_time_nanos, setup_time_nanos, network_time_nanos, parse_time_nanos, fetch_time_nanos, queue_time_nanos, upload_time_nanos, process_outputs_time_nanos, exit_code, source_id, TRUE AS compact, ordinal FROM entries
), ranked AS (
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, attempt, run, shard, start_time, duration_ms, cached_locally, cached_remotely, execution_strategy, execution_wall_time_nanos, setup_time_nanos, network_time_nanos, parse_time_nanos, fetch_time_nanos, queue_time_nanos, upload_time_nanos, process_outputs_time_nanos, exit_code, compact,
 COUNTIF(NOT compact) OVER (PARTITION BY project, invocation_id, invocation_start_time, label, configuration_id, run, shard, attempt) AS raw_count,
 ROW_NUMBER() OVER (PARTITION BY project, invocation_id, invocation_start_time, label, configuration_id, run, shard, attempt ORDER BY source_id DESC, ordinal DESC) AS entry_rank
FROM combined
)
SELECT id, project, project AS project_id, invocation_id, invocation_start_time, label, configuration_id, status, invocation_id AS invocation_tests, attempt, run, shard, start_time, duration_ms, cached_locally, cached_remotely, execution_strategy, execution_wall_time_nanos, setup_time_nanos, network_time_nanos, parse_time_nanos, fetch_time_nanos, queue_time_nanos, upload_time_nanos, process_outputs_time_nanos, exit_code, compact FROM ranked
WHERE NOT compact OR (raw_count = 0 AND entry_rank = 1)
) merged
LEFT JOIN (SELECT `project`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `tags`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_tags` AS source
WHERE source.invocation_start_time > TIMESTAMP '1970-01-01 00:00:00+00'
  AND source.invocation_start_time < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR)
  AND DATE(source.invocation_start_time) IN (__TEST_FACT_PARTITION_DATES__)
  AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
    WHERE c.project_id = source.project AND c.bucket_start = TIMESTAMP_TRUNC(source.invocation_start_time, HOUR))) tag_rows ON tag_rows.project = merged.project AND tag_rows.invocation_id = merged.invocation_id
 AND tag_rows.invocation_start_time = merged.invocation_start_time AND tag_rows.label = merged.label
 AND tag_rows.configuration_id = merged.configuration_id)""", '__TEST_FACT_PARTITION_DATES__', refresh_dates_sql) USING refresh_started_at AS refresh_started_at;
END IF;
-- Active CDC sources cannot be read in a BigQuery transaction. Stage first;
-- publish only ordinary fact tables and their shared marker atomically.
BEGIN TRANSACTION;
ASSERT (SELECT COUNT(*) FROM `${project}.${analytics_dataset}.test_fact_refresh_state_v1` WHERE owner_id = refresh_id) = 1
 AS 'A newer analytics refresh has replaced this publication claim';
ASSERT NOT EXISTS (
    SELECT 1 FROM `${project}.${analytics_dataset}.test_fact_snapshots_v1` WHERE project_id IS NULL
        AND bucket_start >= TIMESTAMP '1970-01-01 00:00:00+00'
        AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
        AND snapshot_at > refresh_started_at
) AS 'A newer test fact refresh has already published';
IF ARRAY_LENGTH(refresh_dates) > 0 THEN
    DELETE FROM `${project}.${analytics_dataset}.test_summary_facts_v1` AS existing
    WHERE DATE(invocation_start_time) IN UNNEST(refresh_dates)
        AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
            WHERE c.project_id = existing.project_id AND c.bucket_start = TIMESTAMP_TRUNC(existing.invocation_start_time, HOUR));
    INSERT INTO `${project}.${analytics_dataset}.test_summary_facts_v1` (`project_id`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `status`, `first_start_time`, `total_run_duration_ms`, `total_num_cached`, `total_run_count`, `id`, `compact`, `tags`) SELECT `project_id`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `status`, `first_start_time`, `total_run_duration_ms`, `total_num_cached`, `total_run_count`, `id`, `compact`, `tags` FROM test_summary_refresh_rows;
    DELETE FROM `${project}.${analytics_dataset}.test_attempt_facts_v1` AS existing
    WHERE DATE(invocation_start_time) IN UNNEST(refresh_dates)
        AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
            WHERE c.project_id = existing.project_id AND c.bucket_start = TIMESTAMP_TRUNC(existing.invocation_start_time, HOUR));
    INSERT INTO `${project}.${analytics_dataset}.test_attempt_facts_v1` (`project_id`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `status`, `start_time`, `duration_ms`, `cached_locally`, `cached_remotely`, `execution_wall_time_nanos`, `setup_time_nanos`, `network_time_nanos`, `parse_time_nanos`, `fetch_time_nanos`, `queue_time_nanos`, `upload_time_nanos`, `process_outputs_time_nanos`, `id`, `run`, `shard`, `attempt`, `compact`, `tags`) SELECT `project_id`, `invocation_id`, `invocation_start_time`, `label`, `configuration_id`, `status`, `start_time`, `duration_ms`, `cached_locally`, `cached_remotely`, `execution_wall_time_nanos`, `setup_time_nanos`, `network_time_nanos`, `parse_time_nanos`, `fetch_time_nanos`, `queue_time_nanos`, `upload_time_nanos`, `process_outputs_time_nanos`, `id`, `run`, `shard`, `attempt`, `compact`, `tags` FROM test_attempt_refresh_rows;
    DELETE FROM `${project}.${analytics_dataset}.test_fact_snapshots_v1` AS existing
    WHERE DATE(bucket_start) IN UNNEST(refresh_dates)
        AND EXISTS (SELECT 1 FROM test_fact_refresh_candidates c
            WHERE c.project_id = existing.project_id AND c.bucket_start = existing.bucket_start);
    INSERT INTO `${project}.${analytics_dataset}.test_fact_snapshots_v1` (project_id, bucket_start, snapshot_at, had_running)
    SELECT h.project_id, h.bucket_start, refresh_started_at, h.running
    FROM test_fact_live_hours h JOIN test_fact_refresh_candidates c USING (project_id, bucket_start);
END IF;
DELETE FROM `${project}.${analytics_dataset}.test_fact_snapshots_v1` WHERE (project_id IS NULL OR had_running IS NULL)
    AND bucket_start >= TIMESTAMP '1970-01-01 00:00:00+00'
    AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR);
INSERT INTO `${project}.${analytics_dataset}.test_fact_snapshots_v1` (project_id, bucket_start, snapshot_at, had_running)
VALUES (NULL, TIMESTAMP_TRUNC(refresh_started_at, HOUR), refresh_started_at, NULL);
INSERT INTO `${project}.${analytics_dataset}.test_fact_snapshots_v1` (project_id, bucket_start, snapshot_at, had_running)
SELECT project_id, TIMESTAMP_TRUNC(refresh_started_at, HOUR), refresh_started_at, NULL
FROM test_fact_held_projects;
COMMIT TRANSACTION;