resource "google_bigquery_dataset" "analytics" {
  project                    = var.project
  location                   = var.location
  dataset_id                 = var.analytics_dataset
  description                = "Analytical views and prepared tables over the Hermetiq CDC landing tables"
  delete_contents_on_destroy = false

  access {
    role          = "OWNER"
    user_by_email = var.owner_email
  }
  access {
    role          = "OWNER"
    special_group = "projectOwners"
  }
  dynamic "access" {
    for_each = var.analyst_emails
    content {
      role          = "READER"
      user_by_email = access.value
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
    role          = "OWNER"
    user_by_email = var.owner_email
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
