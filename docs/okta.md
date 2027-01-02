# Okta

This guide connects a Hermetiq installation to Okta. People sign in to the
dashboard, Grafana and Buildbarn Browser with their Okta account, and Bazel
gets tokens for the build event and Buildbarn endpoints from a credential
helper they sign in to once per machine.

The example values are
[`custom-values/hermetiq-values-okta.yaml`](../custom-values/hermetiq-values-okta.yaml)
and
[`custom-values/buildbarn-values-okta.yaml`](../custom-values/buildbarn-values-okta.yaml),
and the credential helper is
[`custom-values/okta-credential-helper.py`](../custom-values/okta-credential-helper.py).
Layer the values files on top of your usual ones.

## Contents

- [Before you start](#before-you-start)
- [How the pieces fit](#how-the-pieces-fit)
- [Create the groups](#create-the-groups)
- [Create the applications](#create-the-applications)
- [Set the sign-in policy](#set-the-sign-in-policy)
- [Configure the charts](#configure-the-charts)
- [Developers](#developers)
- [What this setup does not cover](#what-this-setup-does-not-cover)
- [Troubleshooting](#troubleshooting)

## Before you start

You need an Okta administrator who can create groups, applications and
authentication policies. Every value in this guide comes from Okta's **org
authorization server**, which every Okta org has: its issuer is
`https://<org>.okta.com` (the admin console is `https://<org>-admin.okta.com`;
leave out `-admin`) and it publishes its signing keys at
`https://<org>.okta.com/oauth2/v1/keys`. No Okta add-on is needed.

To manage the Okta objects as code, the Okta provider for Terraform or Pulumi
creates everything below.

## How the pieces fit

| Client | Okta application | Token it sends | Checked by |
|---|---|---|---|
| A browser on the dashboard, Grafana or Buildbarn Browser | Web application | oauth2-proxy signs the person in; the API receives their ID token | oauth2-proxy, then the API (`api.jwt`) |
| Bazel, through the credential helper | Native application | The ID token, audience the native application's client ID | The publisher (`publisher.jwks`) and the Buildbarn frontend (`frontend.jwks`) |

Both applications put the person's Okta groups in a `groups` claim, and
Hermetiq turns group names into roles: an installation administrator group,
and Builder on a project for the builders group.

## Create the groups

Create two groups (Directory > Groups > Add group), for example
`hermetiq-admins` and `hermetiq-builders`, and add people to them.

Pick names that share a prefix. The applications' groups claim filters on it,
so tokens carry only Hermetiq's groups.

## Create the applications

Both under Applications > Applications > Create App Integration > OIDC -
OpenID Connect.

**The web application** (type Web Application):

- Grant types: Authorization Code and Refresh Token.
- Sign-in redirect URIs: `https://dashboard.<domain>/oauth2/callback`,
  `https://grafana.<domain>/oauth2/callback` and
  `https://browser.<domain>/oauth2/callback`.
- Sign-out redirect URI: `https://dashboard.<domain>`.
- Client authentication: Client secret.
- Assignments: limit access to the two groups.
- On the Sign On tab, under OpenID Connect ID Token, set the groups claim:
  type Filter, name `groups`, Starts with your group prefix.

Note the client ID and client secret. The secret goes in the
`oauth2-proxy-client` Secret below; copy it from the application's General tab
so it is the current one.

**The native application** (type Native Application), for Bazel:

- Grant types: Authorization Code, Refresh Token and Device Authorization.
- Sign-in redirect URI: `http://localhost:8765/callback`. Okta matches the
  port exactly, and the credential helper listens on 8765 for its browser
  sign-in.
- Client authentication: None, with PKCE required.
- Assignments: the same two groups.
- The same groups claim as the web application.

Note its client ID. It has no secret: the helper is safe to commit.

## Set the sign-in policy

Give both applications an authentication policy of their own (Security >
Authentication Policies) with one rule: password plus any possession factor,
device-bound not required. Then select it on each application's Sign On tab.

Without it, new applications use Okta's default "Any two factors" policy, which
can keep asking people to set up Okta Verify on the device signing in, even
when Okta Verify on their phone is already enrolled. A sign-in from a terminal
never satisfies that.

## Configure the charts

Replace the placeholders in the two values files: `<org>`, the native
application's client ID as `<bazel-client-id>`, the two group names, and the
project ID. Then create the dashboard's client Secret with the web
application's credentials:

```bash
kubectl -n hermetiq create secret generic oauth2-proxy-client \
  --from-literal=OAUTH2_PROXY_CLIENT_ID='<web-client-id>' \
  --from-file=OAUTH2_PROXY_CLIENT_SECRET=<(printf '%s' '<web-client-secret>') \
  --from-file=OAUTH2_PROXY_COOKIE_SECRET=<(openssl rand -base64 32 | tr -- '+/' '-_' | tr -d '\n')
```

```bash
helm upgrade --install hmq ... -f hermetiq-values.yaml -f hermetiq-values-okta.yaml
helm upgrade --install buildbarn ... -f buildbarn-values.yaml -f buildbarn-values-okta.yaml
```

What the values set:

- **Issuer and keys.** `oidc.issuerUrl` is `https://<org>.okta.com` and
  `oidc.jwksUrl` is `https://<org>.okta.com/oauth2/v1/keys`; Okta serves no
  `/.well-known/jwks.json`.
- **The `groups` scope.** oauth2-proxy and the helper both request it. The org
  authorization server adds an application's groups claim only when the scope
  is requested.
- **Audiences.** The API accepts ID tokens issued to the web application (the
  chart reads its client ID from the Secret). The publisher and the Buildbarn
  frontend accept ID tokens issued to the native application.
- **Roles.** `authorization.administratorGroups` names the admin group and
  `authorization.groupBindings` gives the builders group Builder on the
  project, both qualified by the issuer. `defaultAccess: none` admits nobody
  else.
- **Buildbarn.** Reads stay open; uploads, cache writes and remote execution
  need a token from a member of either group.

Check it: the dashboard address should answer `302` to
`https://<org>.okta.com/oauth2/v1/authorize`, and signing in as a member of
the admin group should show the installation's admin pages.

## Developers

Copy the credential helper into the Bazel workspace, for example as
`tools/hermetiq-credential-helper`, set its `ISSUER`, `CLIENT_ID` and
`ALLOWED_HOSTS`, and commit it. It needs Python 3 on macOS or Linux and saves
the sign-in under `~/.config/hermetiq/`, so every checkout and worktree on a
machine shares it.

```bash
tools/hermetiq-credential-helper login           # prints a code to approve in a browser
tools/hermetiq-credential-helper login-browser   # signs in through this machine's browser
```

```bazelrc
common:hermetiq --bes_backend=grpcs://bep.<domain>
common:hermetiq --credential_helper=bep.<domain>=%workspace%/tools/hermetiq-credential-helper
build:hermetiq --remote_executor=grpcs://bb.<domain>
build:hermetiq --credential_helper=bb.<domain>=%workspace%/tools/hermetiq-credential-helper
```

Okta's ID tokens last an hour. Bazel caches a helper's answer for
`--credential_helper_cache_duration`, 30 minutes by default, so the helper
refreshes any token with under 40 minutes left and tells Bazel when it
expires. Keep that flag at 30 minutes or less. Bazel rejects `..` in a helper
path, so keep the helper inside the workspace.

## What this setup does not cover

- **MCP clients.** The MCP endpoint needs tokens whose audience is its own URL
  and a way for AI clients to register; the org authorization server issues
  neither, and Okta's Dynamic Client Registration needs an API token. So MCP
  clients can't sign in: the endpoint stays up and refuses requests that
  carry no valid token. Keep `api.mcpAuthDisabled` at `false`, as the example
  values do. Setting it to `true` does not turn MCP off; it lets every Pod
  that can reach the API use MCP as an administrator, without a token.
- **CI.** These tokens belong to people. For a service account's
  [API key](api-keys.md#create-and-use-a-key), use the current helper from
  Quickstart with a private credential file. The standalone Okta script
  cannot read that file. Or give CI its own signing keys, as described in the
  Hermetiq chart README's
  [Independent publisher signing keys](../charts/hermetiq/README.md#independent-publisher-signing-keys-and-rotation).

## Troubleshooting

Okta's System Log (Reports > System Log) names the reason for each refusal in
the event's `outcome.reason`; filter on the minutes around the attempt.

| Symptom | Cause | Fix |
|---|---|---|
| Device sign-in fails with `access_denied`; the System Log says `user_not_assigned` | The person who signed in is not in a group assigned to the application. One person can have two Okta users, such as two email addresses | Add the user who actually signs in (the login in the admin console's top-right menu) to a group |
| The sign-in page keeps asking to set up Okta Verify | The application uses the default "Any two factors" policy | [Set the sign-in policy](#set-the-sign-in-policy) |
| The dashboard answers `500` after a successful Okta sign-in; oauth2-proxy logs `invalid_client` | The Secret's client secret isn't the web application's | Copy the current secret from the application and update `OAUTH2_PROXY_CLIENT_SECRET`, then restart the dashboard, Grafana and Browser proxies |
| Signed in, but no admin pages and builds get `PermissionDenied` | The token has no `groups` claim | Check the groups claim filter on both applications and that the `groups` scope is requested |
| Builds stop with `UNAUTHENTICATED` partway through | The helper handed Bazel a token that expired inside Bazel's cache | Use this helper, and keep `--credential_helper_cache_duration` at 30 minutes or less |
