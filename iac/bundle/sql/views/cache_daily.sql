SELECT project_id, DATE(invocation_start_time) AS day, SUM(hits + misses) AS lookups,
SUM(hits) AS hits, SAFE_DIVIDE(SUM(hits),SUM(hits + misses)) AS hit_rate,
SAFE_DIVIDE(SUM(duration_micros),SUM(hits + misses)) AS mean_lookup_micros FROM `${project}.${analytics_dataset}.cache_event_rollups` GROUP BY project_id,day