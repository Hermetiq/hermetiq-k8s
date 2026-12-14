# Every configuration rule fails the plan here, before any resource changes.

mock_provider "google" {}

variables {
  project               = "acme-analytics"
  location              = "europe-west1"
  landing_dataset       = "acme_landing"
  analytics_dataset     = "acme_analytics"
  source_database       = "hermetiq"
  resource_prefix       = "acme"
  publication_prefix    = "acme_analytics"
  project_number        = "987654321"
  owner_email           = "owner@acme.example"
  source_host           = "10.0.0.5"
  source_password       = "test-only"
  source_ca_certificate = "test-ca"
  wait_for_landing_jobs = false
}

run "defaults_create_only_datasets_and_profiles" {
  command = plan

  variables {

  }

  assert {
    condition     = length(google_datastream_stream.stream) == 0 && length(google_bigquery_job.landing) == 0 && length(google_bigquery_table.view_base) == 0 && length(google_cloud_scheduler_job.refresh) == 0
    error_message = "streams, jobs or views exist with everything off"
  }

  assert {
    condition     = google_datastream_connection_profile.source.connection_profile_id == "acme-analytics-source" && google_datastream_connection_profile.destination.connection_profile_id == "acme-analytics-destination"
    error_message = "profile IDs aren't the contract's stable IDs"
  }
}


run "non_hermetiq_names_render_cleanly" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    core_stream_state  = "RUNNING"
    cache_stream_state = "RUNNING"
    source_schema      = "cdc"
  }

  assert {
    condition     = length([for sql in concat([for v in merge(google_bigquery_table.view_base, google_bigquery_table.view_ledger, google_bigquery_table.view_aggregate) : v.view[0].query], [for job in google_bigquery_job.landing : job.query[0].query], [for job in google_cloud_scheduler_job.refresh : base64decode(job.http_target[0].body)]) : sql if length(regexall("hermetiq[-_](cloud|prod|dev)", sql)) > 0]) == 0
    error_message = "rendered SQL names a Hermetiq Cloud resource"
  }


  assert {
    condition     = output.bep_nats_env.QUERY_OLAP_BQ_LANDING_TABLE_PREFIX == "cdc_" && !contains(keys(output.bep_nats_env), "QUERY_OLAP_BQ_LANDING_DATASET")
    error_message = "bep_nats_env landing settings are wrong"
  }

  assert {
    condition     = google_service_account.refresh[0].account_id == "acme-target-trends" && length(google_cloud_scheduler_job.refresh) == 3
    error_message = "refresh identity or jobs missing"
  }

  assert {
    condition = (
      sort(keys(google_cloud_scheduler_job.refresh)) == tolist(["target-facts-refresh", "target-trends-refresh-v2", "test-facts-refresh"]) &&
      contains(keys(google_bigquery_table.prepared), "target_trend_rollups_v2") &&
      contains(keys(google_bigquery_table.prepared), "target_facts_v1") &&
      length([for name in keys(google_bigquery_table.prepared) : name if startswith(name, "target_trend_") && endswith(name, "_v1")]) == 0 &&
      contains(keys(google_bigquery_table.view_base), "test_tags") &&
      contains([for column in jsondecode(google_bigquery_table.prepared["test_summary_facts_v1"].schema) : column.name], "tags")
    )
    error_message = "contract 2.1.0 target facts or target trend v2 family, test_tags view or test fact tags column missing"
  }
}

run "log_bucket_is_opt_in" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    core_stream_state  = "RUNNING"
    cache_stream_state = "RUNNING"
    refresh_log_bucket = {}
  }

  assert {
    condition     = google_logging_project_bucket_config.refresh[0].retention_days == 30 && google_logging_project_sink.refresh[0].name == "acme-analytics-refresh"
    error_message = "log bucket or sink missing"
  }
}

run "views_require_streams" {
  command = plan

  variables {
    views_enabled = true
  }

  expect_failures = [terraform_data.config_checks]
}

run "paused_core_needs_slot_retention" {
  command = plan

  variables {
    streams_enabled   = true
    core_stream_state = "PAUSED"
  }

  expect_failures = [terraform_data.config_checks]
}

run "paused_cache_needs_slot_retention" {
  command = plan

  variables {
    streams_enabled    = true
    cache_stream_state = "PAUSED"
  }

  expect_failures = [terraform_data.config_checks]
}

