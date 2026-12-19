# Microsoft Entra ID

This guide connects a Hermetiq installation to Microsoft Entra ID. People sign
in to the dashboard, run builds and connect AI clients with their company
account. CI gets an identity of its own. Every setting is opt-in: nothing
changes until you apply the Entra values.

The example values are
[`custom-values/hermetiq-values-entra.yaml`](../custom-values/hermetiq-values-entra.yaml)
and
[`custom-values/buildbarn-values-entra.yaml`](../custom-values/buildbarn-values-entra.yaml).
Layer them on top of your usual values files.

The Buildbarn settings in this guide (`frontend.jwks.allowAnonymous`, the
cache read authorizers and `browser.backendAuth.oauth2`) require Buildbarn
chart 1.2.0 or later. With Buildbarn chart 1.0.2, configure the
Hermetiq side and keep Buildbarn's existing access settings until you
upgrade.

## Before you start

You need permission to create app registrations and to assign users, groups and
applications to them, for example the Cloud Application Administrator role.
Verifying a domain needs the Domain Name Administrator role.

Assigning groups to an application needs Entra ID P1 or P2. Without it, assign
users directly. Hermetiq's own group bindings read the `groups` claim, which
works on any licence.

Use one tenant per installation.

## How the pieces fit

![Six kinds of client get tokens from Microsoft Entra ID and present them to oauth2-proxy, the MCP endpoint, the Hermetiq publisher and the Buildbarn frontend, which check them against Entra's keys](../entra-id-tokens.png)

The sections below register one Entra application for each box on the left
and each API on the right. The diagram's source is
[`docs/diagrams/entra-id-tokens.svg`](diagrams/entra-id-tokens.svg).

## Register the APIs

Create one app registration for each Hermetiq API: BEP (build events),
Buildbarn (cache and execution) and MCP. Separate APIs mean a token issued for
one is refused by the others. For each one:

- In the manifest, set `requestedAccessTokenVersion` to `2`. Hermetiq accepts
  only v2 tokens, whose `aud` is the API's client ID.
- Add the optional claim `idtyp` to access tokens, with `include_user_token`.
  Hermetiq uses it to tell people from applications and refuses tokens without
  it.
- Set `groupMembershipClaims` to `SecurityGroup` if you bind roles to groups.
- In the enterprise application, turn on **Assignment required**. Otherwise any
  application in your tenant can get a token for these APIs.

Each API exposes one scope for people and one app role for applications:

| API | Scope | App role | Other app roles |
| --- | --- | --- | --- |
| BEP | `bep.publish` | `Bep.Publish.All` | |
| Buildbarn | `buildbarn.access` | | `Cache.Read`, `Cache.Write`, `Remote.Execute` |
| MCP | `mcp.access` | `Mcp.Access.All` | |

Entra treats scope names and app role names as one namespace and ignores case,
so a role can't be named `Bep.Publish` next to the scope `bep.publish`.

Buildbarn's roles are assignable to users and applications. Remote execution
also needs `Cache.Write`, because Bazel uploads the action and its inputs before
executing it.

The MCP API's **Application ID URI must be the MCP URL**, for example
`https://mcp.example.com/mcp`, and its scope is then
`https://mcp.example.com/mcp/mcp.access`. MCP clients send the MCP URL as the
OAuth `resource` parameter, and Entra refuses the sign-in (`AADSTS9010010`) when
it doesn't match the scope's Application ID URI. Entra allows `https`
Application ID URIs only on a domain verified in the tenant, so verify the
domain your MCP host lives under. The BEP and Buildbarn APIs can keep
`api://<client-id>`.

## Register the clients

**Dashboard.** A web application with a client secret. Put its client ID and
secret in the `oauth2-proxy-client` Secret. bb-browser's and Grafana's sign-in
share this registration by default, so add a redirect URI for each host that
signs in: `https://<dashboard host>/oauth2/callback`,
`https://<browser host>/oauth2/callback` and, with Grafana sign-in on,
`https://<grafana host>/oauth2/callback`. A missing one fails with
`AADSTS50011`. Admission uses `dashboard.oauth2Proxy.allowedGroups` (group
object IDs).

**Developers' credential helper.** A public client: under Authentication, add
the mobile and desktop redirect URI `http://localhost` and allow public client
flows. Give it the BEP and Buildbarn scopes and grant admin consent.

**CI.** One application per CI system, assigned `Bep.Publish.All` and the
Buildbarn roles it needs. Prefer a federated credential, which trusts the CI
platform's own OIDC token so no secret is stored. Its subject must match the
token exactly and can't use wildcards, so choose a subject claim that tells
your main branch apart from pull requests. A client secret works where
federation isn't available.

**Buildbarn Browser.** An application assigned `Cache.Read`, with a client
secret in a Secret named in `browser.backendAuth.oauth2`. The browser reads CAS
through the frontend, so it needs a token once anonymous access is off, and it
dials the frontend's public TLS address (`browser.backendAuth.oauth2.address`)
because gRPC sends tokens only over TLS. It reads the Action Cache from storage
directly, so its web UI must sit behind sign-in: the chart requires
`browser.oauth2Proxy.enabled` when anonymous access is off.

**Hermetiq's cache reader.** Hermetiq reads build logs and profiles from the
cache. In each project's settings, configure the RPC client's OAuth2 client
credentials with an application assigned `Cache.Read`: token URL
`https://login.microsoftonline.com/<tenant-id>/oauth2/v2.0/token`, scope
`api://<buildbarn-api-client-id>/.default`.

**AI clients.** Entra has no dynamic client registration, so each AI client
needs its own registration with the exact callback URL it uses, and the
`mcp.access` scope with admin consent. For Claude Code, register a public client
with the redirect URI `http://localhost:<port>/callback` and add the server
with that port:

```json
{
  "type": "http",
  "url": "https://mcp.example.com/mcp",
  "oauth": {
    "clientId": "<claude-code-client-id>",
    "callbackPort": 33418,
    "scopes": "https://mcp.example.com/mcp/mcp.access offline_access"
  }
}
```

Claude Code is the client tested with Entra. Another client works if it lets you
set a pre-registered client ID, its callback URL and the scope. Clients that
only support dynamic client registration can't sign in to Entra directly.

## Configure the charts

In the Hermetiq values:

- `oidc.issuerUrl` is `https://login.microsoftonline.com/<tenant-id>/v2.0`, and
  `oidc.jwksUrl` is `…/<tenant-id>/discovery/v2.0/keys`.
- `api.jwt.profiles` has a dashboard profile for the ID tokens oauth2-proxy
  forwards, and an MCP profile. `publisher.jwks.profiles` has one profile for
  build events. Profiles for access tokens set `classification: entra`, the
  scope and role they require, and `userIdClaim: oid`. The dashboard profile
  can't use classification, because ID tokens carry no `idtyp`, `scp` or
  `roles`.
- `api.mcpAuthorizationServer` is
  `https://login.microsoftonline.com/<tenant-id>/oauth21/2026-08`. This endpoint
  advertises PKCE and accepts the `resource` parameter, which MCP clients
  require. Its tokens still carry the v2.0 issuer, so the profiles keep it.
  Set `api.mcpAuthorizationServerMetadataUrl` to that endpoint's
  `/.well-known/openid-configuration`. The dated path is Microsoft's; if
  Microsoft changes it, update these two values.
- `api.mcpScopesSupported` is the MCP scope.
- `api.credentialHelper.entra` makes the dashboard's Quickstart hand out the
  Entra credential helper.
- `dashboard.oauth2Proxy.codeChallengeMethod: S256` turns on PKCE.
- `authorization` binds roles to group object IDs and grants CI applications
  roles through `serviceAccounts`, named by their service principal's object
  ID. With `defaultAccess: none`, nobody gets access without a binding.

People are identified by their `oid`, which is the same in every application in
the tenant. If the installation already used Entra through generic OIDC keyed
on `sub`, user IDs change when you switch.

In the Buildbarn values, `frontend.jwks.allowAnonymous: false` makes a valid
token mandatory. The claims expression checks the issuer, tenant, audience,
token version and type, and the metadata expression turns app roles into the
read, write and execute permissions the authorizers check. Buildbarn reads keys
from a file, and Entra rotates them, so keep `frontend.jwks.sync` on.

With reads closed, by `allowAnonymous: false` or by a read authorizer other
than `allow`, the chart requires bb-browser's sign-in, and refuses `portal` and
`remoteAsset`, which read storage directly. Without a claims expression it needs
both `frontend.jwks.issuer` and `frontend.jwks.audience`.

## Developers and CI

Developers download `tools/hermetiq-credential-helper` from the dashboard's
Quickstart and commit it. The example values set up Quickstart's first step for
this with `dashboard.quickstartConfig`. Each developer then runs
`tools/hermetiq-credential-helper login` once per machine, which opens the
browser to sign in; over SSH, `login --device` prints a code instead. The
sign-in is kept in the macOS Keychain or in `pass`. `check` gets a token for
each endpoint without calling it.

CI sets `HERMETIQ_ENTRA_MODE=ci-federated`, `HERMETIQ_ENTRA_CLIENT_ID` and
`AZURE_FEDERATED_TOKEN_FILE`, or `HERMETIQ_ENTRA_MODE=ci-secret` with
`HERMETIQ_ENTRA_CLIENT_SECRET`. The helper never falls back from one mode to the
other. See [How CI builds are attributed to a person](#how-ci-builds-are-attributed-to-a-person)
for showing who triggered a CI build.

## Identity and display names

Hermetiq records two people-related fields on every build:

- **User** is the verified identity that published the build: the profile's
  `userIdPrefix` followed by the value of its `userIdClaim`. Hermetiq uses it
  for "My builds", project membership and every access decision.
- **Build user** is what the build reported about itself in its workspace
  status (`BUILD_USER`). Hermetiq stores and shows it, but does not verify it,
  so it is used for display and leaderboards and never for access.

### What the User field shows

The User field shows a person's name when Hermetiq has one, and the user ID
otherwise.

When the dashboard verifies tokens itself (no hosted user directory), the publisher
stores the name from each publisher token the first time that person
publishes, and again whenever the name changes. Every build by that user ID,
older builds included, then shows the name in the build list, the build page
and the user filter. The ID itself does not change, and filtering, "My builds"
and access still use the ID. The user filter lists each person as their name,
with the ID kept as the filter value.

A build shows its ID instead of a name when:

- the user has not published since the upgrade, or their token has no name
  claim;
- the token is an application token, such as a CI service principal. These
  carry no person's name;
- the build was stored under an older ID, for example before you moved from
  `sub` to `oid` (see below). No new token will arrive for that ID.

A new or changed name can take a few minutes to reach build lists, because
list responses are cached. When a SCIM client deletes a user, Hermetiq removes
their stored name, and their builds show the ID again.

On the build page, the build user appears next to the User field as "built by
<name>" when it names someone else. The tooltip says that the build reported
it and that it is not verified.

### What `nameClaim` changes

`nameClaim` names the token claim that holds a person's display name. It
defaults to `name`. When a token has `given_name` or `family_name`, those take
precedence over it.

- `api.jwt.nameClaim` applies only to the single-issuer settings. When
  `api.jwt.profiles` is set, it is ignored, and each profile's own
  `nameClaim` applies.
- The name labels the signed-in person in the dashboard and in project member
  views. The name in a publisher token also labels that person's builds, as
  described above.
- `nameClaim` never changes a user ID, a membership, or the User value stored
  with a build.

Use `nameClaim` for display names. Do not map `emailClaim` to
`preferred_username`: in Entra ID that claim can be changed and is not a
verified email address, and the email claim feeds the administrator email
allowlists.

### Is `profiles[].userIdClaim: oid` the supported route for Entra ID?

Yes. The chart and the API both refuse an Entra ID profile
(`classification: entra`) without `userIdClaim: oid`.

Entra ID's `sub` claim is pairwise: it differs for each application, so the
dashboard sign-in and a build token give the same person two different `sub`
values. `oid` is the same object ID everywhere in the tenant, so with `oid`
the person's builds, "My builds" and project memberships line up across the
dashboard, builds and the MCP server. For an application token, `oid` equals
`sub`, so CI identities don't change.

Moving an existing install from `sub` to `oid` gives every person a new user
ID:

- builds already stored keep the old ID, and show it instead of a name;
- direct memberships granted to the old ID must be granted again. Group
  bindings use group object IDs and are not affected;
- there is no tool that remaps old IDs to new ones.

### How CI builds are attributed to a person

A CI pipeline that publishes with one service principal stays that principal
in the User field. That is the identity that authenticated, and access
decisions depend on it.

Put the person in the build user instead. The workspace status script that
the dashboard's Quickstart provides (`tools/set-build-metadata.py`) sets
`BUILD_USER` for you:

1. `HERMETIQ_BUILD_USER`, when set, is used as is.
2. Otherwise, in CI, the GitHub login of the commit author.
3. Otherwise, the CI system's user: `BUILDKITE_BUILD_CREATOR`,
   `GITHUB_ACTOR`, `GITLAB_USER_LOGIN` or `CIRCLE_USERNAME`.

Without that script, Bazel's default `BUILD_USER` on a CI runner is the
runner's operating system account.

The build page then reads, for example, "<service principal> · built by
octocat", and the leaderboard ranks people by build user, applying the
project's bot exclusions.

## Things to know

- Cache and execution permissions apply to the whole installation. Buildbarn
  doesn't know about Hermetiq projects.
- Anyone allowed to execute on an instance can watch an action whose operation
  name they know with `WaitExecution`. Buildbarn checks the instance, not who
  submitted the action.
- Removing a role takes effect as credentials refresh: once Entra has propagated
  the change and the current token has expired. Bazel also keeps a credential
  until the expiry the helper returned. It isn't immediate.
- A person in so many groups that Entra leaves `groups` out of the token is
  refused. Hermetiq doesn't look group membership up separately.
- Tokens from other tenants are refused even though Entra signs them with the
  same keys: profiles check the issuer and `tid`.

## Troubleshooting

| Error | Cause |
| --- | --- |
| `AADSTS9010010` when an MCP client signs in | The MCP API's Application ID URI isn't the MCP URL, or the client requested an `api://` scope |
| `AADSTS700213` in CI | The federated credential's issuer, subject or audience doesn't match the CI token exactly |
| `DuplicateValue` creating an API | An app role and a scope differ only in case |
| Every developer token refused | The `idtyp` optional claim lacks `include_user_token` |
| `403 insufficient_scope` from MCP | The token is valid but lacks `mcp.access` |
| Remote execution `PERMISSION_DENIED` | The caller has `Remote.Execute` but not `Cache.Write` |
| Build event upload refused | The status message ends with the reason; see [When the publisher refuses the token](bazel-client-settings.md#when-the-publisher-refuses-the-token) |
