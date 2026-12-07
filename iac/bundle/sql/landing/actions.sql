CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_actions` (
  `id` INT64,
  `project` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_actions` STRING,
  `label` STRING,
  `configuration_id` STRING,
  `success` BOOL,
  `type` STRING,
  `start_time` TIMESTAMP,
  `end_time` TIMESTAMP,
  `exit_code` INT64,
  `seq_num` INT64,
  `execution_strategy` STRING,
  `profile_duration_micros` INT64,
  `profile_start_offset_micros` INT64,
  `profile_thread_id` INT64,
  `critical_path_position` INT64,
  `critical_path_duration_micros` INT64,
  `primary_output_path` STRING,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_actions`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_actions` STRING,
  ADD COLUMN IF NOT EXISTS `label` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `success` BOOL,
  ADD COLUMN IF NOT EXISTS `type` STRING,
  ADD COLUMN IF NOT EXISTS `start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `end_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `exit_code` INT64,
  ADD COLUMN IF NOT EXISTS `seq_num` INT64,
  ADD COLUMN IF NOT EXISTS `execution_strategy` STRING,
  ADD COLUMN IF NOT EXISTS `profile_duration_micros` INT64,
  ADD COLUMN IF NOT EXISTS `profile_start_offset_micros` INT64,
  ADD COLUMN IF NOT EXISTS `profile_thread_id` INT64,
  ADD COLUMN IF NOT EXISTS `critical_path_position` INT64,
  ADD COLUMN IF NOT EXISTS `critical_path_duration_micros` INT64,
  ADD COLUMN IF NOT EXISTS `primary_output_path` STRING;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_actions`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);