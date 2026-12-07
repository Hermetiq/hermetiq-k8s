CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_action_data` (
  `id` INT64,
  `project_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_actions_data` STRING,
  `mnemonic` STRING,
  `executed` INT64,
  `created` INT64,
  `first_started_ms` INT64,
  `last_ended_ms` INT64,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project_id`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_action_data`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_actions_data` STRING,
  ADD COLUMN IF NOT EXISTS `mnemonic` STRING,
  ADD COLUMN IF NOT EXISTS `executed` INT64,
  ADD COLUMN IF NOT EXISTS `created` INT64,
  ADD COLUMN IF NOT EXISTS `first_started_ms` INT64,
  ADD COLUMN IF NOT EXISTS `last_ended_ms` INT64;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_action_data`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);