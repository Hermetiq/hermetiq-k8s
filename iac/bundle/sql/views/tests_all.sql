SELECT merged.* EXCEPT (compact), tag_rows.tags, merged.compact FROM (
WITH expanded AS (
SELECT id, project, invocation_id, invocation_start_time, configuration_id,
 cached_locally, cached_remotely, execution_strategy, start_micros, duration_ms,
 runs, shards, attempts, total_run_counts, total_num_cached,
 JSON_VALUE(label) AS label, ordinal,
 IF(JSON_TYPE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) = 'string',
  SAFE.PARSE_JSON(JSON_VALUE(JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)])),
  JSON_QUERY_ARRAY(analytics_details)[SAFE_OFFSET(ordinal)]) AS detail
FROM `${project}.${analytics_dataset}.test_ledger` CROSS JOIN UNNEST(JSON_QUERY_ARRAY(labels)) AS label WITH OFFSET AS ordinal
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
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, attempt, run, shard, start_time, duration_ms, cached_locally, cached_remotely, execution_strategy, execution_wall_time_nanos, setup_time_nanos, network_time_nanos, parse_time_nanos, fetch_time_nanos, queue_time_nanos, upload_time_nanos, process_outputs_time_nanos, exit_code, id AS source_id, FALSE AS compact, 0 AS ordinal FROM `${project}.${analytics_dataset}.tests`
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
LEFT JOIN `${project}.${analytics_dataset}.test_tags` tag_rows ON tag_rows.project = merged.project AND tag_rows.invocation_id = merged.invocation_id
 AND tag_rows.invocation_start_time = merged.invocation_start_time AND tag_rows.label = merged.label
 AND tag_rows.configuration_id = merged.configuration_id