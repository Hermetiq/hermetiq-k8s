CREATE TABLE IF NOT EXISTS `${project}.${landing_dataset}.${source_schema}_cache_events` (
  `id` INT64,
  `project_id` STRING,
  `invocation_start_time` TIMESTAMP,
  `invocation_id` STRING,
  `action_id` STRING,
  `target_id` STRING,
  `mnemonic` STRING,
  `digest_hash` STRING,
  `digest_size` INT64,
  `hit` BOOL,
  `duration_micros` INT64,
  `timestamp` TIMESTAMP,
  `input_root_digest` STRING,
  `input_root_size` INT64,
  `command_digest` STRING,
  `command_size` INT64,
  `environment_hash` STRING,
  `platform_hash` STRING,
  `output_paths_hash` STRING(64),
  `output_paths_sans_platform_suffix_hash` STRING(64),
  `enriched_at` TIMESTAMP,
  `enrich_attempts` INT64,
  `miss_reason` STRING,
  `datastream_metadata` STRUCT<`uuid` STRING, `source_timestamp` INT64>,
  PRIMARY KEY (`invocation_start_time`, `id`) NOT ENFORCED
)
PARTITION BY DATE(`invocation_start_time`)
CLUSTER BY `project_id`, `invocation_start_time`, `id`
OPTIONS(
  max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND,
  labels = [('hermetiq_landing_layout', 'verified')]
);

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_cache_events`
  ADD COLUMN IF NOT EXISTS `id` INT64,
  ADD COLUMN IF NOT EXISTS `project_id` STRING,
  ADD COLUMN IF NOT EXISTS `invocation_start_time` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `invocation_id` STRING,
  ADD COLUMN IF NOT EXISTS `action_id` STRING,
  ADD COLUMN IF NOT EXISTS `target_id` STRING,
  ADD COLUMN IF NOT EXISTS `mnemonic` STRING,
  ADD COLUMN IF NOT EXISTS `digest_hash` STRING,
  ADD COLUMN IF NOT EXISTS `digest_size` INT64,
  ADD COLUMN IF NOT EXISTS `hit` BOOL,
  ADD COLUMN IF NOT EXISTS `duration_micros` INT64,
  ADD COLUMN IF NOT EXISTS `timestamp` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `input_root_digest` STRING,
  ADD COLUMN IF NOT EXISTS `input_root_size` INT64,
  ADD COLUMN IF NOT EXISTS `command_digest` STRING,
  ADD COLUMN IF NOT EXISTS `command_size` INT64,
  ADD COLUMN IF NOT EXISTS `environment_hash` STRING,
  ADD COLUMN IF NOT EXISTS `platform_hash` STRING,
  ADD COLUMN IF NOT EXISTS `output_paths_hash` STRING(64),
  ADD COLUMN IF NOT EXISTS `output_paths_sans_platform_suffix_hash` STRING(64),
  ADD COLUMN IF NOT EXISTS `enriched_at` TIMESTAMP,
  ADD COLUMN IF NOT EXISTS `enrich_attempts` INT64,
  ADD COLUMN IF NOT EXISTS `miss_reason` STRING;

ALTER TABLE `${project}.${landing_dataset}.${source_schema}_cache_events`
SET OPTIONS (max_staleness = INTERVAL '0-0 0 0:15:0' YEAR TO SECOND);