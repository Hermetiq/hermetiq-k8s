CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_projects` (
  `id` STRING,
  `name` STRING,
  `created_at` TIMESTAMP,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`id`) NOT ENFORCED
)
CLUSTER BY `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_projects`
  ADD COLUMN IF NOT EXISTS `id` STRING,
  ADD COLUMN IF NOT EXISTS `name` STRING,
  ADD COLUMN IF NOT EXISTS `created_at` TIMESTAMP;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_projects`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);