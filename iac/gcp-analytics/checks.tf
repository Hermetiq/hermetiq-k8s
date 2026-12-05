# Configuration rules that span inputs, checked at plan time so a bad
# configuration fails before any resource changes.
resource "terraform_data" "config_checks" {
  lifecycle {
    precondition {
      condition     = split(".", local.manifest.contract_version)[0] == "1"
      error_message = "unsupported OLAP contract version ${local.manifest.contract_version}; this module supports 1.x."
    }
    precondition {
      condition = alltrue([
        for input in local.manifest.inputs : can(regex(input.validation, local.bundle_inputs[input.name]))
      ])
      error_message = "invalid OLAP provisioning input: ${join(", ", [for input in local.manifest.inputs : "${input.name} must match ${input.validation}" if !can(regex(input.validation, lookup(local.bundle_inputs, input.name, "")))])}."
    }
    precondition {
      condition     = sort(keys(local.manifest_streams)) == tolist(["cache", "core"])
      error_message = "the OLAP contract's streams are not core and cache; this module can't provision them."
    }
    precondition {
      condition     = alltrue([for stream in local.manifest.streams : stream.backfill == "all" && stream.write_mode == "merge"])
      error_message = "unsupported stream backfill or write mode in the OLAP contract."
    }
    precondition {
      condition     = length(local.unknown_tables) == 0
      error_message = "unknown contract table in tables: ${join(", ", local.unknown_tables)}."
    }
    precondition {
      condition     = var.source_private_connection == null || var.source_ssh_tunnel == null
      error_message = "set source_private_connection or source_ssh_tunnel, not both."
    }
    precondition {
      condition     = (var.source_ssh_tunnel == null) == (var.source_ssh_private_key == null)
      error_message = "source_ssh_tunnel and source_ssh_private_key go together."
    }
    precondition {
      condition     = local.existing_refresh == null ? true : endswith(local.existing_refresh, "@${var.project}.iam.gserviceaccount.com")
      error_message = "existing_service_accounts.refresh must belong to project ${var.project}: Cloud Scheduler only runs a job as a service account of the job's own project."
    }
    precondition {
      condition     = local.manage_reader || var.reader_ksa == null
      error_message = "reader_ksa needs the module to manage the reader identity; with existing_service_accounts.reader, grant Workload Identity where that account is managed."
    }
    precondition {
      condition     = !var.views_enabled || var.streams_enabled
      error_message = "views require streams_enabled and existing landing tables."
    }
    precondition {
      condition     = !(var.streams_enabled || var.views_enabled) || length(local.enabled_tables) > 0
      error_message = "no contract tables enabled (check tables and cache_stream_enabled)."
    }
    precondition {
      condition     = !var.streams_enabled || var.allow_paused_slot_retention || length(local.stream_tables.core) == 0 || var.core_stream_state != "PAUSED"
      error_message = "PAUSED core_stream_state retains WAL on the source instance; set allow_paused_slot_retention = true only for bounded maintenance."
    }
    precondition {
      condition     = !var.streams_enabled || var.allow_paused_slot_retention || length(local.stream_tables.cache) == 0 || var.cache_stream_state != "PAUSED"
      error_message = "PAUSED cache_stream_state retains WAL on the source instance; set allow_paused_slot_retention = true for bounded maintenance, or set cache_stream_enabled = false and drop replication slot \"${var.publication_prefix}${local.manifest_streams["cache"].replication_slot_suffix}\" in the same step (this module does not drop it)."
    }
    precondition {
      condition     = !var.views_enabled || length(local.stream_tables.core) == 0 || contains(["RUNNING", "PAUSED"], var.core_stream_state)
      error_message = "views require core_stream_state = RUNNING or PAUSED so core landing tables exist (got \"${var.core_stream_state}\")."
    }
    precondition {
      condition     = !var.views_enabled || length(local.stream_tables.cache) == 0 || contains(["RUNNING", "PAUSED"], var.cache_stream_state)
      error_message = "views require cache_stream_state = RUNNING or PAUSED when cache_stream_enabled = true so cache landing tables exist (got \"${var.cache_stream_state}\")."
    }
    precondition {
      condition = alltrue([
        for view in local.manifest.views : contains(["base", "ledger", "aggregate"], view.kind) && (
          view.kind != "ledger" || alltrue([for required in view.requires : contains([for v in local.manifest.views : v.name if v.kind == "base"], required)])
        )
      ])
      error_message = "the OLAP contract has a view kind or ledger dependency this module can't order; views must be base, ledger (reading base views) or aggregate."
    }
  }
}
