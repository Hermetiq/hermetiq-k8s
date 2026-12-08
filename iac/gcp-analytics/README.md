# Hermetiq BigQuery analytics store (OpenTofu)

This module provisions Hermetiq's BigQuery analytics store (OLAP) in your own
Google Cloud project:

- Datastream CDC from your Hermetiq PostgreSQL into a landing dataset;
- the analytics views over the landing tables;
- the prepared tables and the Cloud Scheduler jobs that refresh them;
- the reader identity bep-nats queries as, and the refresh identity the jobs
  run as, unless another team manages IAM;
- a Cloud Monitoring alert when a refresh fails.

It renders the same SQL, from the same versioned contract bundle, as the
analytics store Hermetiq Cloud runs, so Hermetiq reads the same tables and
views either way.

BigQuery analytics is optional and **off by default** in the Hermetiq chart.
Analytics queries use PostgreSQL by default. See the
[chart's BigQuery integration guide](../../charts/hermetiq/README.md#bigquery-analytics-optional)
for the Helm settings that connect Hermetiq to this store.

## Analytics coverage

The store supports build and project trends, cache and remote execution
analytics, target and test analytics, critical paths, build metrics, and
failed or flaky action trends through the dashboard and corresponding MCP
tools. PostgreSQL continues to serve ingestion, application state, build
lists, individual build details, and profile and change-impact trends.
Build History charts can combine BigQuery history with recent PostgreSQL
data.

With `tables = null` and `cache_stream_enabled = true` (the defaults), the
module selects the full contract used by Hermetiq Cloud:

| Dataset | Objects | Purpose |
|---|---|---|
| Landing | 21 tables: 17 on the core stream, 4 on the cache stream | Replicated build, action, target, test, cache, project, and worker data |
| Analytics | 29 views | Query the replicated data and its aggregates |
| Analytics | 6 prepared tables | Store target trend rollups, test facts, and refresh state |

Two scheduled jobs refresh target trends and test facts. Other analytics
families query the views over the replicated tables. The
[versioned contract manifest](../bundle/manifest.json) lists every table,
view, and refresh job.

Follow the staged [apply order](#apply-order) to enable `streams_enabled`
and `views_enabled`, with both stream states set to `RUNNING`. A restricted
`tables` list or a disabled cache stream reduces coverage and omits views
and refresh jobs whose required source tables are missing. Turning on
`olap.bigquery.enabled` in Helm configures API reads after this provisioning
is complete.

## Requirements

- OpenTofu 1.8 or later.
- `hashicorp/google` 7.16 or later, below 8.0. Earlier versions lack the
  PostgreSQL `ssl_config` block on Datastream profiles or the
  `google_bigquery_table` data source the landing check reads.
- `curl` 7.55 or later and a POSIX shell where `tofu apply` runs, unless you
  set `wait_for_landing_jobs = false`. `google_bigquery_job` returns as soon
  as a job exists, so the module waits for each landing DDL job by polling
  BigQuery's `jobs.get` with the provider's credentials.
- The contract bundle. By default the module reads `../bundle`, beside the
  module in this repository. If you copy the module elsewhere, copy the bundle
  too and set `bundle_dir`.
- Hermetiq application 1.0.4 or later for the API that reads the store. The
  bundle here is contract 1.1.0 (`iac/bundle/SOURCE`): when one project falls
  far behind, its refresh holds back only that project, and the API must
  recognize those holds. An older API would show a held project's partial
  data as complete.

## Before you apply

You own these. The module expects them and doesn't create them.

| Prerequisite | Notes |
|---|---|
| PostgreSQL logical decoding | `wal_level = logical` (Cloud SQL: `cloudsql.logical_decoding=on`), with two spare replication slots and WAL senders. |
| Publications `<publication_prefix>_core` and `<publication_prefix>_cache`, and their column grants | Created by `dbadmin migrate --cdc-publication-prefix <publication_prefix>` (add `--cdc-role <user>` for a user other than `datastream_user`). Check with `dbadmin verify --cdc-publication-prefix <publication_prefix>`. |
| A PostgreSQL user with `REPLICATION` and the CDC column grants | `source_user`, default `datastream_user`. |
| Replication slots `<publication_prefix>_core` and `<publication_prefix>_cache` | Create them before the streams apply; see below. Datastream doesn't create them. |
| A network path from Datastream to PostgreSQL, and TLS | One of: a public address that allowlists the `datastream_static_ips` output; a Datastream private connection (VPC peering) that you create, passed as `source_private_connection`; or a bastion for a forward SSH tunnel, passed as `source_ssh_tunnel` and `source_ssh_private_key`. Whichever you use, Datastream verifies the server certificate against `source_ca_certificate`. |
| The Datastream service agent | `service-<project_number>@gcp-sa-datastream.iam.gserviceaccount.com`. Google creates it when the API is enabled. If the landing dataset's ACL rejects it, run `gcloud beta services identity create --service=datastream.googleapis.com --project=<project>`. |
| BigQuery data access audit logs | On by default. The refresh-failure alert reads them. |
| Permissions of the identity running OpenTofu | It enables APIs and creates datasets, Datastream resources, two service accounts, project IAM, Scheduler jobs, log metrics and an alert policy. It also needs `iam.serviceAccounts.actAs` on the refresh account (`<resource_prefix>-target-trends`), because the Scheduler jobs run as it, and, with `reader_ksa`, `iam.serviceAccounts.setIamPolicy` on the reader account (Service Account Admin; Editor isn't enough). |

### Replication slots

Datastream doesn't create replication slots. A stream fails validation with
`POSTGRES_VALIDATE_REPLICATION_SLOT` until its slot exists. Slots come after the
publications (`dbadmin` refuses to create a publication whose slot already
exists), and creating one needs `REPLICATION`, so it runs as `source_user`, not
as the application user. Cloud SQL's `postgres` user doesn't have
`REPLICATION` either.

- **With the Hermetiq chart,** set `olap.cdc.replicationSlots.enabled` and the
  Secret holding `source_user`'s password. The schema Job then runs
  `dbadmin ensure-cdc-slots` right after it creates the publications.
- **By hand,** run `dbadmin ensure-cdc-slots --cdc-publication-prefix=<publication_prefix>`
  with `DB_USER` set to `source_user`, or the SQL it runs:

  ```sql
  SELECT pg_create_logical_replication_slot('<publication_prefix>_core', 'pgoutput');
  SELECT pg_create_logical_replication_slot('<publication_prefix>_cache', 'pgoutput');
  ```

Skip the cache slot when `cache_stream_enabled = false`
(`ensure-cdc-slots --cache-slot=false`). The Hermetiq chart's partition
maintenance waits on both slots before it drops old partitions, so with the
chart keep `cache_stream_enabled = true`; the chart refuses a setup without
the cache slot. A slot retains WAL from the moment it exists, so create the slots just
before the apply that starts the streams. The module never creates or drops a
slot.

The chart's `olap.cdc.replicationSlots` creates any missing slot on every
chart upgrade. Nothing reads a slot whose stream is gone, and PostgreSQL keeps
WAL for it until the disk fills. Whenever you drop a slot, turn off
`olap.cdc.replicationSlots` (or remove `olap.cdc`) in the same change.
Setting PostgreSQL's `max_slot_wal_keep_size` bounds the WAL an unread slot
can keep.

## Usage

```hcl
module "analytics" {
  source = "git::https://github.com/Hermetiq/hermetiq-k8s.git//iac/gcp-analytics?ref=<release>"

  project            = "acme-analytics"
  location           = "europe-west1"
  landing_dataset    = "hermetiq_landing"
  analytics_dataset  = "hermetiq_analytics"
  source_database    = "hermetiq"
  resource_prefix    = "hermetiq"
  publication_prefix = "hermetiq_analytics"

  project_number        = "123456789012"
  owner_email           = "group:data-platform@acme.example"
  source_password       = var.datastream_password
  source_ca_certificate = file("server-ca.pem")

  # A private address, reached through a Datastream private connection you created.
  source_host               = "10.20.0.5"
  source_private_connection = "projects/acme-analytics/locations/europe-west1/privateConnections/hermetiq-pg"

  # The chart's API service account, bound to a new reader identity. If the
  # chart already sets gcpWorkloadIdentity, set existing_service_accounts
  # instead; see "Which Google account the API reads as".
  reader_ksa = { namespace = "hermetiq", name = "bep-nats" }

  refresh_notification_channels = ["projects/acme-analytics/notificationChannels/1234567890"]

  # Keep the complete analytics table set (these are the defaults).
  tables               = null
  cache_stream_enabled = true

  # Set these stage by stage; see "Apply order".
  streams_enabled    = true
  core_stream_state  = "RUNNING"
  cache_stream_state = "RUNNING"
  views_enabled      = true
}
```

### Apply order

Each step is one apply, so each stage is checked before the next one starts.

1. **Defaults** (`streams_enabled = false`). Enables the APIs, and creates the
   datasets, the connection profiles and the reader identity. Creating the
   source profile tests the connection to PostgreSQL. If you connect over a
   public address, allow `datastream_static_ips` on the database first.
2. **Database setup.** Run `dbadmin migrate --cdc-publication-prefix`, then
   create the replication slots as `source_user` (see above), in that order.
   With the Hermetiq chart both are one upgrade: `olap.cdc.publicationPrefix`
   and `olap.cdc.replicationSlots`. Set `olap.cdc.publicationPrefix` even if
   you create the publications and slots by hand: it is also what makes the
   chart's partition maintenance wait for the streams before it drops old
   partitions, and the chart refuses `olap.bigquery` without it while
   partition maintenance runs.
3. **Streams:** `streams_enabled = true`, `core_stream_state = "RUNNING"`,
   `cache_stream_state = "RUNNING"`. Runs the landing DDL, waits for it,
   checks every landing table and starts both streams, which backfill all
   rows.
4. **Wait for the backfill**: both streams `RUNNING` without errors, and the
   landing tables filling.
5. **Views:** `views_enabled = true`. Creates the views, the prepared tables,
   the refresh identity and jobs, and the alert.
6. **Turn analytics on in the chart.** The API reads BigQuery as the Google
   account on the chart's Kubernetes service account
   (`gcpWorkloadIdentity.serviceAccount`); see
   [Which Google account the API reads as](#which-google-account-the-api-reads-as).
   Copy `bep_nats_env` into `olap.bigquery`, keep the step 2 `olap.cdc`
   values, and set `gcpWorkloadIdentity` only if the chart doesn't set it yet:

   ```yaml
   olap:
     bigquery:
       enabled: true
       project: acme-analytics       # QUERY_OLAP_BQ_PROJECT
       dataset: hermetiq_analytics   # QUERY_OLAP_BQ_DATASET
       location: europe-west1        # QUERY_OLAP_BQ_LOCATION
     cdc:
       publicationPrefix: hermetiq_analytics   # from step 2
   # Only on an install without gcpWorkloadIdentity:
   gcpWorkloadIdentity:
     enabled: true
     serviceAccount: hermetiq-olap-reader@acme-analytics.iam.gserviceaccount.com   # reader_service_account
   ```

   To check, run `kubectl -n <namespace> get serviceaccount <name> -o yaml`
   and look for the `iam.gke.io/gcp-service-account` annotation, then open
   the dashboard's Targets page: it shows data once the first refresh
   publishes, not an authentication error.

### Which Google account the API reads as

Every Hermetiq Pod runs as the chart's Kubernetes service account
(`serviceAccount.name`, default `bep-nats`), and that account maps to one
Google account, set by the chart's `gcpWorkloadIdentity`. Pick one of:

- **The chart already sets `gcpWorkloadIdentity`**, for example for progress
  logs, trace profiles or output files in Cloud Storage. Keep it: replacing
  it with a new reader account would take that storage access away from
  every Hermetiq Pod. From the first apply, name that account as
  `existing_service_accounts.reader` and leave `reader_ksa` unset. The module
  grants it READER on the analytics dataset. Grant it
  `roles/bigquery.jobUser` on `project` yourself; the module doesn't grant
  project IAM to an account it didn't create:

  ```bash
  gcloud projects add-iam-policy-binding <project> \
    --member="serviceAccount:<account>" --role=roles/bigquery.jobUser
  ```

- **The chart doesn't set `gcpWorkloadIdentity`.** Let the module create the
  reader and set `reader_ksa` to the chart's Kubernetes service account; the
  module grants READER and `roles/bigquery.jobUser` and creates the Workload
  Identity binding. Then set `gcpWorkloadIdentity` to `reader_service_account`
  as in step 6. Without `reader_ksa`, grant `roles/iam.workloadIdentityUser`
  on that account to `serviceAccount:<project>.svc.id.goog[<namespace>/<name>]`
  yourself.

If you manage the Kubernetes service account outside the chart
(`serviceAccount.create: false`), the chart can't annotate it: add the
`iam.gke.io/gcp-service-account` annotation where it's managed.

Readers serve a family only while its refresh marker is younger than 45
minutes. A new install reports analytics as unavailable until the first
refresh publishes each marker. That is normal: it doesn't mean zero results.

At each stage, `tofu apply` checks every rule before it changes anything. For
example:
- views need streams, and need each enabled stream `RUNNING` or `PAUSED`;
- a `PAUSED` stream needs `allow_paused_slot_retention`;
- `tables` may only name contract tables;
- every bundle input must match the contract's pattern.

When streams are enabled, the module:
1. runs one BigQuery DDL job per stream, which creates any missing landing
   tables;
2. waits for each job to finish, and fails if it failed;
3. reads every landing table and compares it with the contract: columns and
   types, primary key, `DAY` partitioning and the `hermetiq_landing_layout`
   label, and clustering. Columns the contract doesn't list are allowed.

Any difference fails the apply before a stream starts. The error names every
table and difference. A table in an older layout needs
`dbadmin olap-landing-layout --migrate` with the streams paused.

## Inputs

**Contract inputs.** Each is validated against the contract's pattern:
`project`, `location`, `landing_dataset`, `analytics_dataset`,
`source_database`, `source_schema` (default `public`), `resource_prefix` (at
most 16 characters) and `publication_prefix`. `location` must also be a
region such as `europe-west1`: Datastream and Cloud Scheduler have no
multi-region location such as `us` or `eu`.

**Resource inputs:**

| Variable | Default | Meaning |
|---|---|---|
| `project_number` | required | Names the Datastream service agent, which gets WRITER on the landing dataset |
| `owner_email` | required | OWNER of both datasets. A plain email is a user; write a Google Group as `group:<email>` (also `user:` and `serviceAccount:`) |
| `analyst_emails` | `[]` | READER on the analytics dataset, written like `owner_email` |
| `source_host`, `source_port`, `source_user` | host required, `5432`, `datastream_user` | PostgreSQL connection |
| `source_password`, `source_ca_certificate` | required, sensitive | Credentials and the server CA |
| `source_private_connection` | `null` | Your Datastream private connection, as `projects/<p>/locations/<l>/privateConnections/<id>` |
| `source_ssh_tunnel`, `source_ssh_private_key` | `null` | Bastion (`hostname`, `username`, `port` default 22) and its PEM key, for a forward SSH tunnel. `source_host` is then the address as the bastion sees it |
| `reader_ksa` | `null` | Kubernetes service account (`namespace`, `name`, optional `workload_identity_project`) allowed to impersonate the reader account. It creates the IAM binding only; the account still needs the chart's `gcpWorkloadIdentity` annotation (Apply order, step 6) |
| `existing_service_accounts` | `null` | Existing `reader` and/or `refresh` accounts to use instead of creating them; see below |
| `enable_project_services` | `true` | Enable the BigQuery, Datastream, Cloud Scheduler, Logging, Monitoring and IAM APIs |
| `refresh_notification_channels` | `[]` | Channels for the refresh-failure alert |
| `streams_enabled`, `views_enabled` | `false` | Stage switches; see Apply order |
| `cache_stream_enabled` | `true` | Carry the cache tables on their own stream |
| `core_stream_state`, `cache_stream_state` | `NOT_STARTED` | `NOT_STARTED`, `RUNNING` or `PAUSED` |
| `allow_paused_slot_retention` | `false` | Allow `PAUSED`; PostgreSQL keeps WAL for a paused stream |
| `tables` | `null` (all) | Provision only these contract tables |
| `landing_job_nonce` | `""` | Re-run unchanged landing DDL |
| `wait_for_landing_jobs` | `true` | Wait for each landing DDL job; needs `curl` |
| `wait_for_refresh_metrics` | `true` | Before creating the refresh-failure alert, wait until Cloud Monitoring knows its new log metrics (otherwise the first apply can fail with 404); needs `curl` |
| `bundle_dir` | `null` (`../bundle`) | Where the contract bundle is |
| `refresh_log_bucket` | `null` | Keep refresh failure logs in their own bucket; see Alerting |

### Existing accounts, or IAM managed elsewhere

`existing_service_accounts` names accounts the module shouldn't create. Each
field is optional; a field you leave out is created here.

- **An install that already runs** usually has an account bep-nats runs as
  (the chart's `gcpWorkloadIdentity.serviceAccount`). Name it as `reader`, and
  the module grants it READER on the analytics dataset instead of creating a
  new reader:

  ```hcl
  existing_service_accounts = {
    reader = "<account bep-nats runs as>@<project>.iam.gserviceaccount.com"
  }
  ```

  That account also needs `roles/bigquery.jobUser` on `project`, if it doesn't
  have it already.
- **Where a separate team grants IAM,** name both, created and granted there.
  The refresh account must belong to `project`: Cloud Scheduler only runs a
  job as a service account of the job's own project. The reader may live in
  another project.

  ```hcl
  existing_service_accounts = {
    reader  = "<reader>@<project>.iam.gserviceaccount.com"
    refresh = "<refresh>@<project>.iam.gserviceaccount.com"
  }
  ```

For each account you name, the module creates no service account, project IAM
binding or (for the reader) Workload Identity binding, and refuses
`reader_ksa` with an existing reader. It still names the accounts in the
dataset ACLs it owns (READER on analytics for the reader; WRITER on analytics
and READER on landing for the refresh account, once `views_enabled` is on) and
runs the Scheduler jobs as the refresh account. Whoever manages a named account
grants:

- `roles/bigquery.jobUser` on the project;
- for the reader, `roles/iam.workloadIdentityUser` for the API's Kubernetes
  service account;
- for the refresh account, `iam.serviceAccounts.actAs` to the identity that
  applies the module.

## Outputs

- `landing_dataset`, `analytics_dataset`, `location`, `source_database`,
  `source_schema`;
- `core_stream`, `core_publication`, `core_replication_slot`, and the same for
  `cache`;
- `reader_service_account`, `refresh_service_account_email`;
- `datastream_static_ips`;
- `prepared_tables`;
- `olap_contract_version`;
- `bep_nats_env`.

`bep_nats_env` holds the API's environment:
- `QUERY_OLAP_PROVIDER=bigquery` and `QUERY_OLAP_MODE=on`;
- `QUERY_OLAP_BQ_PROJECT`, `QUERY_OLAP_BQ_DATASET` and `QUERY_OLAP_BQ_LOCATION`;
- `QUERY_OLAP_BQ_LANDING_DATASET`, when the landing dataset isn't the
  analytics dataset with `_analytics` replaced by `_landing`;
- `QUERY_OLAP_BQ_LANDING_TABLE_PREFIX`, when `source_schema` isn't `public`.

## Alerting

The module creates two log-based metrics and one alert policy,
`<resource_prefix> analytics refresh failed`:

- `<resource_prefix>-analytics-refresh-failures` counts refresh jobs that ran
  and failed. Its source is the BigQuery data-access audit log.
- `<resource_prefix>-analytics-refresh-submit-failures` counts Cloud Scheduler
  attempts that failed before BigQuery created a job, for example a 403 from
  `jobs.insert` after the refresh account lost a permission.

Log-based metrics count entries as Cloud Logging receives them, so the alert
works even when your project's `_Default` sink is disabled or excludes these
logs. In that case, though, nobody can read the entries in Logs Explorer. Set
`refresh_log_bucket = {}` to route just these entries to a log bucket,
`<resource_prefix>-analytics-refresh`, kept for 30 days by default.

This alert sees only failures. A paused Scheduler job, a run that never
starts, or a refresh that succeeds without publishing leaves no failed job, so
it can't catch them: analytics just go unavailable 45 minutes after the last
publication. Those show up in the markers, which the API checks and reports as
`hermetiq_olap_publication_status{family, status}` (`fresh`, `stale`,
`missing`, `invalid`, `error`) and `hermetiq_olap_publication_age_seconds`,
over OTLP, from application v1.0.4. The module doesn't alert on them. To get
alerts:

- **With VictoriaMetrics**, set the chart's `olap.bigquery.alerts.enabled`. It
  renders a VMRule with three alerts: not fresh for 15 minutes (critical),
  missing for an hour on an install that has never had a stale marker
  (warning, as on a new install), and not reported for 30 minutes (warning).
- **With another Prometheus-compatible stack**, copy the rules from the chart's
  `templates/vmrule-olap-publication.yaml` into your own alerting.

## Operations

- **Upgrading the contract.** The module refuses a bundle whose major
  `contract_version` isn't 1. A minor version is additive: `tofu apply`
  updates views and Scheduler bodies in place. If the landing DDL changed, a
  new job runs. Check `olap_contract_version` against the release notes.
  Always upgrade Hermetiq first, then apply the new bundle: the chart upgrade
  runs `dbadmin migrate`, which adds new source columns and tables to the
  publications, and a stream that names a column its publication doesn't
  have fails. Contract 1.1.0 needs Hermetiq 1.0.4 or later.
- **Pausing a stream.** Set its state to `PAUSED` with
  `allow_paused_slot_retention = true`. PostgreSQL retains WAL while it's
  paused, so keep the window short.
- **Removing a stream, or turning `cache_stream_enabled` off.** Streams,
  profiles and datasets have `prevent_destroy`, so the plan fails until you
  remove the protection on purpose. Drop the stream's replication slot (named
  as in the `*_replication_slot` output) in the same change, or PostgreSQL
  keeps retaining WAL, and turn off the chart's `olap.cdc.replicationSlots`
  so the next chart upgrade doesn't create the slot again. The chart doesn't
  support a module without the cache stream; see Replication slots. Turning the cache stream back on needs its slot created again first.
- **Destroying.** Datasets, connection profiles and streams have
  `prevent_destroy`. Prepared, marker and state tables have
  `deletion_protection`. A destroy fails until you remove those deliberately.
  Datasets are never deleted with contents.
- **Dataset ACLs** are authoritative: a grant added outside the module
  disappears on the next apply that touches the dataset.
- **Rotating the server CA.** Datastream doesn't return the CA, so the module
  ignores changes to the source profile's TLS settings. Update the profile in
  the Datastream console or API to trust both the old and new CA, then set
  `source_ca_certificate` to the same bundle.
- **Rotating the password.** Create a second user with the same grants
  (`dbadmin migrate --cdc-publication-prefix <prefix> --cdc-role <user>`).
  Switch `source_user` and `source_password` and apply. Once the stream is
  `RUNNING` and landing data is fresh, drop the old user.
- **Re-running landing DDL.** A job ID hashes the DDL, so a new bundle runs
  new jobs. To run unchanged DDL again, for example after its job aged out of
  BigQuery's six-month job history, change `landing_job_nonce`. A failed job
  fails the apply with BigQuery's error. A wait that times out after 10 minutes
  fails it too, and the next apply waits again.
- **Recovering a lost prepared table.** Each prepared family is one recovery
  unit: its fact tables together with their snapshot and marker rows.
  - Test facts: `test_summary_facts_v1`, `test_attempt_facts_v1` and
    `test_fact_snapshots_v1` (refresh job `<resource_prefix>-test-facts-refresh`).
  - Target trends: `target_trend_rollups_v1`, whose `grouping_id = 3` rows are
    hour headers and whose `grouping_id = 7` row is the marker (refresh job
    `<resource_prefix>-target-trends-refresh`).

  To repair a lost, corrupted or recreated table:
  1. Pause that family's Scheduler job and wait for any submitted job to
     finish.
  2. Reset every table in the family: fact rows and all header and marker
     rows. Never keep old hour headers after recreating a single fact table;
     they would tell the refresh those hours are already prepared.
  3. Resume the job. The refresh then prepares history over several passes,
     and Hermetiq reports the family unavailable until its marker publishes.

  The `*_refresh_state_v1` tables hold only a concurrency fence and can stay.

## Tests

Every test is plan-only with a mock provider and needs no credentials:

```bash
tofu init -backend=false
tofu test
sh tests/wait_for_bigquery_job_test.sh
sh tests/wait_for_metric_descriptors_test.sh
```

CI runs the same checks with `.buildkite/scripts/opentofu-checks.sh`.
`../bundle` is generated with each Hermetiq release and copied in; don't edit
it here.

The module uses only features OpenTofu and Terraform share.
