CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_cache_invocation_rollups` (
  `id` INT64,
  `project_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `day` TIMESTAMP,
  `hits` INT64,
  `misses` INT64,
  `hits_recorded` INT64,
  `misses_recorded` INT64,
  `full_capture` BOOL,
  `duration_histogram` JSON,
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

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_cache_invocation_rollups`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `day` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `hits` INT64,
  ADD COLUMN IF NOT EXISTS `misses` INT64,
  ADD COLUMN IF NOT EXISTS `hits_recorded` INT64,
  ADD COLUMN IF NOT EXISTS `misses_recorded` INT64,
  ADD COLUMN IF NOT EXISTS `full_capture` BOOL,
  ADD COLUMN IF NOT EXISTS `duration_histogram` JSON,
  ADD COLUMN IF NOT EXISTS `first_seen` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `last_seen` TIMESTAMP;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_cache_invocation_rollups`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);