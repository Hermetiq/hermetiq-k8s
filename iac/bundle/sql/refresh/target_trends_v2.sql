DECLARE refresh_started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP();
DECLARE refresh_id STRING DEFAULT GENERATE_UUID();
DECLARE refresh_dates ARRAY<DATE>;
DECLARE refresh_dates_sql STRING;
CREATE TEMP TABLE target_trend_live_hours AS
SELECT project, TIMESTAMP_TRUNC(start_time, HOUR) AS bucket_start,
    LOGICAL_OR(finish_time IS NULL AND start_time >= TIMESTAMP_SUB(refresh_started_at, INTERVAL 24 HOUR)) AS running, MAX(finish_time) AS finished
FROM `${project}.${landing_dataset}.${source_schema}_invocations`
WHERE project IS NOT NULL AND start_time > TIMESTAMP '1970-01-01 00:00:00+00'
    AND start_time < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
GROUP BY project, bucket_start;
CREATE TEMP TABLE target_trend_headers AS
SELECT project, bucket_start, snapshot_at, had_running
FROM `${project}.${analytics_dataset}.target_trend_rollups_v2`
WHERE project IS NOT NULL AND grouping_id = 3 AND bucket_start >= TIMESTAMP '1970-01-01 00:00:00+00'
    AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR);
CREATE TEMP TABLE target_trend_missing_hours AS
SELECT h.project, h.bucket_start
FROM target_trend_live_hours h LEFT JOIN target_trend_headers b USING (project, bucket_start)
WHERE b.project IS NULL;
CREATE TEMP TABLE target_trend_selected_missing_hours AS
(SELECT project, bucket_start FROM target_trend_missing_hours
WHERE bucket_start >= TIMESTAMP_SUB(TIMESTAMP_TRUNC(refresh_started_at, HOUR), INTERVAL 48 HOUR)
ORDER BY bucket_start DESC, project LIMIT 256)
UNION DISTINCT
(SELECT project, bucket_start FROM target_trend_missing_hours ORDER BY bucket_start, project LIMIT 256);
CREATE TEMP TABLE target_trend_held_projects AS
SELECT DISTINCT m.project FROM target_trend_missing_hours AS m
LEFT JOIN target_trend_selected_missing_hours AS s
    ON s.project = m.project AND s.bucket_start = m.bucket_start
WHERE s.bucket_start IS NULL;
CREATE TEMP TABLE target_trend_refresh_candidates AS
WITH cold AS (
    SELECT project, bucket_start FROM target_trend_headers
    WHERE snapshot_at < TIMESTAMP_SUB(refresh_started_at, INTERVAL 24 HOUR)
    ORDER BY snapshot_at, project, bucket_start LIMIT 128
)
SELECT COALESCE(h.project, b.project) AS project,
    COALESCE(h.bucket_start, b.bucket_start) AS bucket_start
FROM target_trend_live_hours h FULL OUTER JOIN target_trend_headers b USING (project, bucket_start)
WHERE b.project IS NOT NULL AND (h.project IS NULL OR h.running OR b.had_running
    OR h.finished >= TIMESTAMP_SUB(b.snapshot_at, INTERVAL 1 HOUR)
    OR h.bucket_start >= TIMESTAMP_TRUNC(TIMESTAMP_SUB(refresh_started_at, INTERVAL 1 HOUR), HOUR))
UNION DISTINCT SELECT project, bucket_start FROM target_trend_selected_missing_hours
UNION DISTINCT SELECT project, bucket_start FROM cold;
BEGIN TRANSACTION;
ASSERT NOT EXISTS (SELECT 1 FROM `${project}.${analytics_dataset}.target_trend_refresh_state_v2` AS state WHERE state.started_at > refresh_started_at)
 AS 'A newer analytics refresh has already claimed publication';
ASSERT NOT EXISTS (SELECT 1 FROM `${project}.${analytics_dataset}.target_trend_rollups_v2` WHERE project IS NULL AND grouping_id = 7 AND bucket_start >= TIMESTAMP '1970-01-01' AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR) AND snapshot_at > refresh_started_at)
 AS 'A newer analytics refresh has already published';
DELETE FROM `${project}.${analytics_dataset}.target_trend_refresh_state_v2` WHERE TRUE;
INSERT INTO `${project}.${analytics_dataset}.target_trend_refresh_state_v2` (started_at, owner_id, invalidated_at)
 VALUES (refresh_started_at, refresh_id, NULL);
