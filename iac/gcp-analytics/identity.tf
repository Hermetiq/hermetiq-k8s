resource "google_project_service" "required" {
  for_each = var.enable_project_services ? toset([
    "bigquery.googleapis.com",
    "datastream.googleapis.com",
    "cloudscheduler.googleapis.com",
    "logging.googleapis.com",
    "monitoring.googleapis.com",
    "iam.googleapis.com",
  ]) : toset([])

  project            = var.project
  service            = each.value
  disable_on_destroy = false
}

# The identity bep-nats reads the analytics dataset as. It needs no landing
# access: the analytics dataset is authorized for views on the landing dataset.
resource "google_service_account" "reader" {
  count = local.manage_reader ? 1 : 0

  project      = var.project
  account_id   = "${var.resource_prefix}-olap-reader"
  display_name = "${var.resource_prefix} OLAP reader"

  depends_on = [google_project_service.required]
}

resource "google_project_iam_member" "reader_job_user" {
  count = local.manage_reader ? 1 : 0

  project = var.project
  role    = "roles/bigquery.jobUser"
  member  = "serviceAccount:${google_service_account.reader[0].email}"
}

resource "google_service_account_iam_member" "reader_workload_identity" {
  count = local.manage_reader && var.reader_ksa != null ? 1 : 0

  service_account_id = google_service_account.reader[0].name
  role               = "roles/iam.workloadIdentityUser"
  member             = "serviceAccount:${coalesce(var.reader_ksa.workload_identity_project, var.project)}.svc.id.goog[${var.reader_ksa.namespace}/${var.reader_ksa.name}]"
}

# The addresses Datastream connects from, for the database's IP allowlist.
data "google_datastream_static_ips" "this" {
  project  = var.project
  location = var.location

  depends_on = [google_project_service.required]
}
