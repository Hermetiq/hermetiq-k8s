# Prepared tables that an earlier contract wrote and the current one doesn't.
# Their deletion_protection stops OpenTofu from destroying them, so each is
# moved out of google_bigquery_table.prepared and then forgotten: the apply
# leaves the table in BigQuery and drops it from the state. The tables hold
# only derived data; delete them with `bq rm` once the replacement family
# publishes (see README: Upgrading the contract). Both blocks do nothing on a
# state that never had the table.

# Contract 2.0.0 replaced the target trend family with target_trends_v2.
moved {
  from = google_bigquery_table.prepared["target_trend_rollups_v1"]
  to   = google_bigquery_table.retired_target_trend_rollups_v1
}

removed {
  from = google_bigquery_table.retired_target_trend_rollups_v1
  lifecycle {
    destroy = false
  }
}

moved {
  from = google_bigquery_table.prepared["target_trend_refresh_state_v1"]
  to   = google_bigquery_table.retired_target_trend_refresh_state_v1
}

removed {
  from = google_bigquery_table.retired_target_trend_refresh_state_v1
  lifecycle {
    destroy = false
  }
}