run "paused_allowed_with_slot_retention" {
  command = plan

  variables {
    streams_enabled             = true
    core_stream_state           = "PAUSED"
    allow_paused_slot_retention = true
  }

  assert {
    condition     = google_datastream_stream.stream["core"].desired_state == "PAUSED"
    error_message = "core stream isn't PAUSED"
  }
}

run "views_need_running_core" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    cache_stream_state = "RUNNING"
  }

  expect_failures = [terraform_data.config_checks]
}

run "views_need_running_cache" {
  command = plan

  variables {
    streams_enabled   = true
    views_enabled     = true
    core_stream_state = "RUNNING"
  }

  expect_failures = [terraform_data.config_checks]
}

run "views_ignore_disabled_cache" {
  command = plan

  variables {
    streams_enabled      = true
    views_enabled        = true
    core_stream_state    = "RUNNING"
    cache_stream_enabled = false
  }

  assert {
    condition     = !contains(keys(google_datastream_stream.stream), "cache")
    error_message = "cache stream exists while disabled"
  }
}

run "unknown_table" {
  command = plan

  variables {
    streams_enabled = true
    tables          = ["invocations", "not_a_table"]
  }

  expect_failures = [terraform_data.config_checks]
}

run "duplicate_table" {
  command = plan

  variables {
    tables = ["invocations", "invocations"]
  }

  expect_failures = [var.tables]
}

run "no_tables_enabled" {
  command = plan

  variables {
    streams_enabled      = true
    cache_stream_enabled = false
    tables               = ["cache_events"]
  }

  expect_failures = [terraform_data.config_checks]
}

run "resource_prefix_too_long" {
  command = plan

  variables {
    resource_prefix = "acme-analytics-prod"
  }

  expect_failures = [var.resource_prefix]
}

run "owner_email_required" {
  command = plan

  variables {
    owner_email = "owner"
  }

  expect_failures = [var.owner_email]
}

run "analyst_email" {
  command = plan

  variables {
    analyst_emails = ["analyst"]
  }

  expect_failures = [var.analyst_emails]
}

run "owner_group_is_a_group_grant" {
  command = plan

  variables {
    owner_email = "group:data-platform@acme.example"
  }

  assert {
    condition = alltrue([
      for dataset in [google_bigquery_dataset.analytics, google_bigquery_dataset.landing] :
      contains([for access in dataset.access : access.group_by_email if access.role == "OWNER"], "data-platform@acme.example") &&
      !contains([for access in dataset.access : access.user_by_email], "data-platform@acme.example") &&
      !contains([for access in dataset.access : access.user_by_email], "group:data-platform@acme.example")
    ])
    error_message = "a group owner isn't granted with group_by_email on both datasets"
  }
}

run "analyst_users_and_groups" {
  command = plan

  variables {
    analyst_emails = ["ana@acme.example", "user:bo@acme.example", "group:analysts@acme.example", "serviceAccount:bi@acme-bi.iam.gserviceaccount.com"]
  }

  assert {
    condition = (
      alltrue([
        for email in ["ana@acme.example", "bo@acme.example", "bi@acme-bi.iam.gserviceaccount.com"] :
        contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email if access.role == "READER"], email)
      ]) &&
      !contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email], "analysts@acme.example") &&
      toset([for access in google_bigquery_dataset.analytics.access : access.group_by_email if access.role == "READER" && access.group_by_email != null]) ==
      toset(["analysts@acme.example"])
    )
    error_message = "analysts aren't split into user and group grants"
  }

  assert {
    condition     = contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email if access.role == "OWNER"], "owner@acme.example")
    error_message = "a plain owner email isn't a user grant"
  }
}

