locals {
  bundle_dir = coalesce(var.bundle_dir, "${path.module}/../bundle")
  manifest   = jsondecode(file("${local.bundle_dir}/manifest.json"))

  bundle_inputs = {
    project            = var.project
    location           = var.location
    landing_dataset    = var.landing_dataset
    analytics_dataset  = var.analytics_dataset
    source_database    = var.source_database
    source_schema      = var.source_schema
    resource_prefix    = var.resource_prefix
    publication_prefix = var.publication_prefix
  }

  contract_table_names = [for table in local.manifest.landing.tables : table.name]
  requested_tables     = var.tables == null ? local.contract_table_names : var.tables
  unknown_tables       = [for name in local.requested_tables : name if !contains(local.contract_table_names, name)]

  manifest_streams = { for stream in local.manifest.streams : stream.name => stream }

  # Contract order: every stream other than cache carries its tables on core.
  stream_tables = {
    core  = [for table in local.manifest.landing.tables : table if contains(local.requested_tables, table.name) && table.stream != "cache"]
    cache = [for table in local.manifest.landing.tables : table if contains(local.requested_tables, table.name) && table.stream == "cache" && var.cache_stream_enabled]
  }
  enabled_tables      = concat(local.stream_tables.core, local.stream_tables.cache)
  enabled_table_names = [for table in local.enabled_tables : table.name]

  stream_states = {
    core  = var.core_stream_state
    cache = var.cache_stream_state
  }

  streams = var.streams_enabled ? {
    for name, tables in local.stream_tables : name => local.manifest_streams[name] if length(tables) > 0
  } : {}

  landing_sql = {
    for name in keys(local.streams) : name => "${join("\n\n", [
      for table in local.stream_tables[name] : templatefile("${local.bundle_dir}/${table.ensure_sql}", local.bundle_inputs)
    ])}\n"
  }

  # The first 6 bytes of the SHA-256 of the DDL, followed by a NUL byte and
  # the nonce when one is set, so a changed DDL runs as a new job.
  landing_job_ids = {
    for name, sql in local.landing_sql : name => format(
      "%s-ensure-%s-landing-%s",
      var.resource_prefix,
      name,
      substr(sha256(var.landing_job_nonce == "" ? sql : "${sql}\u0000${var.landing_job_nonce}"), 0, 12),
    )
  }

  landing_tables = merge([
    for name in keys(local.streams) : {
      for table in local.stream_tables[name] : table.name => merge(table, { stream_name = name })
    }
  ]...)

  base_views = var.views_enabled ? {
    for view in local.manifest.views : view.name => view
    if view.kind == "base" && alltrue([for required in view.requires : contains(local.enabled_table_names, required)])
  } : {}
  ledger_views = {
    for view in local.manifest.views : view.name => view
    if view.kind == "ledger" && alltrue([for required in view.requires : contains(keys(local.base_views), required)])
  }
  aggregate_views = {
    for view in local.manifest.views : view.name => view
    if view.kind == "aggregate" && alltrue([for required in view.requires : contains(concat(keys(local.base_views), keys(local.ledger_views)), required)])
  }

  refresh_jobs = var.views_enabled ? {
    for job in local.manifest.refresh_jobs : job.name => job
    if alltrue([for required in job.required_landing_tables : contains(local.enabled_table_names, required)])
  } : {}
  refresh_enabled = length(local.refresh_jobs) > 0

  prepared_tables_by_name = { for table in local.manifest.prepared_tables : table.name => table }
  prepared_tables = {
    for name in flatten([for job in values(local.refresh_jobs) : job.tables_written]) : name => local.prepared_tables_by_name[name]
  }
  prepared_table_names = flatten([for job in local.manifest.refresh_jobs : job.tables_written if contains(keys(local.refresh_jobs), job.name)])

  scheduler_job_names = { for name, job in local.refresh_jobs : name => "${var.resource_prefix}-${name}" }
  refresh_components  = [for job in local.manifest.refresh_jobs : job.label_component if contains(keys(local.refresh_jobs), job.name)]

  datastream_agent = "service-${var.project_number}@gcp-sa-datastream.iam.gserviceaccount.com"

  # Whether this module creates each identity and its project IAM, or names
  # an account that already exists.
  existing_reader  = try(var.existing_service_accounts.reader, null)
  existing_refresh = try(var.existing_service_accounts.refresh, null)
  manage_reader    = local.existing_reader == null
  manage_refresh   = local.existing_refresh == null
  reader_email     = local.manage_reader ? google_service_account.reader[0].email : local.existing_reader
  refresh_email = !local.refresh_enabled ? null : (
    local.manage_refresh ? google_service_account.refresh[0].email : local.existing_refresh
  )
}
