# Views are split by kind so each kind can wait for the one it reads: base
# views read landing tables, ledger views read base views, aggregate views read
# base and ledger views.

resource "google_bigquery_table" "view_base" {
  for_each = local.base_views

  project             = var.project
  dataset_id          = google_bigquery_dataset.analytics.dataset_id
  table_id            = each.key
  deletion_protection = false

  view {
    query          = templatefile("${local.bundle_dir}/${each.value.sql}", local.bundle_inputs)
    use_legacy_sql = false
  }

  depends_on = [google_bigquery_dataset.landing, module.landing_check]
}

resource "google_bigquery_table" "view_ledger" {
  for_each = local.ledger_views

  project             = var.project
  dataset_id          = google_bigquery_dataset.analytics.dataset_id
  table_id            = each.key
  deletion_protection = false

  view {
    query          = templatefile("${local.bundle_dir}/${each.value.sql}", local.bundle_inputs)
    use_legacy_sql = false
  }

  depends_on = [google_bigquery_dataset.landing, google_bigquery_table.view_base]
}

resource "google_bigquery_table" "view_aggregate" {
  for_each = local.aggregate_views

  project             = var.project
  dataset_id          = google_bigquery_dataset.analytics.dataset_id
  table_id            = each.key
  deletion_protection = false

  view {
    query          = templatefile("${local.bundle_dir}/${each.value.sql}", local.bundle_inputs)
    use_legacy_sql = false
  }

  depends_on = [google_bigquery_dataset.landing, google_bigquery_table.view_base, google_bigquery_table.view_ledger]
}