run "owner_and_repeated_analysts_get_one_grant_each" {
  command = plan

  variables {
    owner_email    = "group:data-platform@acme.example"
    analyst_emails = ["group:data-platform@acme.example", "ana@acme.example", "user:ana@acme.example", "Ana@acme.example", "ana@acme.example", "group:analysts@acme.example"]
  }

  assert {
    condition     = length([for access in google_bigquery_dataset.analytics.access : access if access.group_by_email == "data-platform@acme.example"]) == 1 && contains([for access in google_bigquery_dataset.analytics.access : access.role if access.group_by_email == "data-platform@acme.example"], "OWNER")
    error_message = "the owner also listed as an analyst got a second grant"
  }

  assert {
    condition     = length([for access in google_bigquery_dataset.analytics.access : access if access.role == "READER" && lower(coalesce(access.user_by_email, "-")) == "ana@acme.example"]) == 1
    error_message = "one analyst written several ways got more than one READER grant"
  }

  assert {
    condition     = contains([for access in google_bigquery_dataset.analytics.access : access.group_by_email if access.role == "READER"], "analysts@acme.example")
    error_message = "a distinct analyst group lost its grant"
  }
}

run "multi_region_location" {
  command = plan

  variables {
    location = "us"
  }

  expect_failures = [var.location]
}

run "analyst_unknown_principal_type" {
  command = plan

  variables {
    analyst_emails = ["domain:acme.example"]
  }

  expect_failures = [var.analyst_emails]
}

run "owner_unknown_principal_type" {
  command = plan

  variables {
    owner_email = "team:owner@acme.example"
  }

  expect_failures = [var.owner_email]
}

run "source_port" {
  command = plan

  variables {
    source_port = 70000
  }

  expect_failures = [var.source_port]
}

run "stream_state" {
  command = plan

  variables {
    core_stream_state = "STOPPED"
  }

  expect_failures = [var.core_stream_state]
}

run "notification_channel" {
  command = plan

  variables {
    refresh_notification_channels = ["channel-1"]
  }

  expect_failures = [var.refresh_notification_channels]
}

run "public_source_by_default" {
  command = plan

  assert {
    condition     = length(google_datastream_connection_profile.source.private_connectivity) == 0 && length(google_datastream_connection_profile.source.forward_ssh_connectivity) == 0
    error_message = "the default source profile isn't a public connection"
  }
}

run "private_connection_source" {
  command = plan

  variables {
    source_private_connection = "projects/acme-analytics/locations/europe-west1/privateConnections/hermetiq-pg"
  }

  assert {
    condition     = google_datastream_connection_profile.source.private_connectivity[0].private_connection == "projects/acme-analytics/locations/europe-west1/privateConnections/hermetiq-pg" && length(google_datastream_connection_profile.source.forward_ssh_connectivity) == 0
    error_message = "the source profile doesn't use the private connection"
  }
}

run "ssh_tunnel_source" {
  command = plan

  variables {
    source_ssh_tunnel      = { hostname = "bastion.acme.example", username = "datastream" }
    source_ssh_private_key = "test-key"
  }

  assert {
    condition = (
      google_datastream_connection_profile.source.forward_ssh_connectivity[0].hostname == "bastion.acme.example" &&
      google_datastream_connection_profile.source.forward_ssh_connectivity[0].port == 22 &&
      google_datastream_connection_profile.source.forward_ssh_connectivity[0].username == "datastream" &&
      google_datastream_connection_profile.source.forward_ssh_connectivity[0].private_key == "test-key" &&
      length(google_datastream_connection_profile.source.private_connectivity) == 0
    )
    error_message = "the source profile doesn't use the SSH tunnel"
  }
}

run "private_connection_and_ssh_tunnel_conflict" {
  command = plan

  variables {
    source_private_connection = "projects/acme-analytics/locations/europe-west1/privateConnections/hermetiq-pg"
    source_ssh_tunnel         = { hostname = "bastion.acme.example", username = "datastream" }
    source_ssh_private_key    = "test-key"
  }

  expect_failures = [terraform_data.config_checks]
}

run "ssh_tunnel_needs_private_key" {
  command = plan

  variables {
    source_ssh_tunnel = { hostname = "bastion.acme.example", username = "datastream" }
  }

  expect_failures = [terraform_data.config_checks]
}

run "private_key_needs_ssh_tunnel" {
  command = plan

  variables {
    source_ssh_private_key = "test-key"
  }

  expect_failures = [terraform_data.config_checks]
}

run "private_connection_must_be_a_resource_name" {
  command = plan

  variables {
    source_private_connection = "hermetiq-pg"
  }

  expect_failures = [var.source_private_connection]
}

run "ssh_tunnel_port_must_be_tcp" {
  command = plan

  variables {
    source_ssh_tunnel      = { hostname = "bastion.acme.example", username = "datastream", port = 70000 }
    source_ssh_private_key = "test-key"
  }

  expect_failures = [var.source_ssh_tunnel]
}

