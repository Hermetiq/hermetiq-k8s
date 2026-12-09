terraform {
  required_version = ">= 1.8.0"

  required_providers {
    # 7.16 is the first release with PostgreSQL ssl_config on Datastream
    # connection profiles; data "google_bigquery_table" needs 6.37.
    google = {
      source  = "hashicorp/google"
      version = ">= 7.16, < 8.0"
    }
  }
}
