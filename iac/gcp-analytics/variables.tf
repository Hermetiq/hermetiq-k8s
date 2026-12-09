# Bundle inputs. Each validation repeats the manifest's pattern so a bad value
# fails at the variable; checks.tf also matches every value against the
# manifest itself, so a contract change can't leave a stale pattern here.

variable "project" {
  description = "Google Cloud project ID that holds both datasets, the Datastream resources and the refresh jobs."
  type        = string
  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]$", var.project))
    error_message = "project must match ^[a-z][a-z0-9-]{4,28}[a-z0-9]$."
  }
}

variable "location" {
  description = "Google Cloud region of the datasets, Datastream resources and refresh jobs, for example europe-west1."
  type        = string
  validation {
    # A region: Datastream and Cloud Scheduler have no multi-region location,
    # so us or eu would create the datasets and then fail.
    condition     = can(regex("^[a-z]+-[a-z]+[0-9]+$", var.location))
    error_message = "location must be a Google Cloud region such as europe-west1, not a multi-region such as us or eu."
  }
}

variable "landing_dataset" {
  description = "BigQuery dataset ID that receives the Datastream CDC landing tables."
  type        = string
  validation {
    condition     = can(regex("^[A-Za-z0-9_]{1,1000}$", var.landing_dataset))
    error_message = "landing_dataset must match ^[A-Za-z0-9_]{1,1000}$."
  }
}

variable "analytics_dataset" {
  description = "BigQuery dataset ID that holds the views and the prepared refresh tables."
  type        = string
  validation {
    condition     = can(regex("^[A-Za-z0-9_]{1,1000}$", var.analytics_dataset))
    error_message = "analytics_dataset must match ^[A-Za-z0-9_]{1,1000}$."
  }
}

variable "source_database" {
  description = "PostgreSQL database that Datastream reads."
  type        = string
  validation {
    condition     = can(regex("^[A-Za-z_][A-Za-z0-9_-]{0,62}$", var.source_database))
    error_message = "source_database must match ^[A-Za-z_][A-Za-z0-9_-]{0,62}$."
  }
}

variable "source_schema" {
  description = "PostgreSQL schema of the CDC source tables. Datastream names each landing table <source_schema>_<table>."
  type        = string
  default     = "public"
  validation {
    condition     = can(regex("^[a-z_][a-z0-9_]{0,62}$", var.source_schema))
    error_message = "source_schema must match ^[a-z_][a-z0-9_]{0,62}$."
  }
}

variable "resource_prefix" {
  description = "Prefix of the Datastream profile and stream IDs, landing job IDs, refresh job names and the refresh service account <resource_prefix>-target-trends."
  type        = string
  validation {
    condition     = can(regex("^[a-z](?:[a-z0-9-]{0,14}[a-z0-9])?$", var.resource_prefix))
    error_message = "resource_prefix must match ^[a-z](?:[a-z0-9-]{0,14}[a-z0-9])?$ (the service account ID <resource_prefix>-target-trends must fit in 30 characters)."
  }
}

variable "publication_prefix" {
  description = "Prefix of the PostgreSQL publications and replication slots <publication_prefix>_core and <publication_prefix>_cache."
  type        = string
  validation {
    condition     = can(regex("^[a-z_][a-z0-9_]{0,56}$", var.publication_prefix))
    error_message = "publication_prefix must match ^[a-z_][a-z0-9_]{0,56}$."
  }
}

# Resource-level inputs.

variable "project_number" {
  description = "Numeric project number of var.project; names the Datastream service agent."
  type        = string
  validation {
    condition     = can(regex("^[0-9]+$", var.project_number))
    error_message = "project_number must be the numeric project number."
  }
}

variable "owner_email" {
  description = "User or group that owns both datasets: an email, or user:, group: or serviceAccount: and an email. A plain email is a user; a Google Group needs group:."
  type        = string
  validation {
    condition     = can(regex("^((user|group|serviceAccount):)?[^:@\\s]+@[^:@\\s]+$", var.owner_email))
    error_message = "owner_email must be an email, optionally prefixed with user:, group: or serviceAccount:."
  }
}

