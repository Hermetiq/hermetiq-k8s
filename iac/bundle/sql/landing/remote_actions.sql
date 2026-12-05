CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_remote_actions` (
  `id` INT64,
  `project_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `digest` STRING,
  `action_id` STRING,
  `target_id` STRING,
  `mnemonic` STRING,
  `worker_node` STRING,
  `worker_pod` STRING,
  `queued_timestamp` TIMESTAMP,
  `worker_start_timestamp` TIMESTAMP,
  `worker_completed_timestamp` TIMESTAMP,
  `input_fetch_start_timestamp` TIMESTAMP,
  `input_fetch_completed_timestamp` TIMESTAMP,
  `execution_start_timestamp` TIMESTAMP,
  `execution_completed_timestamp` TIMESTAMP,
  `output_upload_start_timestamp` TIMESTAMP,
  `output_upload_completed_timestamp` TIMESTAMP,
  `posix_user_time_nanos` INT64,
  `posix_system_time_nanos` INT64,
  `posix_block_input_operations` INT64,
  `posix_block_output_operations` INT64,
  `cost` FLOAT64,
  `exit_code` INT64,
  `cached_result` BOOL,
  `status_code` INT64,
  `output_paths_hash` STRING(64),
  `output_digests` JSON,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project_id`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_remote_actions`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `digest` STRING,
  ADD COLUMN IF NOT EXISTS `action_id` STRING,
  ADD COLUMN IF NOT EXISTS `target_id` STRING,
  ADD COLUMN IF NOT EXISTS `mnemonic` STRING,
  ADD COLUMN IF NOT EXISTS `worker_node` STRING,
  ADD COLUMN IF NOT EXISTS `worker_pod` STRING,
  ADD COLUMN IF NOT EXISTS `queued_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `worker_start_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `worker_completed_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `input_fetch_start_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `input_fetch_completed_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `execution_start_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `execution_completed_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `output_upload_start_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `output_upload_completed_timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `posix_user_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `posix_system_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `posix_block_input_operations` INT64,
  ADD COLUMN IF NOT EXISTS `posix_block_output_operations` INT64,
  ADD COLUMN IF NOT EXISTS `cost` FLOAT64,
  ADD COLUMN IF NOT EXISTS `exit_code` INT64,
  ADD COLUMN IF NOT EXISTS `cached_result` BOOL,
  ADD COLUMN IF NOT EXISTS `status_code` INT64,
  ADD COLUMN IF NOT EXISTS `output_paths_hash` STRING(64),
  ADD COLUMN IF NOT EXISTS `output_digests` JSON;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_remote_actions`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);