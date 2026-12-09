# Both metrics count log
# entries as Logging receives them, so they work even when the project's
# _Default sink is disabled and the entries aren't stored anywhere.
locals {
  refresh_failure_metric        = "${var.resource_prefix}-analytics-refresh-failures"
  refresh_submit_failure_metric = "${var.resource_prefix}-analytics-refresh-submit-failures"

  # Stacks in one project share the job labels, so the refresh service account
  # tells this deployment's jobs apart.
  refresh_failure_filter = local.refresh_enabled ? join(" AND ", [
    "logName=\"projects/${var.project}/logs/cloudaudit.googleapis.com%2Fdata_access\"",
    "resource.type=\"bigquery_project\"",
    "protoPayload.metadata.jobChange.after=\"DONE\"",
    "protoPayload.metadata.jobChange.job.jobStatus.errorResult:*",
    "protoPayload.authenticationInfo.principalEmail=${jsonencode(local.refresh_email)}",
    "protoPayload.metadata.jobChange.job.jobConfig.labels.component=(${join(" OR ", [for component in local.refresh_components : jsonencode(component)])})",
  ]) : null

  # A Scheduler attempt that failed before BigQuery created a job, for example
  # jobs.insert returning 403.
  refresh_submit_failure_filter = join(" AND ", [
    "resource.type=\"cloud_scheduler_job\"",
    "resource.labels.project_id=${jsonencode(var.project)}",
    "resource.labels.location=${jsonencode(var.location)}",
    "resource.labels.job_id=(${join(" OR ", [for job in local.manifest.refresh_jobs : jsonencode(local.scheduler_job_names[job.name]) if contains(keys(local.refresh_jobs), job.name)])})",
    "jsonPayload.@type=\"type.googleapis.com/google.cloud.scheduler.logging.AttemptFinished\"",
    "severity>=ERROR",
  ])

  refresh_alert_conditions = [
    {
      name          = "Refresh job finished with an error"
      metric        = local.refresh_failure_metric
      resource_type = "bigquery_project"
      label         = "component"
    },
    {
      name          = "Cloud Scheduler failed to submit a refresh job"
      metric        = local.refresh_submit_failure_metric
      resource_type = "cloud_scheduler_job"
      label         = "job_id"
    },
  ]
}

resource "google_logging_metric" "refresh_failures" {
  count = local.refresh_enabled ? 1 : 0

  project     = var.project
  name        = local.refresh_failure_metric
  description = "Counts ${var.resource_prefix} analytics refresh jobs that finished with an error."
  filter      = local.refresh_failure_filter

  label_extractors = {
    component = "EXTRACT(protoPayload.metadata.jobChange.job.jobConfig.labels.component)"
  }

  metric_descriptor {
    display_name = "${var.resource_prefix} analytics refresh failures"
    metric_kind  = "DELTA"
    value_type   = "INT64"
    unit         = "1"

    labels {
      key         = "component"
      value_type  = "STRING"
      description = "The refresh job's component label"
    }
  }
}

resource "google_logging_metric" "refresh_submit_failures" {
  count = local.refresh_enabled ? 1 : 0

  project     = var.project
  name        = local.refresh_submit_failure_metric
  description = "Counts ${var.resource_prefix} analytics refresh attempts that Cloud Scheduler failed to submit."
  filter      = local.refresh_submit_failure_filter

  label_extractors = {
    job_id = "EXTRACT(resource.labels.job_id)"
  }

  metric_descriptor {
    display_name = "${var.resource_prefix} analytics refresh submit failures"
    metric_kind  = "DELTA"
    value_type   = "INT64"
    unit         = "1"

    labels {
      key         = "job_id"
      value_type  = "STRING"
      description = "The Cloud Scheduler job ID"
    }
  }
}