run "module_manages_identities_by_default" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    core_stream_state  = "RUNNING"
    cache_stream_state = "RUNNING"
    reader_ksa         = { namespace = "hermetiq", name = "bep-nats" }
  }

  # The mock's random account name fails the provider's format check.
  override_resource {
    target = google_service_account.reader
    values = {
      name  = "projects/acme-analytics/serviceAccounts/acme-olap-reader@acme-analytics.iam.gserviceaccount.com"
      email = "acme-olap-reader@acme-analytics.iam.gserviceaccount.com"
    }
  }

  assert {
    condition = (
      length(google_service_account.reader) == 1 && length(google_project_iam_member.reader_job_user) == 1 &&
      length(google_service_account_iam_member.reader_workload_identity) == 1 &&
      length(google_service_account.refresh) == 1 && length(google_project_iam_member.refresh_job_user) == 1
    )
    error_message = "by default the module doesn't create both identities, their project IAM and Workload Identity"
  }

  assert {
    condition     = google_service_account_iam_member.reader_workload_identity[0].member == "serviceAccount:acme-analytics.svc.id.goog[hermetiq/bep-nats]"
    error_message = "Workload Identity binds the wrong Kubernetes service account"
  }

  assert {
    condition     = contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email if access.role == "READER"], "acme-olap-reader@acme-analytics.iam.gserviceaccount.com") && output.reader_service_account == "acme-olap-reader@acme-analytics.iam.gserviceaccount.com"
    error_message = "the reader account isn't READER on the analytics dataset, or isn't the output"
  }
}

run "existing_service_accounts" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    core_stream_state  = "RUNNING"
    cache_stream_state = "RUNNING"
    existing_service_accounts = {
      reader  = "platform-olap-reader@acme-iam.iam.gserviceaccount.com"
      refresh = "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com"
    }
  }

  assert {
    condition = (
      length(google_service_account.reader) + length(google_service_account.refresh) +
      length(google_project_iam_member.reader_job_user) + length(google_project_iam_member.refresh_job_user) +
      length(google_service_account_iam_member.reader_workload_identity) == 0
    )
    error_message = "existing service accounts still create a service account, project IAM or Workload Identity resource"
  }

  assert {
    condition = (
      contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email if access.role == "READER"], "platform-olap-reader@acme-iam.iam.gserviceaccount.com") &&
      contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email if access.role == "WRITER"], "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com") &&
      contains([for access in google_bigquery_dataset.landing.access : access.user_by_email if access.role == "READER"], "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com")
    )
    error_message = "the dataset ACLs don't grant the existing accounts what the module's own accounts would get"
  }

  assert {
    condition = length(google_cloud_scheduler_job.refresh) == 3 && alltrue([
      for job in google_cloud_scheduler_job.refresh : job.http_target[0].oauth_token[0].service_account_email == "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com"
    ])
    error_message = "refresh jobs don't run as the existing refresh account"
  }

  assert {
    condition     = strcontains(google_logging_metric.refresh_failures[0].filter, "principalEmail=\"platform-olap-refresh@acme-analytics.iam.gserviceaccount.com\"")
    error_message = "the refresh-failure metric doesn't filter on the existing refresh account"
  }

  assert {
    condition     = output.reader_service_account == "platform-olap-reader@acme-iam.iam.gserviceaccount.com" && output.refresh_service_account_email == "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com"
    error_message = "the outputs don't name the existing accounts"
  }
}

run "existing_service_accounts_before_views" {
  command = plan

  variables {
    existing_service_accounts = {
      reader  = "platform-olap-reader@acme-iam.iam.gserviceaccount.com"
      refresh = "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com"
    }
  }

  assert {
    condition     = output.refresh_service_account_email == null && !contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email], "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com")
    error_message = "the refresh account gets a grant before views_enabled"
  }
}

run "existing_service_accounts_refuse_reader_ksa" {
  command = plan

  variables {
    existing_service_accounts = {
      reader  = "platform-olap-reader@acme-iam.iam.gserviceaccount.com"
      refresh = "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com"
    }
    reader_ksa = { namespace = "hermetiq", name = "bep-nats" }
  }

  expect_failures = [terraform_data.config_checks]
}

