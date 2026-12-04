CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_critical_path_entries` (
  `id` INT64,
  `project_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `position` INT64,
  `duration_seconds` FLOAT64,
  `pct_remote` FLOAT64,
  `task` STRING,
  `action_label` STRING,
  `phases` JSON,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project_id`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_critical_path_entries`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `position` INT64,
  ADD COLUMN IF NOT EXISTS `duration_seconds` FLOAT64,
  ADD COLUMN IF NOT EXISTS `pct_remote` FLOAT64,
  ADD COLUMN IF NOT EXISTS `task` STRING,
  ADD COLUMN IF NOT EXISTS `action_label` STRING,
  ADD COLUMN IF NOT EXISTS `phases` JSON;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_critical_path_entries`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);