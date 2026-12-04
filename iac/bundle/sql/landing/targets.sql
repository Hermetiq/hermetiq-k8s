CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_targets` (
  `id` INT64,
  `project` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_targets` STRING,
  `label` STRING,
  `kind` STRING,
  `aspect` STRING,
  `success` BOOL,
  `test_size` STRING,
  `configuration_id` STRING,
  `failure_category` STRING,
  `root_cause` BOOL,
  `configured_at` TIMESTAMP,
  `completed_at` TIMESTAMP,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_targets`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_targets` STRING,
  ADD COLUMN IF NOT EXISTS `label` STRING,
  ADD COLUMN IF NOT EXISTS `kind` STRING,
  ADD COLUMN IF NOT EXISTS `aspect` STRING,
  ADD COLUMN IF NOT EXISTS `success` BOOL,
  ADD COLUMN IF NOT EXISTS `test_size` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `failure_category` STRING,
  ADD COLUMN IF NOT EXISTS `root_cause` BOOL,
  ADD COLUMN IF NOT EXISTS `configured_at` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `completed_at` TIMESTAMP;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_targets`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);