INSERT INTO `${project}.${analytics_dataset}.target_trend_rollups_v2` (`project`, `bucket_start`, `label`, `kind`, `grouping_id`, `configured`, `runs`, `invocations`, `successes`, `failures`, `executed_runs`, `cached_runs`, `timed_runs`, `test_micros_sum`, `test_micros_min`, `test_micros_max`, `snapshot_at`, `had_running`)
SELECT project, TIMESTAMP_TRUNC(refresh_started_at, HOUR), NULL, NULL, 8,
    0, 0, 0, 0, 0, 0, 0, 0, NULL, NULL, NULL, refresh_started_at, NULL
FROM target_trend_held_projects;
COMMIT TRANSACTION;
SET refresh_dates = (SELECT ARRAY_AGG(DISTINCT DATE(bucket_start)) FROM target_trend_refresh_candidates);
IF ARRAY_LENGTH(refresh_dates) > 0 THEN
    -- Literal dates guarantee source partition pruning before ledger expansion.
    SET refresh_dates_sql = (SELECT STRING_AGG(FORMAT("DATE '%t'", d), ', ' ORDER BY d) FROM UNNEST(refresh_dates) d);
    EXECUTE IMMEDIATE REPLACE(r"""CREATE TEMP TABLE target_trend_refresh_rows AS
WITH invocations AS (
SELECT project, invocation_id, start_time, finish_time FROM (SELECT `project`, `invocation_id`, `start_time`, `finish_time`, `project` AS `project_id`, `start_time` AS `invocation_start_time` FROM `${project}.${landing_dataset}.${source_schema}_invocations` AS source WHERE source.`start_time` > TIMESTAMP '1970-01-01 00:00:00+00' AND source.`start_time` < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR) AND DATE(source.`start_time`) IN (__TARGET_TREND_PARTITION_DATES__) AND EXISTS (SELECT 1 FROM target_trend_refresh_candidates c WHERE c.project = source.`project` AND c.bucket_start = TIMESTAMP_TRUNC(source.`start_time`, HOUR)))
), invocation_hours AS (
SELECT project, TIMESTAMP_TRUNC(start_time, HOUR) AS bucket_start,
    LOGICAL_OR(finish_time IS NULL AND start_time >= TIMESTAMP_SUB(@refresh_started_at, INTERVAL 24 HOUR)) AS running
FROM invocations GROUP BY project, bucket_start
), targets AS (
WITH source AS (
SELECT project, invocation_id, invocation_start_time, label, configuration_id, aspect,
 id AS raw_id, id AS source_id, 0 AS ordinal, TRUE AS is_row, TRUE AS has_target,
 kind, test_size, configured_at, completed_at, success, failure_category, root_cause,
 (configured_at IS NOT NULL OR kind IS NOT NULL) AS configured, completed_at IS NOT NULL AS completed
FROM (SELECT `id`, `project`, `invocation_start_time`, `invocation_targets`, `label`, `kind`, `aspect`, `success`, `test_size`, `configuration_id`, `failure_category`, `root_cause`, `configured_at`, `completed_at`, `project` AS `project_id`, `invocation_targets` AS `invocation_id` FROM `${project}.${landing_dataset}.${source_schema}_targets` AS source WHERE source.`invocation_start_time` > TIMESTAMP '1970-01-01 00:00:00+00' AND source.`invocation_start_time` < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR) AND DATE(source.`invocation_start_time`) IN (__TARGET_TREND_PARTITION_DATES__) AND EXISTS (SELECT 1 FROM target_trend_refresh_candidates c WHERE c.project = source.`project` AND c.bucket_start = TIMESTAMP_TRUNC(source.`invocation_start_time`, HOUR)))
UNION ALL
SELECT project, invocation_id, invocation_start_time, JSON_VALUE(label), configuration_id, aspect,
 CAST(NULL AS INT64) AS id, id, ordinal, FALSE, phase <> 'root_cause',
 JSON_VALUE(JSON_QUERY_ARRAY(kinds)[SAFE_OFFSET(ordinal)]),
 JSON_VALUE(JSON_QUERY_ARRAY(test_sizes)[SAFE_OFFSET(ordinal)]),
 IF(phase = 'configured', TIMESTAMP_MICROS(LAX_INT64(JSON_QUERY_ARRAY(at_micros)[SAFE_OFFSET(ordinal)])), NULL),
 IF(phase IN ('succeeded', 'failed'), TIMESTAMP_MICROS(LAX_INT64(JSON_QUERY_ARRAY(at_micros)[SAFE_OFFSET(ordinal)])), NULL),
 IF(phase IN ('succeeded', 'failed'), phase = 'succeeded', NULL), CAST(NULL AS STRING), phase = 'root_cause',
 phase = 'configured', phase IN ('succeeded', 'failed')
FROM (SELECT `id`, `project`, `invocation_id`, `invocation_start_time`, `phase`, `configuration_id`, `aspect`, `labels`, `kinds`, `test_sizes`, `at_micros`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_target_ledger` AS source WHERE source.`invocation_start_time` > TIMESTAMP '1970-01-01 00:00:00+00' AND source.`invocation_start_time` < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR) AND DATE(source.`invocation_start_time`) IN (__TARGET_TREND_PARTITION_DATES__) AND EXISTS (SELECT 1 FROM target_trend_refresh_candidates c WHERE c.project = source.`project` AND c.bucket_start = TIMESTAMP_TRUNC(source.`invocation_start_time`, HOUR))) CROSS JOIN UNNEST(JSON_QUERY_ARRAY(labels)) AS label WITH OFFSET AS ordinal
), merged AS (
SELECT project, invocation_id, invocation_start_time, label, configuration_id, aspect,
 MAX(raw_id) AS id, COUNTIF(is_row) = 0 AS compact,
 COALESCE(LOGICAL_OR(root_cause), FALSE) AS root_cause,
 ARRAY_AGG(IF(configured, STRUCT(kind, test_size, configured_at), NULL) IGNORE NULLS
   ORDER BY configured_at DESC, is_row DESC, source_id DESC, ordinal DESC LIMIT 1)[SAFE_OFFSET(0)] AS configured,
 ARRAY_AGG(IF(completed, STRUCT(success, failure_category, completed_at), NULL) IGNORE NULLS
   ORDER BY completed_at DESC, success DESC, is_row DESC, source_id DESC, ordinal DESC LIMIT 1)[SAFE_OFFSET(0)] AS completed,
 ARRAY_AGG(IF(is_row, STRUCT(kind, test_size, success, failure_category, completed_at), NULL) IGNORE NULLS
   ORDER BY source_id DESC LIMIT 1)[SAFE_OFFSET(0)] AS raw_metadata
FROM source GROUP BY project, invocation_id, invocation_start_time, label, configuration_id, aspect
HAVING LOGICAL_OR(has_target)
)
SELECT id, project, project AS project_id, invocation_id, invocation_id AS invocation_targets,
 invocation_start_time, label, configuration_id, aspect,
 COALESCE(configured.kind, raw_metadata.kind) AS kind,
 COALESCE(configured.test_size, raw_metadata.test_size) AS test_size,
 configured.configured_at, completed.completed_at, COALESCE(completed.success, raw_metadata.success) AS success,
 IF(completed.success, NULL, COALESCE(completed.failure_category,
   IF(completed.completed_at IS NOT DISTINCT FROM raw_metadata.completed_at AND raw_metadata.success = FALSE,
      raw_metadata.failure_category, NULL))) AS failure_category, root_cause, compact FROM merged
), summaries AS (
WITH expanded AS (
SELECT id, project, invocation_id, invocation_start_time, configuration_id,
 cached_locally, cached_remotely, execution_strategy, start_micros, duration_ms,
 runs, shards, attempts, total_run_counts, total_num_cached,
 JSON_VALUE(label) AS label, ordinal,
 IF(JSON_TYPE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) = 'string',
  SAFE.PARSE_JSON(JSON_VALUE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)])),
  JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) AS detail
FROM (SELECT `id`, `project`, `invocation_id`, `invocation_start_time`, `level`, `configuration_id`, `cached_locally`, `cached_remotely`, `execution_strategy`, `labels`, `start_micros`, `duration_ms`, `runs`, `shards`, `attempts`, `total_run_counts`, `total_num_cached`, `analytics_details`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_ledger` AS source WHERE source.`invocation_start_time` > TIMESTAMP '1970-01-01 00:00:00+00' AND source.`invocation_start_time` < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR) AND DATE(source.`invocation_start_time`) IN (__TARGET_TREND_PARTITION_DATES__) AND EXISTS (SELECT 1 FROM target_trend_refresh_candidates c WHERE c.project = source.`project` AND c.bucket_start = TIMESTAMP_TRUNC(source.`invocation_start_time`, HOUR))) CROSS JOIN UNNEST(JSON_QUERY_ARRAY(labels)) AS label WITH OFFSET AS ordinal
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
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, total_run_count, total_num_cached, first_start_time, total_run_duration_ms, last_stop_time, run_count, attempt_count, shard_count, id AS source_id, FALSE AS compact, 0 AS ordinal FROM (SELECT `id`, `project`, `invocation_start_time`, `invocation_id`, `label`, `configuration_id`, `status`, `total_run_count`, `run_count`, `attempt_count`, `shard_count`, `total_num_cached`, `first_start_time`, `last_stop_time`, `total_run_duration_ms`, `project` AS `project_id` FROM `${project}.${landing_dataset}.${source_schema}_test_summaries` AS source WHERE source.`invocation_start_time` > TIMESTAMP '1970-01-01 00:00:00+00' AND source.`invocation_start_time` < TIMESTAMP_ADD(@refresh_started_at, INTERVAL 1 HOUR) AND DATE(source.`invocation_start_time`) IN (__TARGET_TREND_PARTITION_DATES__) AND EXISTS (SELECT 1 FROM target_trend_refresh_candidates c WHERE c.project = source.`project` AND c.bucket_start = TIMESTAMP_TRUNC(source.`invocation_start_time`, HOUR)))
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
), facts AS (
    SELECT t.project, TIMESTAMP_TRUNC(t.invocation_start_time, HOUR) AS bucket_start,
        t.label, COALESCE(t.kind, '') AS kind, t.invocation_id,
        t.configured_at IS NOT NULL AS configured,
        t.completed_at IS NOT NULL AS completed,
        COALESCE(t.success, FALSE) AS success,
        s.total_run_count > s.total_num_cached AS executed,
        s.total_run_count > 0 AND s.total_run_count <= s.total_num_cached AS cached,
        IF(s.total_run_count > s.total_num_cached AND s.total_run_duration_ms > 0,
            s.total_run_duration_ms * 1000, NULL) AS test_micros
    FROM targets t
    JOIN invocations i
      ON i.project = t.project AND i.invocation_id = t.invocation_id
      AND i.start_time = t.invocation_start_time
    LEFT JOIN summaries s
      ON s.project = t.project AND s.invocation_id = t.invocation_id
      AND s.invocation_start_time = t.invocation_start_time
      AND s.label = t.label AND s.configuration_id = t.configuration_id
      AND COALESCE(t.aspect, '') = ''
    WHERE (t.configured_at IS NOT NULL OR t.completed_at IS NOT NULL) AND COALESCE(t.aspect, '') = ''
), aggregated AS (
SELECT project, bucket_start, label, kind,
    GROUPING(label) * 2 + GROUPING(kind) AS grouping_id,
    COUNTIF(configured) AS configured,
    COUNTIF(completed) AS runs,
    COUNT(DISTINCT IF(completed, invocation_id, NULL)) AS invocations,
    COUNTIF(completed AND success) AS successes,
    COUNTIF(completed AND NOT success) AS failures,
    COUNTIF(completed AND executed) AS executed_runs,
    COUNTIF(completed AND cached) AS cached_runs,
    COUNT(IF(completed, test_micros, NULL)) AS timed_runs,
    SUM(IF(completed, test_micros, NULL)) AS test_micros_sum,
    MIN(IF(completed, test_micros, NULL)) AS test_micros_min,
    MAX(IF(completed, test_micros, NULL)) AS test_micros_max
FROM facts
GROUP BY GROUPING SETS (
    (project, bucket_start, label, kind),
    (project, bucket_start, label),
    (project, bucket_start)
)
)
SELECT h.project, h.bucket_start, label, kind, COALESCE(grouping_id, 3) AS grouping_id,
    COALESCE(configured, 0) AS configured, COALESCE(runs, 0) AS runs,
    COALESCE(invocations, 0) AS invocations, COALESCE(successes, 0) AS successes,
    COALESCE(failures, 0) AS failures, COALESCE(executed_runs, 0) AS executed_runs,
    COALESCE(cached_runs, 0) AS cached_runs, COALESCE(timed_runs, 0) AS timed_runs,
    test_micros_sum, test_micros_min, test_micros_max, @refresh_started_at AS snapshot_at,
    IF(COALESCE(grouping_id, 3) = 3, h.running, NULL) AS had_running
FROM invocation_hours h LEFT JOIN aggregated a USING (project, bucket_start)""", '__TARGET_TREND_PARTITION_DATES__', refresh_dates_sql) USING refresh_started_at AS refresh_started_at;
END IF;
-- CDC tables cannot be read inside a BigQuery transaction. Finish source reads
-- first, then atomically publish only ordinary destination-table mutations.
BEGIN TRANSACTION;
ASSERT (SELECT COUNT(*) FROM `${project}.${analytics_dataset}.target_trend_refresh_state_v2` WHERE owner_id = refresh_id) = 1
 AS 'A newer analytics refresh has replaced this publication claim';
