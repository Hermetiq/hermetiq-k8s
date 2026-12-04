CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_ci_contexts` (
  `id` INT64,
  `project` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `provider` STRING,
  `state` STRING,
  `exit_status` INT64,
  `started_at` TIMESTAMP,
  `finished_at` TIMESTAMP,
  `last_event_received_at` TIMESTAMP,
  `run_id` STRING,
  `build_number` STRING,
  `pipeline_slug` STRING,
  `pipeline_name` STRING,
  `workflow` STRING,
  `job_id` STRING,
  `job_name` STRING,
  `step_key` STRING,
  `pull_request_number` STRING,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_ci_contexts`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `provider` STRING,
  ADD COLUMN IF NOT EXISTS `state` STRING,
  ADD COLUMN IF NOT EXISTS `exit_status` INT64,
  ADD COLUMN IF NOT EXISTS `started_at` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `finished_at` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `last_event_received_at` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `run_id` STRING,
  ADD COLUMN IF NOT EXISTS `build_number` STRING,
  ADD COLUMN IF NOT EXISTS `pipeline_slug` STRING,
  ADD COLUMN IF NOT EXISTS `pipeline_name` STRING,
  ADD COLUMN IF NOT EXISTS `workflow` STRING,
  ADD COLUMN IF NOT EXISTS `job_id` STRING,
  ADD COLUMN IF NOT EXISTS `job_name` STRING,
  ADD COLUMN IF NOT EXISTS `step_key` STRING,
  ADD COLUMN IF NOT EXISTS `pull_request_number` STRING;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_ci_contexts`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);