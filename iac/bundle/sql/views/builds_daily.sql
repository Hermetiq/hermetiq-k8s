SELECT project, DATE(start_time) AS day, COUNT(*) AS builds,
COUNTIF(exit_code = 0 AND finish_time IS NOT NULL) AS succeeded_builds,
COUNTIF(exit_code IS NOT NULL AND exit_code != 0 AND finish_time IS NOT NULL) AS failed_builds,
COUNTIF(finish_time IS NULL OR exit_code IS NULL) AS incomplete_builds,
AVG(IF(finish_time IS NOT NULL AND finish_time >= start_time, TIMESTAMP_DIFF(finish_time,start_time,MILLISECOND), NULL)) AS mean_duration_ms,
APPROX_QUANTILES(IF(finish_time IS NOT NULL AND finish_time >= start_time, TIMESTAMP_DIFF(finish_time,start_time,MILLISECOND), NULL),100 IGNORE NULLS)[OFFSET(50)] AS p50_duration_ms,
APPROX_QUANTILES(IF(finish_time IS NOT NULL AND finish_time >= start_time, TIMESTAMP_DIFF(finish_time,start_time,MILLISECOND), NULL),100 IGNORE NULLS)[OFFSET(95)] AS p95_duration_ms
FROM `${project}.${analytics_dataset}.invocations` GROUP BY project,day