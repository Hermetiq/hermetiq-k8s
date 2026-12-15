# Configuring a Google Workspace administrator roster

The optional Helm administrator roster grants installation administration to
an explicit list of verified identities. Google Workspace remains the login
provider. Hermetiq uses its existing SCIM API and an issuer-qualified SCIM
group grant to determine who is an administrator, so the roster needs no
custom group claim in a Google token and no backend application change.

This support ships in Hermetiq chart 1.0.3 and later, including 1.0.4. An
installation already on 1.0.4 only needs to adopt the values and provisioning
Secret below; no additional application feature is required.

The feature is disabled by default. Ordinary installation and UI project
configuration do not require it. This guide describes the values change to
review before enabling it; it does not change the existing OIDC login setup.

## Match the identity the API actually verifies

For each intended administrator, use the stable subject from the token that
Hermetiq verifies, with the exact issuer and internal user ID prefix from the
corresponding JWT trust configuration. Quote the subject in YAML so a long
numeric identifier remains a string. Do not substitute an email address or
the name of a Google Workspace group.

A deployment using Google OIDC and one using an IAP-issued credential may
have different verified issuers and identity mappings. Confirm the configured
token path before using the example below. Do not change a working issuer or
prefix merely to match the example: existing Hermetiq identities depend on
that mapping. Dashboard domain/email admission still controls who may sign
in; it does not grant installation administration, and `app.adminEmails` does
not grant it either.

## Values change

This example assumes the API already verifies issuer
`https://accounts.google.com`, uses `sub` as the stable identity claim and
adds no internal user ID prefix. The quoted subjects are illustrative. Merge
the following into the customer's complete values file after replacing them
and confirming that identity mapping:

```yaml
bootstrap:
  administratorRoster:
    enabled: true
    groupId: hermetiq-helm-admin
    subjects:
      - "109876543210987654321"
      - "101234567890123456789"
    timeoutSeconds: 240

api:
  scim:
    enabled: true
    issuer: https://accounts.google.com
    userIdPrefix: ""
    existingSecret: hermetiq-scim
    existingSecretKey: token
    groups:
      - id: hermetiq-helm-admin
        displayName: Helm administrators

authorization:
  administratorGroups:
    - issuer: https://accounts.google.com
      group: hermetiq-helm-admin
      source: scim
```

Preserve any existing `api.scim.groups` and explicit administrator grants in
these lists. Supplying `authorization.administratorGroups` replaces the
chart's default JWT administrator-group trust; retain a matching explicit
JWT grant if that path should remain available. The SCIM issuer is an exact
match, including any trailing slash. Reserve `hermetiq-helm-admin` for the
Helm roster rather than an external directory sync.

Create the `hermetiq-scim` Secret separately with a `token` key containing a
random provisioning credential of 32–4096 non-whitespace bytes. The API and
roster Job mount it; the value stays out of Helm values and policy JSON.
If SCIM is already enabled, use its existing token Secret and identity
mapping. Token rotation follows the chart's existing `api.scim.rolloutVersion`
procedure.

## Replacing an administrator-sync CronJob

Use a new, dedicated roster group when moving from an existing SCIM sync so
the two writers cannot replace each other's members:

1. Record the intended administrators' stable subjects and the issuer and
   prefix currently used by the API. Keep the existing administrator-group
   grant during the handoff.
2. Add the values above to the complete release values, preserving existing
   SCIM groups and administrator grants. Reuse the current SCIM token Secret
   and identity mapping if SCIM is already enabled.
3. Apply a Helm upgrade with those complete values and an adequate timeout.
   The hook runs even when the chart version stays at 1.0.4. Verify that
   `<release>-admin-roster` completes successfully and that its logs report
   the desired membership count.
4. Verify administration using a listed account through the normal Google
   login, and verify an unlisted account without another administrator grant
   is denied. To establish which grant is effective, remove the old grant in
   a separate reviewed values change after the hook has succeeded, and repeat
   the access checks.
5. Retire the old CronJob once the new roster is confirmed. If the CronJob
   also provisions other groups, remove
   only its administrator-group management.

Do not point both the CronJob and the Helm roster at the same group. Existing
group memberships remain in the database when a CronJob is removed; removing
an obsolete administrator-policy grant is what stops trusting that group.

## What the change does

| Part of the change | Effect |
|---|---|
| `api.scim` | Enables the existing SCIM endpoint for the verified issuer and allowlists the dedicated group |
| `authorization.administratorGroups` | Trusts that exact issuer/group pair as installation administrators, using `source: scim` |
| `bootstrap.administratorRoster.subjects` | Declares the exact desired members of that group |
| Helm hook Job | Runs after install, upgrade or rollback, waits for the full API rollout, ensures users exist, then replaces group membership |
| Hook credentials and RBAC | Mounts the existing SCIM token; Kubernetes API access is limited to reading the named API Deployment |

The Job is named `<release>-admin-roster` and uses the chart's digest-pinned
Python runtime. It calls the in-cluster API Service at
`http://grpc-api.<namespace>.svc/api/v1/scim/v2`; there is no external endpoint
override. With chart NetworkPolicies
enabled, a dedicated rule permits the same release's roster Pod to reach API
port 8008. Custom egress controls must also allow DNS, the Kubernetes API and
that internal Service.

The 240-second roster timeout covers waiting for the full API rollout and
reconciliation together; the Job's hard deadline adds 30 seconds. Choose a
Helm timeout that accommodates the rollout and roster work. There is no
CronJob or ongoing directory synchronization, and no new JWT claims or
backend endpoints are introduced.

Existing user records are left unchanged. An inactive desired user causes a
failure, allowing their suspension to remain in force. A missing subject is
created through SCIM; the existing API can reprovision a previously deleted
user with that same issuer and subject. Review that case as an intentional
provisioning decision before adding such a subject to the roster.

Removing a subject removes only this administrator-group membership. The
user remains provisioned and keeps access granted independently, including
any other administrator group. To clear the roster, apply `subjects: []`
while enabled. To disable management, first complete that clearing upgrade,
then set `enabled: false`; disabling alone does not clear memberships.

A rollback to a revision with this feature enabled reapplies that revision's
roster. A rollback to an older chart or disabled revision does not undo the
membership already stored in the database.

## Review and verify

Render the chart with the complete proposed values and compare it with the
existing release. Confirm that the dedicated group has the intended issuer,
quoted subjects and `source: scim`, and that unrelated grants remain present.
The provisioning token must appear only as a Secret reference. The hook's
Kubernetes role should grant only `get` on the named API Deployment.

After a test rollout, inspect the hook result, verify a listed user
can administer the installation, and verify an unlisted user without another
administrator grant cannot. Removing a test subject and upgrading should
remove only the dedicated group's membership. These checks distinguish the
roster grant from independent access the user may already have.

For release `hmq` in namespace `hermetiq`, the hook logs are available with
`kubectl -n hermetiq logs job/hmq-admin-roster`. The completed Job remains until
the next hook run.

See the chart's [administrator roster reference](../charts/hermetiq/README.md#optional-helm-managed-administrator-roster)
and [SCIM provisioning reference](../charts/hermetiq/README.md#optional-scim-provisioning)
for the complete configuration and token-rotation behavior.
