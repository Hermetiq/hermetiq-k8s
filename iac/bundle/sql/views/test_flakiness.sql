SELECT project, DATE(invocation_start_time) AS day, label, configuration_id, COUNT(*) AS attempts,
COUNTIF(status='PASSED') AS passed_attempts,
COUNTIF(status='FLAKY') AS flaky_statuses,
COUNTIF(attempt > 1) AS retried_attempts,
COUNTIF(status IN ('FAILED','TIMEOUT','FLAKY','REMOTE_FAILURE','FAILED_TO_BUILD','TOOL_HALTED_BEFORE_TESTING')) AS unsuccessful_attempts,
COUNTIF(status='PASSED')>0 AND COUNTIF(status IN ('FAILED','TIMEOUT','REMOTE_FAILURE'))>0 AS observed_mixed_results
FROM `${project}.${analytics_dataset}.tests_all` GROUP BY project,day,label,configuration_id