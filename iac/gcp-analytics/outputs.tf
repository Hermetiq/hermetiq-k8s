output "location" {
  value = var.location
}

output "landing_dataset" {
  value = google_bigquery_dataset.landing.dataset_id
}

output "analytics_dataset" {
  value = google_bigquery_dataset.analytics.dataset_id
}

output "source_database" {
  value = var.source_database
}

output "source_schema" {
  value = var.source_schema
}

output "olap_contract_version" {
  value = local.manifest.contract_version
}

output "core_stream" {
  value = try(google_datastream_stream.stream["core"].id, null)
}

output "core_publication" {
  value = try(google_datastream_stream.stream["core"].source_config[0].postgresql_source_config[0].publication, null)
}

output "core_replication_slot" {
  value = try(google_datastream_stream.stream["core"].source_config[0].postgresql_source_config[0].replication_slot, null)
}

output "cache_stream" {
  value = try(google_datastream_stream.stream["cache"].id, null)
}

output "cache_publication" {
  value = try(google_datastream_stream.stream["cache"].source_config[0].postgresql_source_config[0].publication, null)
}

output "cache_replication_slot" {
  value = try(google_datastream_stream.stream["cache"].source_config[0].postgresql_source_config[0].replication_slot, null)
}

output "refresh_service_account_email" {
  value = local.refresh_email
}

output "prepared_tables" {
  value = local.prepared_table_names
}

output "bep_nats_env" {
  description = "bep-nats environment for the Helm chart. QUERY_OLAP_BQ_LANDING_DATASET appears when the landing dataset isn't the analytics dataset with _analytics replaced by _landing, and QUERY_OLAP_BQ_LANDING_TABLE_PREFIX when source_schema isn't public."
  value = merge(
    {
      QUERY_OLAP_PROVIDER    = "bigquery"
      QUERY_OLAP_MODE        = "on"
      QUERY_OLAP_BQ_PROJECT  = var.project
      QUERY_OLAP_BQ_DATASET  = google_bigquery_dataset.analytics.dataset_id
      QUERY_OLAP_BQ_LOCATION = var.location
    },
    endswith(var.analytics_dataset, "_analytics") && var.landing_dataset == "${trimsuffix(var.analytics_dataset, "_analytics")}_landing" ? {} : {
      QUERY_OLAP_BQ_LANDING_DATASET = google_bigquery_dataset.landing.dataset_id
    },
    var.source_schema == "public" ? {} : {
      QUERY_OLAP_BQ_LANDING_TABLE_PREFIX = "${var.source_schema}_"
    },
  )
}

output "reader_service_account" {
  description = "Service account bep-nats reads the analytics dataset as: existing_service_accounts.reader when set, otherwise the one this module creates. Set a created one as the chart's gcpWorkloadIdentity only on an install that doesn't set it yet (README: Which Google account the API reads as)."
  value       = local.reader_email
}

output "datastream_static_ips" {
  description = "Addresses Datastream connects from in this location. Allow them on the database when it's reached over a public address."
  value       = data.google_datastream_static_ips.this.static_ips
}