variable "analyst_emails" {
  description = "Users or groups granted READER on the analytics dataset, written like owner_email."
  type        = list(string)
  default     = []
  validation {
    condition     = alltrue([for email in var.analyst_emails : can(regex("^((user|group|serviceAccount):)?[^:@\\s]+@[^:@\\s]+$", email))])
    error_message = "each analyst must be an email, optionally prefixed with user:, group: or serviceAccount:."
  }
}

variable "source_host" {
  description = "PostgreSQL host Datastream connects to: a public address by default, a private address in the peered VPC with source_private_connection, or the address as seen from the bastion with source_ssh_tunnel."
  type        = string
  validation {
    condition     = var.source_host != ""
    error_message = "source_host is required."
  }
}

variable "source_port" {
  description = "PostgreSQL port."
  type        = number
  default     = 5432
  validation {
    condition     = var.source_port >= 1 && var.source_port <= 65535 && floor(var.source_port) == var.source_port
    error_message = "source_port must be a TCP port."
  }
}

variable "source_user" {
  description = "PostgreSQL user with REPLICATION and the CDC column grants."
  type        = string
  default     = "datastream_user"
}

variable "source_password" {
  description = "Password of source_user."
  type        = string
  sensitive   = true
}

variable "source_ca_certificate" {
  description = "PEM CA bundle that signed the PostgreSQL server certificate. Changes after creation are ignored; see the README for CA rotation."
  type        = string
  sensitive   = true
}

variable "source_private_connection" {
  description = "Existing Datastream private connection to reach PostgreSQL through, as projects/<project>/locations/<location>/privateConnections/<id>. Null connects over the public address."
  type        = string
  default     = null
  validation {
    condition     = var.source_private_connection == null || can(regex("^projects/[^/]+/locations/[^/]+/privateConnections/[^/]+$", var.source_private_connection))
    error_message = "source_private_connection must be projects/<project>/locations/<location>/privateConnections/<id>."
  }
}

variable "source_ssh_tunnel" {
  description = "Bastion that Datastream reaches PostgreSQL through with a forward SSH tunnel. Needs source_ssh_private_key."
  type = object({
    hostname = string
    port     = optional(number, 22)
    username = string
  })
  default = null
  validation {
    condition     = var.source_ssh_tunnel == null || try(var.source_ssh_tunnel.hostname != "" && var.source_ssh_tunnel.username != "" && var.source_ssh_tunnel.port >= 1 && var.source_ssh_tunnel.port <= 65535 && floor(var.source_ssh_tunnel.port) == var.source_ssh_tunnel.port, false)
    error_message = "source_ssh_tunnel needs a hostname, a username and a TCP port."
  }
}

variable "source_ssh_private_key" {
  description = "PEM private key Datastream uses to log in to source_ssh_tunnel."
  type        = string
  default     = null
  sensitive   = true
}

variable "refresh_notification_channels" {
  description = "Monitoring notification channels for the refresh-failure alert, as projects/<project>/notificationChannels/<id>."
  type        = list(string)
  default     = []
  validation {
    condition     = alltrue([for channel in var.refresh_notification_channels : can(regex("^projects/[^/]+/notificationChannels/[^/]+$", channel))])
    error_message = "Each refresh_notification_channels entry must be projects/<project>/notificationChannels/<id>."
  }
}

variable "streams_enabled" {
  description = "Create the landing DDL jobs and the Datastream streams."
  type        = bool
  default     = false
}

variable "views_enabled" {
  description = "Create the views, prepared tables, refresh jobs and refresh-failure alert. Requires streams_enabled."
  type        = bool
  default     = false
}

variable "cache_stream_enabled" {
  description = "Carry the cache tables on the cache stream."
  type        = bool
  default     = true
}

variable "core_stream_state" {
  description = "Desired state of the core stream: NOT_STARTED, RUNNING or PAUSED."
  type        = string
  default     = "NOT_STARTED"
  validation {
    condition     = contains(["NOT_STARTED", "RUNNING", "PAUSED"], var.core_stream_state)
    error_message = "invalid core stream state: want NOT_STARTED, RUNNING or PAUSED."
  }
}

