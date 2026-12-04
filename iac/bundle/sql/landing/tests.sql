CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_tests` (
  `id` INT64,
  `project` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_tests` STRING,
  `label` STRING,
  `configuration_id` STRING,
  `status` STRING,
  `attempt` INT64,
  `run` INT64,
  `shard` INT64,
  `start_time` TIMESTAMP,
  `duration_ms` INT64,
  `cached_locally` BOOL,
  `execution_wall_time_nanos` INT64,
  `setup_time_nanos` INT64,
  `network_time_nanos` INT64,
  `parse_time_nanos` INT64,
  `fetch_time_nanos` INT64,
  `queue_time_nanos` INT64,
  `upload_time_nanos` INT64,
  `process_outputs_time_nanos` INT64,
  `execution_strategy` STRING,
  `exit_code` INT64,
  `cached_remotely` BOOL,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_tests`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_tests` STRING,
  ADD COLUMN IF NOT EXISTS `label` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `status` STRING,
  ADD COLUMN IF NOT EXISTS `attempt` INT64,
  ADD COLUMN IF NOT EXISTS `run` INT64,
  ADD COLUMN IF NOT EXISTS `shard` INT64,
  ADD COLUMN IF NOT EXISTS `start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `duration_ms` INT64,
  ADD COLUMN IF NOT EXISTS `cached_locally` BOOL,
  ADD COLUMN IF NOT EXISTS `execution_wall_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `setup_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `network_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `parse_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `fetch_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `queue_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `upload_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `process_outputs_time_nanos` INT64,
  ADD COLUMN IF NOT EXISTS `execution_strategy` STRING,
  ADD COLUMN IF NOT EXISTS `exit_code` INT64,
  ADD COLUMN IF NOT EXISTS `cached_remotely` BOOL;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_tests`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);