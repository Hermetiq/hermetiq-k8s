CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_test_tags` (
  `project` STRING,
  `invocation_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `label` STRING,
  `configuration_id` STRING,
  `tags` JSON,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `project`, `invocation_id`, `label`, `configuration_id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `invocation_id`, `label`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_test_tags`
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `label` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `tags` JSON;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_test_tags`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);