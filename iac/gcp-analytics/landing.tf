locals {
  landing_contract = {
    for name, table in local.landing_tables : name => {
      table_id         = "${var.source_schema}_${name}"
      columns          = { for column in table.columns : column.name => column.type }
      primary_key      = table.primary_key
      partition_column = try(table.partition_column, null)
      clustering       = table.clustering
    }
  }
  layout_label = local.manifest.landing.layout_label
}

resource "google_bigquery_job" "landing" {
  for_each = local.landing_sql

  project  = var.project
  location = var.location
  job_id   = local.landing_job_ids[each.key]

  query {
    query              = each.value
    use_legacy_sql     = false
    create_disposition = ""
    write_disposition  = ""
  }

  depends_on = [google_bigquery_dataset.landing]
}

# google_bigquery_job returns once the job exists, not when it finishes, and
# doesn't fail when the job does. This polls jobs.get with the provider's own
# credentials until each new job is DONE, and fails if it finished with an
# error. A new job ID replaces it, so it runs once per job.
data "google_client_config" "current" {
  count = var.wait_for_landing_jobs && length(local.landing_sql) > 0 ? 1 : 0

  # Read at apply time whenever a job is created, so a saved plan doesn't carry
  # an expired token.
  depends_on = [google_bigquery_job.landing]
}

resource "terraform_data" "landing_job_wait" {
  for_each = var.wait_for_landing_jobs ? google_bigquery_job.landing : {}

  triggers_replace = each.value.job_id

  provisioner "local-exec" {
    interpreter = ["/bin/sh"]
    command     = "${path.module}/scripts/wait-for-bigquery-job.sh"
    environment = {
      BQ_PROJECT         = var.project
      BQ_LOCATION        = var.location
      BQ_JOB_ID          = each.value.job_id
      BQ_ACCESS_TOKEN    = data.google_client_config.current[0].access_token
      BQ_TIMEOUT_SECONDS = "600"
    }
  }
}

data "google_bigquery_table" "landing" {
  for_each = local.landing_contract

  project    = var.project
  dataset_id = google_bigquery_dataset.landing.dataset_id
  table_id   = each.value.table_id

  depends_on = [google_bigquery_job.landing, terraform_data.landing_job_wait]
}

module "landing_check" {
  source = "./modules/landing_check"

  contract     = local.landing_contract
  observed     = data.google_bigquery_table.landing
  layout_label = local.layout_label
}
