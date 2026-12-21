# Licensing

This guide covers the licensing details that most installs never need: what
happens without a license, how long an install keeps serving when its license
can't be verified, air-gapped licenses, what the license is bound to, and how
to move it. The chart README covers the common settings:
[the agreement and contact email](../charts/hermetiq/README.md#agreement-and-contact-email),
[trial licenses](../charts/hermetiq/README.md#trial-licenses),
[paid license keys](../charts/hermetiq/README.md#paid-license-keys), and
[checking the license status](../charts/hermetiq/README.md#status-and-expiry).

## Installs without a license

An install with no license key and `license.trial.enabled: false` does not
start. With no key and no trial on the way, there is nothing to wait for, so
the `grpc-api` and `bep-nats-pub` containers exit at startup and their Pods
crash-loop. `kubectl logs` on either shows the reason, which starts with
`Hermetiq has no license`. Subscribers and the dashboard keep running, and no
data is deleted.

An install that requests a trial keeps serving for 24 hours while the trial is
issued. If issuance keeps failing, for example because egress to
`license.saasUrl` is blocked, the install stops when the 24 hours end. They
count from the first issuance attempt, which the application records in the
`hermetiq-license-state` Secret, so restarts and upgrades do not reset them.

During the window, the license status is `unlicensed`, and the dashboard shows
an information banner with the time the API stops serving. When the window
ends:

- The `grpc-api` and `bep-nats-pub` Pods keep running but report not ready
  on the `license` readiness check, so their Services have no endpoints.
- Bazel's build event uploads fail, and the dashboard's API requests fail.
  With chart 1.x, the dashboard calls the API through its own origin, so the
  browser sees gateway errors such as HTTP 502. The dashboard then gives the
  last deadline it saw and says the current license status is unavailable,
  or, if it never saw the license status, that the API is not responding.
- Subscribers and the dashboard keep running, and no data is deleted.

`kubectl port-forward` to the `grpc-api` Deployment still reaches the status
endpoint; see
[Status and expiry](../charts/hermetiq/README.md#status-and-expiry). Its
message reads `Hermetiq has been unable to obtain any license since <date>`.

To recover, do either of these:

- Create the `hermetiq-license` Secret described under
  [Paid license keys](../charts/hermetiq/README.md#paid-license-keys). The
  Pods load the key without a values change or a rollout, and become ready
  once it is verified.
- Set `license.trial.enabled: true` and run `helm upgrade`, which issues the
  trial on the next start.

Ingest and API access resume where they left off.

Hermetiq keeps its license state in Kubernetes, so its images run only there.
An image started outside Kubernetes, for example with `docker run`, exits at
startup.

### How long an install keeps serving

When the application can't confirm a license, it keeps serving for a while
before the Pods go unready:

| Situation | Keeps serving for | Counted from |
|---|---|---|
| No key, and the trial off | Does not start | Not applicable |
| No key, while the trial is being issued | 24 hours | The first issuance attempt |
| A key that has never been verified, while the licensing service is unreachable | 24 hours | The first failed verification |
| A verified license, while the licensing service is unreachable | 7 days for a trial, 30 days for a paid license | The last successful verification |
| An expired trial | 14 days | The expiry date |
| An expired paid license | 30 days | The expiry date |
| A key the licensing service rejects, or that does not cover this installation | 14 days for a trial, 30 days for a paid license | The first rejection |

## Air-gapped licenses

Set `license.airGapped: true` and `license.trial.enabled: false`, and name
the license Secret in `license.key.existingSecret`. That Secret must carry
both the license key and a checked-out license file, under the data keys
`license.key` and `license.lic` by default (`license.key.existingSecretKey`
and `license.licenseFileSecretKey`). Trials are online-only, so the chart
refuses to render with trials enabled. No network calls are made in this
mode.

Renew by replacing the Secret with a freshly checked-out license file. The
Pods reload it within about a minute, without a restart.

## License identity and state

The API and publisher mount a Secret named `hermetiq-license` (or
`license.key.existingSecret`) whenever it exists, even when the values set no
key. A Secret left over from another installation, or copied from one, turns
a trial install into a paid or air-gapped one, which fails if that license
belongs elsewhere. Rename or delete it before installing with a trial.

Trial and paid licenses are identified by a hash of the release Namespace's
UID. The chart's runtime RBAC therefore always grants the `bep-nats`
ServiceAccount `get` on that one Namespace object, in either `rbac.mode`. The
default `rbac.mode: namespace` creates no ClusterRole or ClusterRoleBinding
for it.

`rbac.rules.licenseState` (default `true`) adds a namespaced Role for the
`hermetiq-license-state` Secret, where the application keeps the auto-issued
trial key and the signed validation cache used for offline grace. The Role
can read and update only that Secret. It also grants `create` on Secrets,
which Kubernetes RBAC cannot restrict by name. With the rule disabled, trials
do not persist across Pod restarts and the offline validation cache is lost.

Both grants are used from inside the API and publisher Pods, so those Pods
need a mounted ServiceAccount token. They inherit
`serviceAccount.automountServiceAccountToken: true` by default; read
[ServiceAccount tokens and RBAC](../charts/hermetiq/README.md#serviceaccount-tokens-and-rbac)
before turning that off.

### Moving a license to a new namespace or cluster

The license identity changes whenever the release Namespace is deleted and
created again, because the new Namespace gets a new UID. That includes a
GitOps prune of the Namespace, a cluster rebuild, a move to another cluster,
and a restore from a backup that creates the Namespace again. `helm upgrade`,
uninstalling and reinstalling into the same Namespace, replacing Pods or
nodes, and restoring PostgreSQL keep the identity. Exclude the release
Namespace from GitOps pruning.

The application logs the first 12 characters of the identity at startup, as
`license: fingerprint <prefix> (source=self-namespace-uid)`. To compute it for
a Namespace before installing there:

```bash
printf %s "$(kubectl get namespace <namespace> -o jsonpath='{.metadata.uid}')" \
  | sha256sum | cut -c1-12
```

A license serves one installation at a time. To move a paid license:

1. Create the key Secret in the new Namespace. For a license issued
   directly, create the same `hermetiq-license` Secret as in the old one. A
   license that started as a trial keeps its key in `hermetiq-license-state`,
   and a new Namespace starts without it, so copy the key out:

   ```bash
   (umask 077 && kubectl -n <old-namespace> get secret hermetiq-license-state \
     -o jsonpath='{.data.license\.key}' | base64 -d > license.key)
   kubectl -n <new-namespace> create secret generic hermetiq-license \
     --from-file=license.key=license.key
   ```

   The `umask 077` subshell makes `license.key` readable by you alone. Delete
   it afterwards. If the old Namespace no longer exists, ask
   support@hermetiq.com for the key.
2. Stop the old install, or scale its `grpc-api` and `bep-nats-pub`
   Deployments to zero. An old install that is still running when support
   releases it can take the license back at its next validation.
3. Install into the new Namespace with the key Secret. While the old
   installation still holds the license, the licensing service refuses the
   new one: the license status is `invalid`, the dashboard shows an error
   banner with a cutoff date, and the install keeps serving for 30 days.
4. Contact support@hermetiq.com with the license's contact email, the old and
   new Namespace names and their fingerprint prefixes, and when the old
   install was stopped, and ask for the old installation to be released. You
   don't need to send the key.
5. After support releases it, the new install takes the license at its next
   scheduled validation, within about 4 hours, without a restart. Restarting
   the Pods does not make it sooner.

A trial is moved the same way after support converts it to a paid license.
Don't copy the `hermetiq-license-state` Secret into another Namespace: its
validation cache is bound to the old Namespace and is rejected there.

Air-gapped license files are verified offline and are not bound to a
Namespace. Copy the license Secret, with its key and license file, to the new
Namespace.