variable "cache_stream_state" {
  description = "Desired state of the cache stream: NOT_STARTED, RUNNING or PAUSED."
  type        = string
  default     = "NOT_STARTED"
  validation {
    condition     = contains(["NOT_STARTED", "RUNNING", "PAUSED"], var.cache_stream_state)
    error_message = "invalid cache stream state: want NOT_STARTED, RUNNING or PAUSED."
  }
}

variable "allow_paused_slot_retention" {
  description = "Allow a PAUSED stream. Datastream keeps the replication slot while paused, so PostgreSQL retains WAL."
  type        = bool
  default     = false
}

variable "landing_job_nonce" {
  description = "Changes the landing DDL job IDs so unchanged DDL runs again, for example after its job aged out of BigQuery's history."
  type        = string
  default     = ""
}

variable "tables" {
  description = "Contract landing tables to provision. null provisions every contract table."
  type        = list(string)
  default     = null
  validation {
    condition     = var.tables == null || length(distinct(coalesce(var.tables, []))) == length(coalesce(var.tables, []))
    error_message = "tables has a duplicate name."
  }
}

variable "wait_for_landing_jobs" {
  description = "Wait for each landing DDL job to finish before checking the landing tables. Polls jobs.get with the provider's credentials; needs curl and a POSIX shell where OpenTofu runs."
  type        = bool
  default     = true
}

variable "wait_for_refresh_metrics" {
  description = "Before creating the refresh-failure alert, wait until Cloud Monitoring knows its two new log-based metrics; without the wait the first apply with views_enabled can fail with 404 and need a second apply. Needs curl and a POSIX shell where OpenTofu runs."
  type        = bool
  default     = true
}

variable "bundle_dir" {
  description = "Directory holding the OLAP contract bundle (manifest.json and sql/). Null reads the bundle next to this module, at ../bundle."
  type        = string
  default     = null
}

variable "enable_project_services" {
  description = "Enable the BigQuery, Datastream, Cloud Scheduler, Logging, Monitoring and IAM APIs. They are never disabled on destroy."
  type        = bool
  default     = true
}

variable "reader_ksa" {
  description = "Kubernetes service account bep-nats runs as. It gets roles/iam.workloadIdentityUser on the reader service account. workload_identity_project is the GKE cluster's project when it differs from project. Null skips the binding."
  type = object({
    namespace                 = string
    name                      = string
    workload_identity_project = optional(string)
  })
  default = null
  validation {
    condition = var.reader_ksa == null ? true : (
      can(regex("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$", var.reader_ksa.namespace)) &&
      can(regex("^[a-z0-9]([-.a-z0-9]*[a-z0-9])?$", var.reader_ksa.name))
    )
    error_message = "reader_ksa.namespace and reader_ksa.name must be Kubernetes names."
  }
}

variable "existing_service_accounts" {
  description = "Service accounts created and granted elsewhere, for installs that already have an identity or where another team owns IAM. reader is the account bep-nats already runs as; refresh is the account the refresh jobs run as. Each one that is set replaces the account the module would create, with its project IAM (and, for reader, the Workload Identity binding: reader_ksa must then be null). The module still names both accounts in the dataset ACLs and runs the Scheduler jobs as the refresh account. Null, or a null field, creates that account here."
  type = object({
    reader  = optional(string)
    refresh = optional(string)
  })
  default = null
  validation {
    condition = var.existing_service_accounts == null ? true : (
      (var.existing_service_accounts.reader != null || var.existing_service_accounts.refresh != null) &&
      alltrue([
        for email in compact([var.existing_service_accounts.reader, var.existing_service_accounts.refresh]) :
        can(regex("^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z0-9.-]+\\.iam\\.gserviceaccount\\.com$", email))
      ])
    )
    error_message = "existing_service_accounts needs reader, refresh or both, each a service account email (<id>@<project>.iam.gserviceaccount.com)."
  }
}

variable "refresh_log_bucket" {
  description = "Keep the refresh-failure log entries in a dedicated log bucket, for projects whose _Default sink is disabled or excludes them. null creates no bucket or sink."
  type = object({
    retention_days = optional(number, 30)
    location       = optional(string, "global")
  })
  default = null
}
