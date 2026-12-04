CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_test_ledger` (
  `id` INT64,
  `project` STRING,
  `invocation_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `level` STRING,
  `configuration_id` STRING,
  `cached_locally` BOOL,
  `cached_remotely` BOOL,
  `execution_strategy` STRING,
  `labels` JSON,
  `start_micros` JSON,
  `duration_ms` JSON,
  `runs` JSON,
  `shards` JSON,
  `attempts` JSON,
  `total_run_counts` JSON,
  `total_num_cached` JSON,
  `analytics_details` JSON,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_test_ledger`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `level` STRING,
  ADD COLUMN IF NOT EXISTS `configuration_id` STRING,
  ADD COLUMN IF NOT EXISTS `cached_locally` BOOL,
  ADD COLUMN IF NOT EXISTS `cached_remotely` BOOL,
  ADD COLUMN IF NOT EXISTS `execution_strategy` STRING,
  ADD COLUMN IF NOT EXISTS `labels` JSON,
  ADD COLUMN IF NOT EXISTS `start_micros` JSON,
  ADD COLUMN IF NOT EXISTS `duration_ms` JSON,
  ADD COLUMN IF NOT EXISTS `runs` JSON,
  ADD COLUMN IF NOT EXISTS `shards` JSON,
  ADD COLUMN IF NOT EXISTS `attempts` JSON,
  ADD COLUMN IF NOT EXISTS `total_run_counts` JSON,
  ADD COLUMN IF NOT EXISTS `total_num_cached` JSON,
  ADD COLUMN IF NOT EXISTS `analytics_details` JSON;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_test_ledger`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);