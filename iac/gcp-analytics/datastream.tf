resource "google_datastream_connection_profile" "source" {
  project               = var.project
  location              = var.location
  connection_profile_id = "${var.resource_prefix}-analytics-source"
  display_name          = "${var.resource_prefix} analytics source"

  postgresql_profile {
    hostname = var.source_host
    port     = var.source_port
    database = var.source_database
    username = var.source_user
    password = var.source_password

    ssl_config {
      server_verification {
        ca_certificate = var.source_ca_certificate
      }
    }
  }

  dynamic "private_connectivity" {
    for_each = var.source_private_connection == null ? [] : [var.source_private_connection]
    content {
      private_connection = private_connectivity.value
    }
  }

  dynamic "forward_ssh_connectivity" {
    for_each = var.source_ssh_tunnel == null ? [] : [var.source_ssh_tunnel]
    content {
      hostname    = forward_ssh_connectivity.value.hostname
      port        = forward_ssh_connectivity.value.port
      username    = forward_ssh_connectivity.value.username
      private_key = var.source_ssh_private_key
    }
  }

  # Datastream doesn't return the CA certificate, so a CA rotation is an
  # explicit profile update (README: Rotating the server CA).
  lifecycle {
    prevent_destroy = true
    ignore_changes  = [postgresql_profile[0].ssl_config]
  }

  depends_on = [terraform_data.config_checks, google_project_service.required]
}

resource "google_datastream_connection_profile" "destination" {
  project               = var.project
  location              = var.location
  connection_profile_id = "${var.resource_prefix}-analytics-destination"
  display_name          = "${var.resource_prefix} analytics destination"

  bigquery_profile {}

  lifecycle {
    prevent_destroy = true
  }

  depends_on = [terraform_data.config_checks, google_project_service.required]
}

resource "google_datastream_stream" "stream" {
  for_each = local.streams

  project       = var.project
  location      = var.location
  stream_id     = "${var.resource_prefix}-analytics-${each.key}"
  display_name  = "${var.resource_prefix} analytics ${each.key}"
  desired_state = local.stream_states[each.key]

  source_config {
    source_connection_profile = google_datastream_connection_profile.source.id

    postgresql_source_config {
      publication      = "${var.publication_prefix}${each.value.publication_suffix}"
      replication_slot = "${var.publication_prefix}${each.value.replication_slot_suffix}"

      include_objects {
        postgresql_schemas {
          schema = var.source_schema

          dynamic "postgresql_tables" {
            for_each = local.stream_tables[each.key]
            content {
              table = postgresql_tables.value.name

              dynamic "postgresql_columns" {
                for_each = postgresql_tables.value.columns
                content {
                  column = postgresql_columns.value.name
                }
              }
            }
          }
        }
      }
    }
  }

  destination_config {
    destination_connection_profile = google_datastream_connection_profile.destination.id

    bigquery_destination_config {
      data_freshness = each.value.data_freshness
      merge {}
      single_target_dataset {
        dataset_id = "${var.project}:${google_bigquery_dataset.landing.dataset_id}"
      }
    }
  }

  backfill_all {}

  lifecycle {
    prevent_destroy = true
  }

  depends_on = [module.landing_check]
}
