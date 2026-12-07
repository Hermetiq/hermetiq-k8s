CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_cache_event_rollups` (
  `id` INT64,
  `project_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `day` TIMESTAMP,
  `target_id` STRING,
  `mnemonic` STRING,
  `hits` INT64,
  `misses` INT64,
  `bytes` INT64,
  `hit_bytes` INT64,
  `duration_micros` INT64,
  `hit_duration_micros` INT64,
  `first_seen` TIMESTAMP,
  `last_seen` TIMESTAMP,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project_id`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_cache_event_rollups`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `day` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `target_id` STRING,
  ADD COLUMN IF NOT EXISTS `mnemonic` STRING,
  ADD COLUMN IF NOT EXISTS `hits` INT64,
  ADD COLUMN IF NOT EXISTS `misses` INT64,
  ADD COLUMN IF NOT EXISTS `bytes` INT64,
  ADD COLUMN IF NOT EXISTS `hit_bytes` INT64,
  ADD COLUMN IF NOT EXISTS `duration_micros` INT64,
  ADD COLUMN IF NOT EXISTS `hit_duration_micros` INT64,
  ADD COLUMN IF NOT EXISTS `first_seen` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `last_seen` TIMESTAMP;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_cache_event_rollups`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);