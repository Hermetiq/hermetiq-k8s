CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_tags` (
  `id` INT64,
  `invocation_start_time` TIMESTAMP,
  `invocation_tags` STRING,
  `project_tags` STRING,
  `key` STRING,
  `value` STRING,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project_tags`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_tags`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_tags` STRING,
  ADD COLUMN IF NOT EXISTS `project_tags` STRING,
  ADD COLUMN IF NOT EXISTS `key` STRING,
  ADD COLUMN IF NOT EXISTS `value` STRING;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_tags`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);