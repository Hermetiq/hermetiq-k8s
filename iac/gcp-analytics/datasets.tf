# BigQuery dataset ACLs take a Google Group as group_by_email and everyone else,
# service accounts included, as user_by_email. Principals are written as IAM
# members (group:, user:, serviceAccount:); a plain email is a user.
locals {
  owner = {
    group = startswith(var.owner_email, "group:")
    email = replace(var.owner_email, "/^(user|group|serviceAccount):/", "")
  }
  owner_key = "${local.owner.group ? "group" : "user"}:${lower(local.owner.email)}"

  # One READER grant per principal: ana@x and user:ana@x are the same user, a
  # repeated entry is one grant, and the owner already has OWNER.
  analyst_grants = {
    for principal in var.analyst_emails :
    "${startswith(principal, "group:") ? "group" : "user"}:${lower(replace(principal, "/^(user|group|serviceAccount):/", ""))}" => {
      group = startswith(principal, "group:")
      email = replace(principal, "/^(user|group|serviceAccount):/", "")
    }...
  }
  analysts = [for key, grants in local.analyst_grants : grants[0] if key != local.owner_key]
}

resource "google_bigquery_dataset" "analytics" {
  project                    = var.project
  location                   = var.location
  dataset_id                 = var.analytics_dataset
  description                = "Analytical views and prepared tables over the Hermetiq CDC landing tables"
  delete_contents_on_destroy = false

  access {
    role           = "OWNER"
    user_by_email  = local.owner.group ? null : local.owner.email
    group_by_email = local.owner.group ? local.owner.email : null
  }
  access {
    role          = "OWNER"
    special_group = "projectOwners"
  }
  dynamic "access" {
    for_each = local.analysts
    content {
      role           = "READER"
      user_by_email  = access.value.group ? null : access.value.email
      group_by_email = access.value.group ? access.value.email : null
    }
  }
  access {
    role          = "READER"
    user_by_email = local.reader_email
  }
  dynamic "access" {
    for_each = local.refresh_email == null ? [] : [local.refresh_email]
    content {
      role          = "WRITER"
      user_by_email = access.value
    }
  }

  lifecycle {
    prevent_destroy = true
  }

  depends_on = [terraform_data.config_checks, google_project_service.required]
}

resource "google_bigquery_dataset" "landing" {
  project                    = var.project
  location                   = var.location
  dataset_id                 = var.landing_dataset
  description                = "Datastream-owned landing tables; explicit source column contract"
  delete_contents_on_destroy = false

  access {
    role           = "OWNER"
    user_by_email  = local.owner.group ? null : local.owner.email
    group_by_email = local.owner.group ? local.owner.email : null
  }
  access {
    role          = "OWNER"
    special_group = "projectOwners"
  }
  access {
    role          = "WRITER"
    user_by_email = local.datastream_agent
  }
  access {
    dataset {
      dataset {
        project_id = var.project
        dataset_id = google_bigquery_dataset.analytics.dataset_id
      }
      target_types = ["VIEWS"]
    }
  }
  dynamic "access" {
    for_each = local.refresh_email == null ? [] : [local.refresh_email]
    content {
      role          = "READER"
      user_by_email = access.value
    }
  }

  lifecycle {
    prevent_destroy = true
  }

  depends_on = [terraform_data.config_checks, google_project_service.required]
}