run "existing_service_accounts_must_be_service_accounts" {
  command = plan

  variables {
    existing_service_accounts = {
      reader  = "someone@example.com"
      refresh = "platform-olap-refresh@acme-analytics.iam.gserviceaccount.com"
    }
  }

  expect_failures = [var.existing_service_accounts]
}

run "project_services" {
  command = plan

  assert {
    condition     = length(google_project_service.required) == 6 && contains(keys(google_project_service.required), "cloudscheduler.googleapis.com")
    error_message = "the module doesn't enable its APIs by default"
  }
}

run "project_services_off" {
  command = plan

  variables {
    enable_project_services = false
  }

  assert {
    condition     = length(google_project_service.required) == 0
    error_message = "enable_project_services = false still enables APIs"
  }
}

run "existing_refresh_account_must_be_in_the_project" {
  command = plan

  variables {
    existing_service_accounts = {
      reader  = "platform-olap-reader@acme-iam.iam.gserviceaccount.com"
      refresh = "platform-olap-refresh@acme-iam.iam.gserviceaccount.com"
    }
  }

  expect_failures = [terraform_data.config_checks]
}

# An existing install already runs bep-nats as some account: name it as the
# reader and let the module create only the refresh account.
run "existing_reader_only" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    core_stream_state  = "RUNNING"
    cache_stream_state = "RUNNING"
    existing_service_accounts = {
      reader = "prod-admin@acme-iam.iam.gserviceaccount.com"
    }
  }

  assert {
    condition = (
      length(google_service_account.reader) + length(google_project_iam_member.reader_job_user) +
      length(google_service_account_iam_member.reader_workload_identity) == 0 &&
      length(google_service_account.refresh) == 1 && length(google_project_iam_member.refresh_job_user) == 1
    )
    error_message = "an existing reader alone doesn't skip only the reader identity"
  }

  assert {
    condition     = contains([for access in google_bigquery_dataset.analytics.access : access.user_by_email if access.role == "READER"], "prod-admin@acme-iam.iam.gserviceaccount.com") && output.reader_service_account == "prod-admin@acme-iam.iam.gserviceaccount.com"
    error_message = "the existing reader isn't READER on the analytics dataset, or isn't the output"
  }
}

run "existing_service_accounts_needs_one" {
  command = plan

  variables {
    existing_service_accounts = {}
  }

  expect_failures = [var.existing_service_accounts]
}

run "alert_waits_for_its_metrics" {
  command = plan

  variables {
    streams_enabled    = true
    views_enabled      = true
    core_stream_state  = "RUNNING"
    cache_stream_state = "RUNNING"
  }

  assert {
    condition     = length(terraform_data.refresh_metrics_ready) == 1 && length(data.google_client_config.metrics) == 1
    error_message = "the alert policy doesn't wait for its log-based metrics"
  }
}

run "metric_wait_off" {
  command = plan

  variables {
    streams_enabled          = true
    views_enabled            = true
    core_stream_state        = "RUNNING"
    cache_stream_state       = "RUNNING"
    wait_for_refresh_metrics = false
  }

  assert {
    condition     = length(terraform_data.refresh_metrics_ready) == 0 && length(data.google_client_config.metrics) == 0 && length(google_monitoring_alert_policy.refresh_failed) == 1
    error_message = "wait_for_refresh_metrics = false still waits, or drops the alert"
  }
}

# The landing job ID is the resource prefix, the stream and the first 6 bytes
# of the SHA-256 of the DDL, followed by a NUL byte and the nonce when one is
# set. Expected values computed outside OpenTofu.
run "landing_job_id_follows_the_scheme" {
  command = plan

  variables {
    streams_enabled = true
  }

  assert {
    condition     = google_bigquery_job.landing["core"].job_id == "acme-ensure-core-landing-c718b774c97d"
    error_message = "landing job ID without a nonce changed"
  }
}

run "nonce_changes_landing_job_id" {
  command = plan

  variables {
    streams_enabled   = true
    landing_job_nonce = "retry-1"
  }

  assert {
    condition     = google_bigquery_job.landing["core"].job_id == "acme-ensure-core-landing-f35d5356388c"
    error_message = "landing job ID with a nonce doesn't follow the scheme"
  }
}
