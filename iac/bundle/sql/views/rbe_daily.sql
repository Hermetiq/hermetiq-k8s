SELECT project_id, DATE(invocation_start_time) AS day, COUNT(*) AS actions,
COUNTIF(COALESCE(cached_result, false)) AS cached_actions,
COUNTIF(NOT COALESCE(cached_result, false)) AS executed_actions,
SUM(cost) AS known_action_cost, COUNTIF(cost IS NULL) AS actions_without_cost,
AVG(IF(NOT COALESCE(cached_result, false) AND execution_completed_timestamp IS NOT NULL AND execution_start_timestamp IS NOT NULL AND execution_completed_timestamp >= execution_start_timestamp, TIMESTAMP_DIFF(execution_completed_timestamp,execution_start_timestamp,MICROSECOND), NULL)) AS mean_execution_micros
FROM `${project}.${analytics_dataset}.remote_actions` GROUP BY project_id,day