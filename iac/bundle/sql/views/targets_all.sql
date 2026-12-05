WITH source AS (
SELECT project, invocation_id, invocation_start_time, label, configuration_id, aspect,
 id AS raw_id, id AS source_id, 0 AS ordinal, TRUE AS is_row, TRUE AS has_target,
 kind, test_size, configured_at, completed_at, success, failure_category, root_cause,
 (configured_at IS NOT NULL OR kind IS NOT NULL) AS configured, completed_at IS NOT NULL AS completed
FROM `${project}.${analytics_dataset}.targets`
UNION ALL
SELECT project, invocation_id, invocation_start_time, JSON_VALUE(label), configuration_id, aspect,
 CAST(NULL AS INT64) AS id, id, ordinal, FALSE, phase <> 'root_cause',
 JSON_VALUE(JSON_QUERY_ARRAY(kinds)[SAFE_OFFSET(ordinal)]),
 JSON_VALUE(JSON_QUERY_ARRAY(test_sizes)[SAFE_OFFSET(ordinal)]),
 IF(phase = 'configured', TIMESTAMP_MICROS(LAX_INT64(JSON_QUERY_ARRAY(at_micros)[SAFE_OFFSET(ordinal)])), NULL),
 IF(phase IN ('succeeded', 'failed'), TIMESTAMP_MICROS(LAX_INT64(JSON_QUERY_ARRAY(at_micros)[SAFE_OFFSET(ordinal)])), NULL),
 IF(phase IN ('succeeded', 'failed'), phase = 'succeeded', NULL), CAST(NULL AS STRING), phase = 'root_cause',
 phase = 'configured', phase IN ('succeeded', 'failed')
FROM `${project}.${analytics_dataset}.target_ledger` CROSS JOIN UNNEST(JSON_QUERY_ARRAY(labels)) AS label WITH OFFSET AS ordinal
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