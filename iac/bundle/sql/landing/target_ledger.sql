CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_target_ledger` (
  `id` INT64,
  `project` STRING,
  `invocation_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `phase` STRING,
  `configuration_id` STRING,
  `aspect` STRING,
  `labels` JSON,
  `kinds` JSON,
  `test_sizes` JSON,
  `at_micros` JSON,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_target_ledger`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `phase` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `aspect` STRING,
  ADD COLUMN IF NOT EXISTS `labels` JSON,
  ADD COLUMN IF NOT EXISTS `kinds` JSON,
  ADD COLUMN IF NOT EXISTS `test_sizes` JSON,
  ADD COLUMN IF NOT EXISTS `at_micros` JSON;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_target_ledger`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);