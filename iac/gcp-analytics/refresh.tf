# Every refresh job runs as this account, unless
# existing_service_accounts.refresh names one. Its name predates the test fact refresh, which reuses it.
resource "google_service_account" "refresh" {
  count = local.refresh_enabled && local.manage_refresh ? 1 : 0

  project      = var.project
  account_id   = "${var.resource_prefix}-target-trends"
  display_name = "${var.resource_prefix} target trend rollup refresh"

  depends_on = [google_project_service.required]
}

resource "google_project_iam_member" "refresh_job_user" {
  count = local.refresh_enabled && local.manage_refresh ? 1 : 0

  project = var.project
  role    = "roles/bigquery.jobUser"
  member  = "serviceAccount:${google_service_account.refresh[0].email}"
}

# Refresh jobs issue no DDL, so every table they write exists first.
resource "google_bigquery_table" "prepared" {
  for_each = local.prepared_tables

  project             = var.project
  dataset_id          = google_bigquery_dataset.analytics.dataset_id
  table_id            = each.key
  description         = try(each.value.description, null)
  schema              = jsonencode([for column in each.value.columns : { name = column.name, type = column.type }])
  clustering          = try(each.value.clustering, null)
  deletion_protection = true

  dynamic "time_partitioning" {
    for_each = try(each.value.partition_field, null) == null ? [] : [each.value.partition_field]
    content {
      type  = "DAY"
      field = time_partitioning.value
    }
  }

  depends_on = [google_bigquery_dataset.landing, module.landing_check]
}

# Native scheduled-query transfers can't set job time or byte limits, so Cloud
# Scheduler submits an ordinary bounded jobs.insert request.
resource "google_cloud_scheduler_job" "refresh" {
  for_each = local.refresh_jobs

  project          = var.project
  region           = var.location
  name             = local.scheduler_job_names[each.key]
  description      = each.value.description
  schedule         = each.value.schedule
  time_zone        = each.value.time_zone
  attempt_deadline = "30s"

  # A retry would submit the job again under a new BigQuery job ID.
  retry_config {
    retry_count        = 0
    max_retry_duration = "0s"
  }

  http_target {
    uri         = "https://bigquery.googleapis.com/bigquery/v2/projects/${var.project}/jobs"
    http_method = "POST"
    headers     = { "Content-Type" = "application/json" }
    body = base64encode(jsonencode({
      jobReference = { projectId = var.project, location = var.location }
      configuration = {
        jobTimeoutMs = tostring(each.value.timeout_ms)
        labels       = { component = each.value.label_component }
        query = {
          query              = templatefile("${local.bundle_dir}/${each.value.sql}", local.bundle_inputs)
          useLegacySql       = false
          priority           = "INTERACTIVE"
          maximumBytesBilled = tostring(each.value.maximum_bytes_billed)
        }
      }
    }))

    oauth_token {
      service_account_email = local.refresh_email
      scope                 = "https://www.googleapis.com/auth/cloud-platform"
    }
  }

  depends_on = [
    google_bigquery_dataset.analytics,
    google_bigquery_dataset.landing,
    google_project_service.required,
    google_project_iam_member.refresh_job_user,
    google_bigquery_table.prepared,
  ]
}