# Cloud Monitoring can take minutes to know a new log-based metric, and an
# alert policy on a metric it doesn't know yet fails with 404 "Cannot find
# metric(s)". This waits until it knows both, polling with the provider's
# credentials; it needs curl and a POSIX shell where OpenTofu runs.
data "google_client_config" "metrics" {
  count = local.refresh_enabled && var.wait_for_refresh_metrics ? 1 : 0

  # Read at apply time whenever a metric is created, so a saved plan doesn't
  # carry an expired token.
  depends_on = [google_logging_metric.refresh_failures, google_logging_metric.refresh_submit_failures]
}

resource "terraform_data" "refresh_metrics_ready" {
  count = local.refresh_enabled && var.wait_for_refresh_metrics ? 1 : 0

  triggers_replace = [google_logging_metric.refresh_failures[0].id, google_logging_metric.refresh_submit_failures[0].id]

  provisioner "local-exec" {
    interpreter = ["/bin/sh"]
    command     = "${path.module}/scripts/wait-for-metric-descriptors.sh"
    environment = {
      MON_PROJECT      = var.project
      MON_METRICS      = "${local.refresh_failure_metric} ${local.refresh_submit_failure_metric}"
      MON_ACCESS_TOKEN = data.google_client_config.metrics[0].access_token
    }
  }
}

resource "google_monitoring_alert_policy" "refresh_failed" {
  count = local.refresh_enabled ? 1 : 0

  project               = var.project
  display_name          = "${var.resource_prefix} analytics refresh failed"
  combiner              = "OR"
  enabled               = true
  severity              = "ERROR"
  notification_channels = var.refresh_notification_channels

  documentation {
    mime_type = "text/markdown"
    content   = "A BigQuery analytics refresh for `${var.analytics_dataset}` failed. If Cloud Scheduler couldn't submit it, the condition names the Scheduler job: check that job's attempt logs for the HTTP status (a 403 usually means the refresh service account lost a permission). If the job ran and failed, find it by its `component` label in the BigQuery job history. Targets and Test Analytics stay available until their refresh marker is older than 45 minutes. To repair a lost or corrupted prepared table, follow \"Recovering a lost prepared table\" in the module README."
  }

  dynamic "conditions" {
    for_each = local.refresh_alert_conditions
    content {
      display_name = conditions.value.name

      condition_threshold {
        filter          = "metric.type=\"logging.googleapis.com/user/${conditions.value.metric}\" AND resource.type=\"${conditions.value.resource_type}\""
        duration        = "0s"
        comparison      = "COMPARISON_GT"
        threshold_value = 0

        trigger {
          count = 1
        }

        aggregations {
          alignment_period     = "300s"
          per_series_aligner   = "ALIGN_SUM"
          cross_series_reducer = "REDUCE_SUM"
          group_by_fields      = ["metric.label.${conditions.value.label}"]
        }
      }
    }
  }

  alert_strategy {
    auto_close = "1800s"
  }

  user_labels = {
    managed_by = "opentofu"
    service    = "analytics"
  }

  depends_on = [google_logging_metric.refresh_failures, google_logging_metric.refresh_submit_failures, terraform_data.refresh_metrics_ready]
}

# Keeps the entries both metrics count where on-call can read them.
resource "google_logging_project_bucket_config" "refresh" {
  count = local.refresh_enabled && var.refresh_log_bucket != null ? 1 : 0

  project        = var.project
  location       = var.refresh_log_bucket.location
  bucket_id      = "${var.resource_prefix}-analytics-refresh"
  retention_days = var.refresh_log_bucket.retention_days
}

resource "google_logging_project_sink" "refresh" {
  count = local.refresh_enabled && var.refresh_log_bucket != null ? 1 : 0

  project                = var.project
  name                   = "${var.resource_prefix}-analytics-refresh"
  destination            = "logging.googleapis.com/${google_logging_project_bucket_config.refresh[0].id}"
  filter                 = "(${local.refresh_failure_filter}) OR (${local.refresh_submit_failure_filter})"
  unique_writer_identity = true
}
