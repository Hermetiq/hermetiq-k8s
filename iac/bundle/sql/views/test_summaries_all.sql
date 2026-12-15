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
SELECT id, project, invocation_id, invocation_start_time, label, configuration_id, status, total_run_count, total_num_cached, first_start_time, total_run_duration_ms, last_stop_time, run_count, attempt_count, shard_count, id AS source_id, FALSE AS compact, 0 AS ordinal FROM `${project}.${analytics_dataset}.test_summaries`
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
LEFT JOIN `${project}.${analytics_dataset}.test_tags` tag_rows ON tag_rows.project = merged.project AND tag_rows.invocation_id = merged.invocation_id
 AND tag_rows.invocation_start_time = merged.invocation_start_time AND tag_rows.label = merged.label
 AND tag_rows.configuration_id = merged.configuration_id