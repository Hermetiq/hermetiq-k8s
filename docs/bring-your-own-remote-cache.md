# Bring your own remote cache

Keep your remote cache and any remote executor you already use. Bazel sends
build events to Hermetiq and continues to upload files to your cache.
In **Project Settings**, give Hermetiq read access to the cache's
content-addressable storage (CAS) to retrieve **test logs, JSON trace
profiles and compact execution logs**.

Build events alone give you builds, targets and test results. To read the
files, Hermetiq needs a gRPC cache that serves them over ByteStream. Bazel
must report their `bytestream://` URIs in the build events.

## 1. Install Hermetiq

Start with [Prepare custom values](../README.md#prepare-custom-values).
Follow the [Hermetiq prerequisites](../charts/hermetiq/README.md#install-prerequisites),
including PostgreSQL, NATS JetStream and a Redis-compatible cache for
Hermetiq's own data. Skip KEDA, the BB Worker Operator, the Buildbarn chart
and the worker pools.

When [configuring your values](../charts/hermetiq/README.md#configure-your-values-file),
set Quickstart's remote cache URL to the one Bazel uses. Merge these keys
into your `hermetiq-values.yaml`. The example turns off Buildbarn metrics tools.

```yaml
dashboard:
  remoteCacheUrl: grpcs://cache.example.com:443
victoriaMetrics:
  metricsEnabled: false
```

Bind Bazel's **remote instance name** to the project in the
[access policy](../charts/hermetiq/README.md#project-access-policy) if either
of these applies. Otherwise Hermetiq refuses to open test logs from the cache.

- The instance name is empty.
- Hermetiq will read the cache at an address that contains `cluster.local`,
  and the instance name isn't the project ID.

```yaml
authorization:
  instanceBindings:
    - namespace: hermetiq
      instancePrefix: ""  # Bazel's --remote_instance_name, such as "team"
      projectId: "0"
```

Replace the project ID if yours differs. `namespace` is the project's managed
namespace, which may not be where the cache runs: use
`bootstrap.projectNamespace` if you set it, otherwise the namespace you install
Hermetiq in. Keep any existing bindings.

**If you use Buildbarn**, set `bootstrap.projectNamespace` on first install
when Buildbarn runs in another Kubernetes namespace. Set
`bootstrap.namespaceBrowserUrl` and `bootstrap.namespaceDashboardUrl` for
custom Browser and Grafana links. Leave `publisher.trustedCalCidrs` empty
unless workers send
[completed actions](../charts/hermetiq/README.md#completed-action-logger-trust)
to Hermetiq. [Buildbarn metrics](../charts/hermetiq/README.md#metrics-backed-infrastructure-tools)
are optional.

[Install Hermetiq](../charts/hermetiq/README.md#install) through
[Verify the installation](../charts/hermetiq/README.md#verify-the-installation),
then return here before the worker operator steps.

## 2. Give Hermetiq read access to the cache

`dashboard.remoteCacheUrl` alone does not connect Hermetiq to the cache.
In your project, open **Project Settings → Buildbarn → CAS Client Configuration**.
Use this tab for any compatible cache.

| Setting | What to enter |
| --- | --- |
| **Address** | The gRPC endpoint reachable from Hermetiq's API and subscriber pods, for example `cache-read.example.com:443`. |
| **Instance Name** | Match Bazel's `--remote_instance_name`, including an empty value. If the address contains `cluster.local`, saving replaces this with the project ID. That is expected: the binding from step 1 covers Bazel's instance name. |
| **Supports Bytestream** | Select this if the same endpoint serves ByteStream. Otherwise configure **Bytestream Client Configuration** with the separate endpoint and the same instance name. |
| **Bytestream URI Host Aliases** | On the client serving ByteStream, add the host Bazel reports if it differs from the read address. For `bytestream://cache.example.com:443/team/blobs/…`, enter `cache.example.com:443`. |

Configure TLS and any credentials the cache requires for reads. Hermetiq
connects from the cluster independently of Bazel's credential helper.
Click **Test** for each client, then **Save Settings**.

Only the `hermetiq` namespace gets a default CAS client and host alias on
first bootstrap. A saved project client overrides the one inherited from
**Admin → Managed Namespaces**. If Helm manages the settings, update the
[declared project settings](../charts/hermetiq/README.md#declared-project-settings).

## 3. Send build events to Hermetiq

Keep your existing `--remote_cache`, `--remote_executor`, `--remote_instance_name`
and cache credentials. Install the [credential helper](bazel-client-settings.md#credential-helpers)
from the project's Quickstart at `tools/hermetiq-credential-helper` in your
workspace. Copy just the build event flags and the helper entry for the
build event host into your `.bazelrc`. This example uses Hermetiq project
`0` on `example.com`.

```bazelrc
build:hermetiq --bes_instance_name=0
build:hermetiq --bes_backend=grpcs://bep.example.com
build:hermetiq --bes_results_url=https://dashboard.example.com/build/
build:hermetiq --bes_upload_mode=wait_for_upload_complete
build:hermetiq --credential_helper=bep.example.com=%workspace%/tools/hermetiq-credential-helper
```

`--bes_instance_name` selects the Hermetiq project. It can differ from
the cache instance. Give the uploading identity
[Builder access](../charts/hermetiq/README.md#project-access-policy) to that project.

## 4. Verify a new invocation

Run a test from your workspace that produces a log. Keep your usual cache
and execution flags. The compact execution log check requires Bazel 7.4 or
later and Hermetiq 1.3.0 or later.

```bash
bazel test --config=hermetiq \
  --execution_log_compact_file=/tmp/execution_log.binpb.zst \
  //path/to:your_test
```

Check that Bazel used your usual remote cache or executor. Follow the results
link and confirm the invocation appears in the intended Hermetiq project.
After the build finishes, check each file.

| File | Expected result in Hermetiq |
| --- | --- |
| Test log | Expand the test result and read the log output. |
| JSON trace profile (`command.profile.gz`) | The invocation shows timing data from the profile. |
| Compact execution log | The **Cache** tab shows hits or misses for cacheable actions. Check [Execution Log Analysis](../charts/hermetiq/README.md#cache-event-analytics) under **Project Settings → Ingestion** if it is empty. |

If a file is missing, check [what Bazel uploaded](bazel-client-settings.md#features-and-what-they-need).
Hermetiq cannot read a `file://` path on the build machine. For a
`bytestream://` URI, check the host against step 2 and the instance name
against steps 1 and 2, and confirm the file is still in the cache.
