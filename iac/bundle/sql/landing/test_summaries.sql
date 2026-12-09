CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_test_summaries` (
  `id` INT64,
  `project` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `label` STRING,
  `configuration_id` STRING,
  `status` STRING,
  `total_run_count` INT64,
  `run_count` INT64,
  `attempt_count` INT64,
  `shard_count` INT64,
  `total_num_cached` INT64,
  `first_start_time` TIMESTAMP,
  `last_stop_time` TIMESTAMP,
  `total_run_duration_ms` INT64,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_test_summaries`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `label` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `status` STRING,
  ADD COLUMN IF NOT EXISTS `total_run_count` INT64,
  ADD COLUMN IF NOT EXISTS `run_count` INT64,
  ADD COLUMN IF NOT EXISTS `attempt_count` INT64,
  ADD COLUMN IF NOT EXISTS `shard_count` INT64,
  ADD COLUMN IF NOT EXISTS `total_num_cached` INT64,
  ADD COLUMN IF NOT EXISTS `first_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `last_stop_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `total_run_duration_ms` INT64;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_test_summaries`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);