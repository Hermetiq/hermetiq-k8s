CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_workers` (
  `id` INT64,
  `node_name` STRING,
  `os` STRING,
  `arch` STRING,
  `instance_type` STRING,
  `region` STRING,
  `zone` STRING,
  `capacity_type` STRING,
  `hourly_cost` FLOAT64,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`id`) NOT ENFORCED
)
CLUSTER BY `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_workers`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `node_name` STRING,
  ADD COLUMN IF NOT EXISTS `os` STRING,
  ADD COLUMN IF NOT EXISTS `arch` STRING,
  ADD COLUMN IF NOT EXISTS `instance_type` STRING,
  ADD COLUMN IF NOT EXISTS `region` STRING,
  ADD COLUMN IF NOT EXISTS `zone` STRING,
  ADD COLUMN IF NOT EXISTS `capacity_type` STRING,
  ADD COLUMN IF NOT EXISTS `hourly_cost` FLOAT64;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_workers`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);