ASSERT NOT EXISTS (
    SELECT 1 FROM `${project}.${analytics_dataset}.target_trend_rollups_v2` WHERE project IS NULL AND grouping_id = 7
        AND bucket_start >= TIMESTAMP '1970-01-01 00:00:00+00'
        AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR)
        AND snapshot_at > refresh_started_at
) AS 'A newer target trend refresh has already published';
IF ARRAY_LENGTH(refresh_dates) > 0 THEN
    DELETE FROM `${project}.${analytics_dataset}.target_trend_rollups_v2` AS existing
    WHERE DATE(bucket_start) IN UNNEST(refresh_dates)
        AND EXISTS (SELECT 1 FROM target_trend_refresh_candidates c
            WHERE c.project = existing.project AND c.bucket_start = existing.bucket_start);
    INSERT INTO `${project}.${analytics_dataset}.target_trend_rollups_v2` (`project`, `bucket_start`, `label`, `kind`, `grouping_id`, `configured`, `runs`, `invocations`, `successes`, `failures`, `executed_runs`, `cached_runs`, `timed_runs`, `test_micros_sum`, `test_micros_min`, `test_micros_max`, `snapshot_at`, `had_running`) SELECT `project`, `bucket_start`, `label`, `kind`, `grouping_id`, `configured`, `runs`, `invocations`, `successes`, `failures`, `executed_runs`, `cached_runs`, `timed_runs`, `test_micros_sum`, `test_micros_min`, `test_micros_max`, `snapshot_at`, `had_running` FROM target_trend_refresh_rows;
