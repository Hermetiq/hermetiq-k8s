CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_olap_heartbeat_cache` (
  `stream_id` STRING,
  `emitted_at` TIMESTAMP,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`stream_id`) NOT ENFORCED
)
CLUSTER BY `stream_id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_olap_heartbeat_cache`
  ADD COLUMN IF NOT EXISTS `stream_id` STRING,
  ADD COLUMN IF NOT EXISTS `emitted_at` TIMESTAMP;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_olap_heartbeat_cache`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);