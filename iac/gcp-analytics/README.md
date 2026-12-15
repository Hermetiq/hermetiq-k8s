# Hermetiq BigQuery analytics store (OpenTofu)

This module provisions the BigQuery store behind Hermetiq's optional BigQuery
analytics, in your own Google Cloud project. With the store in place, the
Hermetiq API (the `bep-nats` application the chart deploys) answers trend and
analytics queries from BigQuery instead of PostgreSQL.

Data reaches the dashboard in four hops:

1. Datastream copies a fixed list of PostgreSQL tables and columns into a
   *landing* dataset: every existing row first (the backfill), then each
   change as it happens (CDC).
2. Views in an *analytics* dataset read the landing tables.
3. Two Cloud Scheduler jobs prepare tables for the Targets and Test Analytics
   pages every 15 minutes.
4. The API queries the analytics dataset as a Google service account, called
   the *reader* here.

The module creates:

- both datasets, the landing tables, and the Datastream connection profiles
  and streams;
- the analytics views;
- the prepared tables and the Cloud Scheduler jobs that refresh them;
- the reader service account, and the refresh service account the jobs run
  as, unless you name existing accounts;
- a Cloud Monitoring alert for failed refreshes.

It changes nothing in PostgreSQL or in the cluster. The database role, the
publications, the replication slots and the chart values are yours to set, and
[Apply order](#apply-order) says when.

The SQL comes from a versioned contract bundle, [`../bundle`](../bundle), the
same one Hermetiq Cloud's analytics store is built from, so the API reads the
same tables and views either way.

BigQuery analytics is optional and **off by default** in the Hermetiq chart;
analytics queries use PostgreSQL until you turn it on. The chart's side of the
setup is in its
[BigQuery analytics section](../../charts/hermetiq/README.md#bigquery-analytics-optional).

## Analytics coverage

With the store on, the dashboard and the matching MCP tools read these from
BigQuery: build and project trends, cache and remote execution analytics,
target and test analytics, critical paths, build metrics, and failed or flaky
action trends.

PostgreSQL still serves ingestion, application state, build lists, individual
build details, and profile and change-impact trends. Build History charts
combine BigQuery history with the most recent data from PostgreSQL.

With `tables = null` and `cache_stream_enabled = true` (the defaults), the
module provisions the whole contract:

| Dataset | Objects | Purpose |
|---|---|---|
| Landing | 22 tables: 18 on the core stream, 4 on the cache stream | Replicated build, action, target, test, cache, project, and worker data |
| Analytics | 30 views | Query the replicated data and its aggregates |
| Analytics | 9 prepared tables | Target trend rollups, per-build target facts for filtered target trends, test facts, and the refresh jobs' state |

The [contract manifest](../bundle/manifest.json) lists every table, column,
view and refresh job. A shorter `tables` list or `cache_stream_enabled = false`
reduces coverage: the module leaves out each view and refresh job whose source
tables are missing.

**What is not replicated.** Only the tables and columns in the contract leave
PostgreSQL. Command lines, log and output file locations, failure messages,
host names, worker IP addresses, raw build metadata and project settings are
not copied. The build user, commit SHA and tag values are.

**History and storage.** PostgreSQL drops old partitions after its retention
period (`bootstrap.retentionDays` in the chart, 30 days by default). BigQuery
keeps those rows, so analytics history grows past PostgreSQL's retention. The
landing tables have no partition expiration and the module doesn't support
adding one, so plan for BigQuery storage that grows with your build volume.
A refresh job that would bill more than 2 TiB fails instead of running.

## Requirements

- OpenTofu 1.8 or later. The module uses only features OpenTofu and Terraform
  share.
- `hashicorp/google` 7.16 or later, below 8.0. Earlier versions lack the
  PostgreSQL `ssl_config` block on Datastream profiles or the
  `google_bigquery_table` data source the landing check reads.
- `curl` 7.55 or later and a POSIX shell on the machine that runs
  `tofu apply`. The module uses them to wait for BigQuery jobs and for new
  Cloud Monitoring metrics; `wait_for_landing_jobs = false` and
  `wait_for_refresh_metrics = false` turn the waits off.
- The contract bundle. The module reads `../bundle`, beside it in this
  repository, and the `git::` source in [Usage](#usage) fetches both. If you
  copy the module elsewhere, copy the bundle too and set `bundle_dir`.
- Hermetiq application images 1.1.0 or later. The bundle here is contract
  2.1.0 (`iac/bundle/SOURCE`). When one project's prepared history is far
  behind, a refresh holds back only that project, and the API has to
  recognize the hold. An older API would show a held project's partial data
  as complete.
- A GKE cluster with Workload Identity. The chart gives the API its Google
  identity through `gcpWorkloadIdentity`
  ([Which Google account the API reads as](#which-google-account-the-api-reads-as));
  this guide doesn't cover other ways to supply Google credentials.

## Before you apply

You own everything in this table. The module expects it and doesn't create it.

| Prerequisite | Notes |
|---|---|
| PostgreSQL logical decoding | `wal_level = logical` (on Cloud SQL, the flag `cloudsql.logical_decoding=on`). Changing it restarts PostgreSQL, so schedule it. `max_replication_slots` and `max_wal_senders` each need room for two more. |
| A PostgreSQL role for Datastream | `source_user`, default `datastream_user`, with `LOGIN` and `REPLICATION` and no other access to the schema; see [PostgreSQL role](#postgresql-role). |
| Publications `<publication_prefix>_core` and `<publication_prefix>_cache`, and the role's `SELECT` grants on the replicated tables | Created by `dbadmin migrate --cdc-publication-prefix`, which the chart's schema Job runs when `olap.cdc.publicationPrefix` is set. |
| Replication slots `<publication_prefix>_core` and `<publication_prefix>_cache` | Datastream doesn't create them. Create them after the publications and just before the streams start; see [Replication slots](#replication-slots). |
| A network path from Datastream to PostgreSQL | One of the three in [Network path and TLS](#network-path-and-tls). |
| The PostgreSQL server's CA certificate | `source_ca_certificate`. PostgreSQL must accept TLS connections; Datastream verifies the server certificate against this CA. |
| The Datastream service agent | `service-<project_number>@gcp-sa-datastream.iam.gserviceaccount.com`. Google creates it when the Datastream API is enabled, which can lag the first apply. If that apply fails because the landing dataset rejects the account, run `gcloud beta services identity create --service=datastream.googleapis.com --project=<project>` and apply again. |
| BigQuery data access audit logs | On by default. The refresh-failure alert reads them. |
| Permissions for the identity that runs OpenTofu | It enables APIs and creates datasets, Datastream resources, two service accounts, project IAM bindings, Scheduler jobs, log-based metrics and an alert policy. It also needs `iam.serviceAccounts.actAs` on the refresh account (`<resource_prefix>-target-trends`), because the Scheduler jobs run as it. With `reader_ksa`, it needs `iam.serviceAccounts.setIamPolicy` on the reader account: that is Service Account Admin, and Editor isn't enough. |

You also need the project number for `project_number`:

```bash
gcloud projects describe <project> --format='value(projectNumber)'
```

### PostgreSQL role

Create the role before the first apply, because that apply tests the
connection as this role, and before you set `olap.cdc.publicationPrefix` in
the chart, because the schema Job grants to it:

```sql
CREATE ROLE datastream_user WITH LOGIN REPLICATION PASSWORD '<password>';
```

On Cloud SQL, a user created with `gcloud sql users create` or in the console
has no `REPLICATION`. Add it as `postgres`:

```sql
ALTER USER datastream_user WITH REPLICATION;
```

Use a role that does nothing else. Every `dbadmin migrate` revokes the role's
table-level `SELECT` in the schema and grants `SELECT` on the replicated
tables only. It then fails if the role can still read any other table,
whether directly, through a role it is a member of, or through a grant to
`PUBLIC`, with `role "<role>" has unexpected SELECT privilege on non-CDC
table "<table>"`.

### Network path and TLS

Datastream needs one of these routes to PostgreSQL:

- **A public address.** Leave `source_private_connection` and
  `source_ssh_tunnel` unset and allow Datastream's addresses for `location` on
  the database. After the first apply they are the `datastream_static_ips`
  output. That apply already tests the connection, so look them up first:

  ```bash
  gcloud services enable datastream.googleapis.com --project=<project>
  gcloud datastream locations fetch-static-ips <location> --project=<project>
  ```

- **A Datastream private connection** (VPC peering) that you create in
  `location`, passed as `source_private_connection`. `source_host` is then
  the database's private address.
- **A forward SSH tunnel** through a bastion, passed as `source_ssh_tunnel`
  and `source_ssh_private_key`. The bastion must allow SSH from the same
  Datastream addresses and hold the matching public key. `source_host` is
  then the database's address as the bastion sees it.

Whichever route you use, Datastream verifies the server certificate against
`source_ca_certificate`. For Cloud SQL, download the CA with:

```bash
gcloud sql instances describe <instance> --project=<project> \
  --format='value(serverCaCert.cert)' > server-ca.pem
```

### Replication slots

Each stream reads one logical replication slot, named like its publication.
Datastream doesn't create slots: a stream fails validation with
`POSTGRES_VALIDATE_REPLICATION_SLOT` until its slot exists. The module never
creates or drops a slot either.

Two rules decide when and how to create them:

- **After the publications.** `dbadmin migrate` refuses to create a
  publication whose slot already exists (`Review existing slot for
  publication before creating`).
- **As `source_user`.** Creating a slot needs `REPLICATION`, which the
  application's database user doesn't have. Cloud SQL's `postgres` user
  doesn't have it either.

Create them one of two ways:

- **With the Hermetiq chart,** set `olap.cdc.replicationSlots.enabled` and
  name the Secret that holds `source_user`'s password. The schema Job then
  runs `dbadmin ensure-cdc-slots` right after it creates the publications.
  [Apply order](#apply-order) step 3 has the values.
- **By hand,** connect as `source_user` and run:

  ```sql
  SELECT pg_create_logical_replication_slot('<publication_prefix>_core', 'pgoutput');
  SELECT pg_create_logical_replication_slot('<publication_prefix>_cache', 'pgoutput');
  ```

  `dbadmin ensure-cdc-slots --cdc-publication-prefix=<publication_prefix>`
  does the same, with `DB_USER` and `DB_PASSWORD` set to `source_user`'s
  credentials.

**A slot holds WAL from the moment it exists.** PostgreSQL keeps every WAL
segment a slot hasn't read, and nothing reads a slot until its stream runs.
Create the slots just before the apply that starts the streams, and don't
leave that apply for another day.

The same applies later. The chart's `olap.cdc.replicationSlots` creates any
missing slot on every chart upgrade, so a slot you dropped comes back, unread,
and PostgreSQL keeps WAL for it until the disk fills. Whenever you drop a
slot, turn `olap.cdc.replicationSlots` off in the same change.
[Operations](#operations) covers removing a stream completely.

PostgreSQL's `max_slot_wal_keep_size` limits the WAL an unread slot can hold.
It trades a full disk for a broken stream: PostgreSQL invalidates a slot that
passes the limit, and its stream can't continue from it.

**The cache stream isn't optional with the chart.** Before the chart's
partition maintenance drops old partitions it waits for both slots, so the
chart refuses `olap.cdc.cacheStream: false` while `partitionMaintenance` is
enabled. Keep `cache_stream_enabled = true`. Without the chart's partition
maintenance, `cache_stream_enabled = false` needs no cache slot
(`ensure-cdc-slots --cache-slot=false`).

## Usage

Call the module from your own root configuration. Configure the `google`
provider there with credentials that have the permissions listed under
[Before you apply](#before-you-apply); the module sets `project` and
`location` on every resource itself. The release tag is `hermetiq-v` followed
by the chart version.

```hcl
module "analytics" {
  source = "git::https://github.com/Hermetiq/hermetiq-k8s.git//iac/gcp-analytics?ref=hermetiq-v1.1.0"

  project            = "acme-analytics"
  project_number     = "123456789012"
  location           = "europe-west1"
  landing_dataset    = "hermetiq_landing"
  analytics_dataset  = "hermetiq_analytics"
  resource_prefix    = "hermetiq"
  publication_prefix = "hermetiq_analytics"
  owner_email        = "group:data-platform@acme.example"

  # PostgreSQL, here at a private address behind a Datastream private
  # connection you created.
  source_database           = "hermetiq"
  source_host               = "10.20.0.5"
  source_password           = var.datastream_password
  source_ca_certificate     = file("server-ca.pem")
  source_private_connection = "projects/acme-analytics/locations/europe-west1/privateConnections/hermetiq-pg"

  # The chart's Kubernetes service account, bound to a new reader account.
  # If the chart already sets gcpWorkloadIdentity, set
  # existing_service_accounts instead; see "Which Google account the API
  # reads as".
  reader_ksa = { namespace = "hermetiq", name = "bep-nats" }

  # Without a channel the refresh-failure alert notifies nobody.
  refresh_notification_channels = ["projects/acme-analytics/notificationChannels/1234567890"]

  # Keep the complete analytics table set (these are the defaults).
  tables               = null
  cache_stream_enabled = true

  # Stage switches. Leave all four out for the first apply, then add them as
  # "Apply order" says. This is the final state.
  streams_enabled    = true
  core_stream_state  = "RUNNING"
  cache_stream_state = "RUNNING"
  views_enabled      = true
}

# `tofu output` shows only the root configuration's outputs, so pass on the
# ones the chart needs.
output "bep_nats_env" {
  value = module.analytics.bep_nats_env
}

output "reader_service_account" {
  value = module.analytics.reader_service_account
}
```

`source_password`, `source_ca_certificate` and `source_ssh_private_key` are
marked sensitive, which keeps them out of plan output. OpenTofu still writes
them to the state, so keep the state in a backend with restricted access.

### Apply order

Bring the store up in stages. Each `tofu apply` checks its stage before the
next one starts, so a mistake shows up where it was made.

1. **Prepare PostgreSQL.** Turn on logical decoding, create the
   [role](#postgresql-role), and open the
   [network path](#network-path-and-tls).
2. **First apply**, with the stage switches at their defaults
   (`streams_enabled = false`). It enables the APIs and creates the datasets,
   the connection profiles and the reader account. Creating the source
   profile tests the connection to PostgreSQL as `source_user`, so a wrong
   password, a closed firewall or a CA mismatch fails here.
3. **Publications and slots.** With the Hermetiq chart this is one upgrade.
   Create the Secret with `source_user`'s password first, because the schema
   Job runs before anything else in the upgrade:

   ```bash
   kubectl -n hermetiq create secret generic postgres-datastream \
     --from-literal=password='<password>'
   ```

   ```yaml
   olap:
     cdc:
       publicationPrefix: hermetiq_analytics   # publication_prefix
       role: datastream_user                    # source_user
       replicationSlots:
         enabled: true
         password:
           existingSecret: postgres-datastream
   ```

   The schema Job creates the publications and grants, then the two slots.
   Check the result:

   ```bash
   kubectl -n hermetiq exec deploy/grpc-api -c api -- \
     /app/dbadmin verify --cdc-publication-prefix=hermetiq_analytics
   ```

   Without the chart, run `dbadmin migrate --cdc-publication-prefix
   <publication_prefix>` (add `--cdc-role <user>` for a role other than
   `datastream_user`), then create the slots
   [by hand](#replication-slots), in that order.

   Set `olap.cdc.publicationPrefix` in the chart even if you create the
   publications and slots yourself. It is also what makes the chart's
   partition maintenance wait for the streams before it drops old
   partitions, and the chart refuses `olap.bigquery.enabled` without it while
   partition maintenance runs. Until the streams are running in step 4, a
   `partition-maintenance` run that finds expired partitions fails without
   dropping them. That is the guard working, and the next run after the
   streams catch up drops them.
4. **Streams.** Set `streams_enabled = true`, `core_stream_state = "RUNNING"`
   and `cache_stream_state = "RUNNING"`, and apply. The module creates the
   landing tables, checks them against the contract and starts both streams,
   which begin the backfill.
5. **Wait for the backfill.** Until it finishes, the landing tables hold only
   part of your history. Both streams should report `RUNNING`, and every
   table's backfill `COMPLETED`:

   ```bash
   gcloud datastream streams describe <resource_prefix>-analytics-core \
     --location=<location> --project=<project> --format='value(state)'
   gcloud datastream objects list --stream=<resource_prefix>-analytics-core \
     --location=<location> --project=<project> \
     --format='table(displayName, backfillJob.state)'
   ```

   Repeat both for `<resource_prefix>-analytics-cache`. The Datastream
   console shows the same under each stream's Objects tab.
6. **Views.** Set `views_enabled = true` and apply. The module creates the
   views, the prepared tables, the refresh account, the two Scheduler jobs
   and the alert. The jobs run every 15 minutes. After the first runs, each
   of these queries returns one row with a recent `snapshot_at`:

   ```sql
   SELECT snapshot_at FROM `<project>.<analytics_dataset>.target_trend_rollups_v2`
   WHERE project IS NULL AND grouping_id = 7;

   SELECT snapshot_at FROM `<project>.<analytics_dataset>.test_fact_snapshots_v1`
   WHERE project_id IS NULL;
   ```

7. **Turn analytics on in the chart.** Copy the `bep_nats_env` output into
   `olap.bigquery` and keep the `olap.cdc` values from step 3. Set
   `gcpWorkloadIdentity` only if the chart doesn't set it yet; see
   [Which Google account the API reads as](#which-google-account-the-api-reads-as).

   ```bash
   tofu output bep_nats_env
   ```

   ```yaml
   olap:
     bigquery:
       enabled: true
       project: acme-analytics       # QUERY_OLAP_BQ_PROJECT
       dataset: hermetiq_analytics   # QUERY_OLAP_BQ_DATASET
       location: europe-west1        # QUERY_OLAP_BQ_LOCATION
       # Only if the output has them:
       # landingDataset: ...         # QUERY_OLAP_BQ_LANDING_DATASET
       # landingTablePrefix: ...     # QUERY_OLAP_BQ_LANDING_TABLE_PREFIX
     cdc:
       publicationPrefix: hermetiq_analytics   # unchanged from step 3
       replicationSlots:
         enabled: true
         password:
           existingSecret: postgres-datastream
   # Only on an install that doesn't set gcpWorkloadIdentity yet:
   gcpWorkloadIdentity:
     enabled: true
     serviceAccount: hermetiq-olap-reader@acme-analytics.iam.gserviceaccount.com   # reader_service_account
   ```

   After the upgrade, check that the Kubernetes service account carries the
   Google account:

   ```bash
   kubectl -n hermetiq get serviceaccount bep-nats \
     -o jsonpath='{.metadata.annotations.iam\.gke\.io/gcp-service-account}'
   ```

   Then open the dashboard's Targets page. It shows data, not a permission
   error.

### What to expect after turning it on

**Targets and Test Analytics** read the prepared tables. Each refresh job
ends by writing a marker row, the one the step 6 queries read, and the API
serves the page only while its marker is younger than 45 minutes. Without a
fresh marker the page reports analytics as unavailable. It doesn't show
zeros. That is the normal state for the first 15 minutes or so after step 6.

On a large install the first refreshes prepare history over several runs. A
project whose history isn't finished is held back on its own: the API reports
that project as unavailable and serves the others.

**Everything else** reads views over the landing tables, which trail
PostgreSQL by up to about 15 minutes, the streams' freshness target.

**When the store can't answer,** for example because the reader lost a
permission, the affected pages show an error. The API doesn't quietly switch
long ranges back to PostgreSQL. To serve everything from PostgreSQL again, set
`olap.bigquery.enabled: false` and upgrade; see
[Turning analytics off](#operations).

### What each apply checks

`tofu apply` checks its inputs against these rules before it changes
anything:

- views need streams, and need each enabled stream `RUNNING` or `PAUSED`;
- a `PAUSED` stream needs `allow_paused_slot_retention`;
- `tables` may only name contract tables;
- every contract input matches the contract's pattern;
- `source_private_connection` and `source_ssh_tunnel` aren't both set.

When streams are enabled, the module also:

1. runs one BigQuery DDL job per stream, which creates any missing landing
   tables;
2. waits for each job to finish, and fails if the job failed;
3. reads every landing table and compares it with the contract: columns and
   types, primary key, `DAY` partitioning with the `hermetiq_landing_layout`
   label, and clustering. Columns the contract doesn't list are allowed.

Any difference fails the apply before a stream starts, and the error names
every table and difference.

### Which Google account the API reads as

Every Hermetiq Pod runs as the chart's Kubernetes service account
(`serviceAccount.name`, default `bep-nats`). The chart's
`gcpWorkloadIdentity.serviceAccount` maps that one Kubernetes account to one
Google account through GKE Workload Identity, and the API reads BigQuery as
it. The Google account needs READER on the analytics dataset and
`roles/bigquery.jobUser` on `project`.

Pick the case that matches your install:

- **The chart already sets `gcpWorkloadIdentity`**, for example for progress
  logs, trace profiles or output files in Cloud Storage. Keep that account.
  Replacing it with a new reader would take the storage access away from
  every Hermetiq Pod. From the first apply, name the account as
  `existing_service_accounts.reader` and leave `reader_ksa` unset. The module
  grants it READER on the analytics dataset. Grant
  `roles/bigquery.jobUser` yourself, because the module doesn't change
  project IAM for an account it didn't create:

  ```bash
  gcloud projects add-iam-policy-binding <project> \
    --member="serviceAccount:<account>" --role=roles/bigquery.jobUser
  ```

- **The chart doesn't set `gcpWorkloadIdentity`.** Let the module create the
  reader, and set `reader_ksa` to the chart's Kubernetes service account. The
  module grants READER and `roles/bigquery.jobUser` and creates the Workload
  Identity binding. In step 7, set `gcpWorkloadIdentity.serviceAccount` to
  the `reader_service_account` output. If the GKE cluster is in a different
  project from the store, set `reader_ksa.workload_identity_project` to the
  cluster's project. If you leave `reader_ksa` unset, grant
  `roles/iam.workloadIdentityUser` on the reader to
  `serviceAccount:<cluster project>.svc.id.goog[<namespace>/<name>]`
  yourself.

If you manage the Kubernetes service account outside the chart
(`serviceAccount.create: false`), the chart can't annotate it. Add the
`iam.gke.io/gcp-service-account` annotation where the account is managed.

## Inputs

**Contract inputs.** Each is validated against the contract's pattern:
`project`, `location`, `landing_dataset`, `analytics_dataset`,
`source_database`, `source_schema` (default `public`), `resource_prefix` (at
most 16 characters) and `publication_prefix`. `location` must be a single
region such as `europe-west1`. Datastream and Cloud Scheduler have no
multi-region location, so `us` or `eu` is refused.

**Resource inputs:**

| Variable | Default | Meaning |
|---|---|---|
| `project_number` | required | Names the Datastream service agent, which gets WRITER on the landing dataset |
| `owner_email` | required | OWNER of both datasets. A plain email is a user; write a Google Group as `group:<email>` (also `user:` and `serviceAccount:`) |
| `analyst_emails` | `[]` | READER on the analytics dataset, written like `owner_email` |
| `source_host`, `source_port`, `source_user` | host required, `5432`, `datastream_user` | PostgreSQL connection |
| `source_password`, `source_ca_certificate` | required, sensitive | `source_user`'s password and the server CA, in PEM |
| `source_private_connection` | `null` | Your Datastream private connection, as `projects/<p>/locations/<l>/privateConnections/<id>` |
| `source_ssh_tunnel`, `source_ssh_private_key` | `null` | Bastion (`hostname`, `username`, `port` default 22) and its PEM key, for a forward SSH tunnel. Set both or neither |
| `reader_ksa` | `null` | Kubernetes service account (`namespace`, `name`, optional `workload_identity_project`) allowed to act as the reader account. It creates the IAM binding only; the Kubernetes account still needs the chart's `gcpWorkloadIdentity` annotation (Apply order, step 7) |
| `existing_service_accounts` | `null` | Existing `reader` and/or `refresh` accounts to use instead of creating them; see below |
| `enable_project_services` | `true` | Enable the BigQuery, Datastream, Cloud Scheduler, Logging, Monitoring and IAM APIs. They are never disabled on destroy |
| `refresh_notification_channels` | `[]` | Channels for the refresh-failure alert. Empty creates the alert with nobody to notify |
| `streams_enabled`, `views_enabled` | `false` | Stage switches; see Apply order |
| `cache_stream_enabled` | `true` | Carry the cache tables on their own stream. The chart needs it on |
| `core_stream_state`, `cache_stream_state` | `NOT_STARTED` | `NOT_STARTED`, `RUNNING` or `PAUSED` |
| `allow_paused_slot_retention` | `false` | Allow `PAUSED`. PostgreSQL keeps WAL for a paused stream |
| `tables` | `null` (all) | Provision only these contract tables, which reduces coverage |
| `landing_job_nonce` | `""` | Change it to run unchanged landing DDL again |
| `wait_for_landing_jobs` | `true` | Wait for each landing DDL job; needs `curl` |
| `wait_for_refresh_metrics` | `true` | Before creating the refresh-failure alert, wait until Cloud Monitoring knows its two new log-based metrics. Without the wait, the first apply with `views_enabled` can fail with 404 and need a second apply. Needs `curl` |
| `bundle_dir` | `null` (`../bundle`) | Where the contract bundle is |
| `refresh_log_bucket` | `null` | Keep refresh failure logs in their own bucket; see Alerting |

### Existing accounts, or IAM managed elsewhere

`existing_service_accounts` names accounts the module shouldn't create. Each
field is optional, and the module creates the account for a field you leave
out.

- **The chart already runs as a Google account**
  (`gcpWorkloadIdentity.serviceAccount`). Name it as `reader`. The module
  grants it READER on the analytics dataset instead of creating a new reader:

  ```hcl
  existing_service_accounts = {
    reader = "<account>@<project>.iam.gserviceaccount.com"
  }
  ```

  The account also needs `roles/bigquery.jobUser` on `project`, which you
  grant.
- **A separate team grants IAM.** Name both accounts, created and granted by
  that team. The refresh account must belong to `project`, because Cloud
  Scheduler only runs a job as a service account of the job's own project.
  The reader may live in another project.

  ```hcl
  existing_service_accounts = {
    reader  = "<reader>@<project>.iam.gserviceaccount.com"
    refresh = "<refresh>@<project>.iam.gserviceaccount.com"
  }
  ```

For each account you name, the module creates no service account and no
project IAM binding, and for the reader no Workload Identity binding. It
refuses `reader_ksa` together with an existing reader. It still adds the
accounts to the dataset ACLs it owns (READER on analytics for the reader;
WRITER on analytics and READER on landing for the refresh account, once
`views_enabled` is on) and runs the Scheduler jobs as the refresh account.
Whoever manages a named account grants:

- `roles/bigquery.jobUser` on the project;
- for the reader, `roles/iam.workloadIdentityUser` to the API's Kubernetes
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

`bep_nats_env` holds the API's settings, named as the environment variables
the chart sets from `olap.bigquery`:

- `QUERY_OLAP_PROVIDER=bigquery` and `QUERY_OLAP_MODE=on`, which
  `olap.bigquery.enabled` sets;
- `QUERY_OLAP_BQ_PROJECT`, `QUERY_OLAP_BQ_DATASET` and
  `QUERY_OLAP_BQ_LOCATION`;
- `QUERY_OLAP_BQ_LANDING_DATASET`, only when the landing dataset isn't the
  analytics dataset's name with `_analytics` replaced by `_landing`;
- `QUERY_OLAP_BQ_LANDING_TABLE_PREFIX`, only when `source_schema` isn't
  `public`.

## Alerting

The module creates two log-based metrics and one alert policy,
`<resource_prefix> analytics refresh failed`:

- `<resource_prefix>-analytics-refresh-failures` counts refresh jobs that ran
  and failed. Its source is the BigQuery data access audit log.
- `<resource_prefix>-analytics-refresh-submit-failures` counts Cloud Scheduler
  attempts that failed before BigQuery created a job, for example a 403 from
  `jobs.insert` after the refresh account lost a permission.

The policy notifies the channels in `refresh_notification_channels`. With the
default empty list it opens incidents that nobody is told about, so set at
least one channel.

Log-based metrics count entries as Cloud Logging receives them, so the alert
works even when your project's `_Default` sink is disabled or excludes these
logs. In that case, though, nobody can read the entries in Logs Explorer. Set
`refresh_log_bucket = {}` to route just these entries to a log bucket,
`<resource_prefix>-analytics-refresh`, kept for 30 days by default.

This alert sees only failures. A paused Scheduler job, a run that never
starts, or a refresh that succeeds without publishing its marker leaves no
failed job, so the alert can't catch them. Targets and Test Analytics simply
become unavailable 45 minutes after the last marker.

The API reports the markers themselves as metrics over OTLP:
`hermetiq_olap_publication_status{family, status}`, where `family` is
`target_trends` or `test_facts` and `status` is `fresh`, `stale`, `missing`,
`invalid` or `error`, and `hermetiq_olap_publication_age_seconds`. The module
doesn't alert on them, because they live in your metrics stack, not in Cloud
Monitoring. To get alerts:

- **With VictoriaMetrics**, set the chart's `olap.bigquery.alerts.enabled`. It
  renders a VMRule with three alerts: a marker not fresh for 15 minutes
  (critical); a marker missing for an hour with none stale in the last seven
  days, as on a new install (warning); and the metric not reported for 30
  minutes (warning).
- **With another Prometheus-compatible stack**, copy the rules from the chart's
  `templates/vmrule-olap-publication.yaml` into your own alerting.

## Operations

- **Turning analytics off.** Set the chart's `olap.bigquery.enabled: false`
  and upgrade. The API reads PostgreSQL again, with PostgreSQL's retention as
  the limit on history. The store is untouched and the streams keep running,
  so leave `olap.cdc` as it is and you can turn analytics back on later.
- **Removing the store.** Work from the reader back to the source, so nothing
  waits on a piece that is already gone:
  1. Turn analytics off in the chart, as above.
  2. Remove the streams. They have `prevent_destroy`, as described under
     Destroying.
  3. Drop both replication slots as `source_user`:
     `SELECT pg_drop_replication_slot('<publication_prefix>_core');` and the
     same for `_cache`.
  4. In the same change as step 3, remove `olap.cdc` from the chart values
     and upgrade. While `olap.cdc.replicationSlots` is on, the next upgrade
     creates the slots again. While `olap.cdc.publicationPrefix` is set,
     partition maintenance waits for slots that no longer exist and stops
     dropping old partitions.
  5. Optionally drop the two publications and the role.
- **Upgrading the contract.** Upgrade Hermetiq first, then apply the module
  from the new release. The chart upgrade runs `dbadmin migrate`, which adds
  new source columns and tables to the publications, and a stream that names
  a column its publication doesn't have fails. A minor contract version only
  adds: `tofu apply` updates views and Scheduler jobs in place, and runs a
  new DDL job if the landing tables changed. The module refuses a bundle
  whose major `contract_version` isn't 2. The `olap_contract_version` output
  shows what is applied. Contract 2.1.0 needs Hermetiq 1.1.0 or later.
- **Upgrading from contract 1.1.0 (Hermetiq 1.0.4) to 2.1.0.** A major
  version replaces objects, so follow these steps in order:
  1. Upgrade Hermetiq to 1.1.0. Its `dbadmin migrate` adds the new
     `test_tags` table to the core publication. Until step 2 finishes and the
     first refresh publishes, Targets reports BigQuery analytics as
     unavailable and Test Analytics can't filter by tag, so apply the module
     soon after the upgrade.
  2. Apply the module from `hermetiq-v1.1.0`. The apply:
     - runs a new core landing DDL job that creates the `test_tags` landing
       table, and adds the table to the core stream, which backfills it;
     - adds the `test_tags` view, and a `tags` column to
       `test_summary_facts_v1` and `test_attempt_facts_v1` in place;
     - creates `target_trend_rollups_v2`, `target_trend_refresh_state_v2`
       and the `<resource_prefix>-target-trends-refresh-v2` Scheduler job,
       and deletes the `<resource_prefix>-target-trends-refresh` job;
     - creates `target_facts_v1`, `target_fact_snapshots_v1`,
       `target_fact_refresh_state_v1` and the
       `<resource_prefix>-target-facts-refresh` Scheduler job, which serve
       filtered target trends;
     - removes `target_trend_rollups_v1` and `target_trend_refresh_state_v1`
       from the OpenTofu state without deleting them. The plan lists them
       under "forget".
  3. Wait for the new families to publish. Each query returns one row with
     a recent `snapshot_at` once its family has; the refreshes prepare
     history over several runs:

     ```sql
     SELECT snapshot_at FROM `<project>.<analytics_dataset>.target_trend_rollups_v2`
     WHERE project IS NULL AND grouping_id = 7;

     SELECT snapshot_at FROM `<project>.<analytics_dataset>.target_fact_snapshots_v1`
     WHERE project_id IS NULL;
     ```

  4. Delete the two retired tables. They hold only derived data:

     ```bash
     bq rm -f -t <project>:<analytics_dataset>.target_trend_rollups_v1
     bq rm -f -t <project>:<analytics_dataset>.target_trend_refresh_state_v1
     ```
- **Pausing a stream.** Set its state to `PAUSED` with
  `allow_paused_slot_retention = true`. PostgreSQL retains WAL while the
  stream is paused, and the chart's partition maintenance stops dropping old
  partitions, so keep the window short.
- **Removing one stream, or turning `cache_stream_enabled` off.** The chart
  doesn't support a store without the cache stream; see
  [Replication slots](#replication-slots). Elsewhere, remove the stream as
  under Destroying and drop its replication slot (named in the
  `*_replication_slot` output) in the same change, or PostgreSQL keeps
  retaining WAL. Turning the cache stream back on needs its slot created
  again first.
- **Destroying.** Datasets, connection profiles and streams have
  `prevent_destroy`, and the prepared tables have `deletion_protection`. A
  plan that would destroy one fails. To go ahead, remove the protection in a
  local copy of the module, or take the resource out of the state with
  `tofu state rm` and delete it in Google Cloud. Datasets are never deleted
  with their contents.
- **Dataset ACLs** are authoritative: a grant added outside the module
  disappears on the next apply that touches the dataset. Add analysts with
  `analyst_emails`.
- **Rotating the server CA.** Datastream doesn't return the CA, so the module
  ignores changes to the source profile's TLS settings. Update the profile in
  the Datastream console or API to trust both the old and new CA, then set
  `source_ca_certificate` to the same bundle.
- **Rotating the password.** Rotate by switching to a second role, so the
  streams never hold a password that has stopped working:
  1. Create the second [role](#postgresql-role).
  2. Give it the same grants. With the chart, set `olap.cdc.role` to it,
     point `olap.cdc.replicationSlots.password.existingSecret` at its
     password, and upgrade. By hand, run `dbadmin migrate
     --cdc-publication-prefix <prefix> --cdc-role <user>`.
  3. Switch `source_user` and `source_password` and apply.
  4. Once the streams are `RUNNING` and landing data is fresh, drop the old
     role.
- **Re-running landing DDL.** A job ID hashes the DDL, so a new bundle runs
  new jobs. To run unchanged DDL again, for example after its job aged out of
  BigQuery's six-month job history, change `landing_job_nonce`. A failed job
  fails the apply with BigQuery's error. A wait that times out after 10 minutes
  fails it too, and the next apply waits again.
- **Landing tables in an older layout.** If the landing check reports a table
  in an older layout, pause the streams and run
  `dbadmin olap-landing-layout --migrate`.
- **Recovering a lost prepared table.** Each prepared family is one recovery
  unit: its fact tables together with their snapshot and marker rows.
  - Test facts: `test_summary_facts_v1`, `test_attempt_facts_v1` and
    `test_fact_snapshots_v1` (refresh job `<resource_prefix>-test-facts-refresh`).
  - Target trends: `target_trend_rollups_v2`, whose `grouping_id = 3` rows are
    hour headers and whose `grouping_id = 7` row is the marker (refresh job
    `<resource_prefix>-target-trends-refresh-v2`).
  - Target facts: `target_facts_v1` and `target_fact_snapshots_v1`, whose
    `project_id IS NULL` row is the marker (refresh job
    `<resource_prefix>-target-facts-refresh`).

  To repair a lost, corrupted or recreated table:
  1. Pause that family's Scheduler job and wait for any submitted job to
     finish.
  2. Reset every table in the family: fact rows and all header and marker
     rows. Never keep old hour headers after recreating a single fact table;
     they would tell the refresh those hours are already prepared.
  3. Resume the job. The refresh then prepares history over several runs,
     and Hermetiq reports the family unavailable until its marker publishes.

  The `*_refresh_state_*` tables hold only a lock that keeps two refreshes
  from running at once, and can stay.

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| The first apply fails creating the source connection profile | Datastream can't reach or log in to PostgreSQL | Check the role and password, the allowlist or private connection, and that `source_ca_certificate` signed the server certificate; see [Network path and TLS](#network-path-and-tls) |
| The first apply fails on the landing dataset's access | The Datastream service agent doesn't exist yet | Create it with the `gcloud beta services identity create` command under [Before you apply](#before-you-apply), then apply again |
| The chart's schema Job fails with `role "datastream_user" does not exist` | `olap.cdc.publicationPrefix` was set before the role was created | Create the [role](#postgresql-role) and upgrade again |
| The schema Job fails with `has unexpected SELECT privilege on non-CDC table` | The role can read tables that aren't replicated | Use a dedicated role, and revoke the extra grant or role membership |
| The schema Job fails with `Review existing slot for publication before creating` | A slot was created before its publication | Drop the slot, upgrade, then create the slot again |
| The schema Job fails with `lacks REPLICATION` | `olap.cdc.role` has no `REPLICATION` attribute | `ALTER USER <role> WITH REPLICATION` |
| A stream fails with `POSTGRES_VALIDATE_REPLICATION_SLOT` | Its replication slot doesn't exist | Create the [slot](#replication-slots) and apply again |
| An apply fails with `landing tables don't match the OLAP contract` | A landing table was created or changed outside the module, or is in an older layout | The error lists each difference; see Landing tables in an older layout |
| The first apply with `views_enabled` fails with 404 `Cannot find metric(s)` | Cloud Monitoring doesn't know the new log-based metrics yet (`wait_for_refresh_metrics = false`, or the wait timed out) | Apply again |
| The `partition-maintenance` CronJob fails with `not caught up` or `has no replication slot` | A stream is paused, stalled or not started, or its slot was dropped | Get the stream `RUNNING`. If the store is gone, remove `olap.cdc`; see Removing the store |
| PostgreSQL disk usage climbs after a slot was created | Nothing is reading the slot | Start its stream, or drop the slot and turn `olap.cdc.replicationSlots` off |
| Targets or Test Analytics report analytics as unavailable | The family's marker is missing or older than 45 minutes | Check the Scheduler jobs and the refresh-failure alert; on a new install, wait for the first refresh |
| The dashboard shows a BigQuery permission error | The reader lacks READER or `roles/bigquery.jobUser`, or the Kubernetes service account has no Workload Identity annotation or binding | [Which Google account the API reads as](#which-google-account-the-api-reads-as) |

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