END IF;
DELETE FROM `${project}.${analytics_dataset}.target_trend_rollups_v2` WHERE ((project IS NULL AND grouping_id = 7) OR (project IS NOT NULL AND grouping_id = 8))
    AND bucket_start >= TIMESTAMP '1970-01-01 00:00:00+00'
    AND bucket_start < TIMESTAMP_ADD(refresh_started_at, INTERVAL 1 HOUR);
INSERT INTO `${project}.${analytics_dataset}.target_trend_rollups_v2` (`project`, `bucket_start`, `label`, `kind`, `grouping_id`, `configured`, `runs`, `invocations`, `successes`, `failures`, `executed_runs`, `cached_runs`, `timed_runs`, `test_micros_sum`, `test_micros_min`, `test_micros_max`, `snapshot_at`, `had_running`) VALUES (
    NULL, TIMESTAMP_TRUNC(refresh_started_at, HOUR), NULL, NULL, 7,
    0, 0, 0, 0, 0, 0, 0, 0, NULL, NULL, NULL, refresh_started_at, NULL
);
INSERT INTO `${project}.${analytics_dataset}.target_trend_rollups_v2` (`project`, `bucket_start`, `label`, `kind`, `grouping_id`, `configured`, `runs`, `invocations`, `successes`, `failures`, `executed_runs`, `cached_runs`, `timed_runs`, `test_micros_sum`, `test_micros_min`, `test_micros_max`, `snapshot_at`, `had_running`)
SELECT project, TIMESTAMP_TRUNC(refresh_started_at, HOUR), NULL, NULL, 8,
    0, 0, 0, 0, 0, 0, 0, 0, NULL, NULL, NULL, refresh_started_at, NULL
FROM target_trend_held_projects;
COMMIT TRANSACTION;