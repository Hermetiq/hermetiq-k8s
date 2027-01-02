# API keys for builds

A Hermetiq API key (`hmq_...`) lets Bazel send build events and use the remote
cache and remote execution without a token from your identity provider. It suits
CI systems that can't get such a token, and people who don't want to sign in on
every machine.

API keys are off by default and work next to your identity provider. Buildbarn
keeps checking your provider's tokens itself. It asks Hermetiq only about
requests without a valid one.

- [Before you start](#before-you-start)
- [Turn on keys in Hermetiq](#turn-on-keys-in-hermetiq)
- [Accept keys in Buildbarn](#accept-keys-in-buildbarn)
- [Create and use a key](#create-and-use-a-key)
- [Who can have a key](#who-can-have-a-key)
- [What a key can do](#what-a-key-can-do)
- [Troubleshooting](#troubleshooting)

## Before you start

You need:

- Hermetiq application images v1.3.0 or later.
- Buildbarn chart 1.3.0 or later.
- `frontend.jwks` set up in the Buildbarn chart, if builds also sign in with
  tokens from your identity provider.

## Turn on keys in Hermetiq

In the Hermetiq values:

```yaml
apiKeys:
  enabled: true
```

The API and the publisher then accept keys, and `grpc-api` listens on port
50093 so that Buildbarn can ask about a key. That port needs no login, so the
chart opens it only inside the cluster. Never route it externally.

With `networkPolicy.enabled` and a list in `networkPolicy.ingressFrom`, add the
Buildbarn frontend pods to that list.

## Accept keys in Buildbarn

In the Buildbarn values, with your Hermetiq namespace in the address:

```yaml
frontend:
  remoteAuthentication:
    enabled: true
    port: 8980
    headers: [x-hermetiq-api-key]
    endpoint:
      address: grpc-api.<hermetiq-namespace>.svc.cluster.local:50093
```

Then check the authorizers, which decide what a key may do:

- **`requireCanWriteToCache` with the default expression**, as in the Okta
  example: nothing to change. With `frontend.jwks` also on, the chart accepts
  keys there too.
- **`custom`, or an expression of your own:** also accept the permissions
  Hermetiq returns, as below. Until you do, Buildbarn refuses keys there.
  `custom-values/buildbarn-values-entra.yaml` already includes them.
- **`allow`:** every caller gets in, so a read-only key can write as well.

| Authorizer | Add to your expression |
| --- | --- |
| Reads: both `getAuthorizer`s and `findMissingAuthorizer` | ``contains(authenticationMetadata.private.scopes \|\| `[]`, 'read:cache')`` |
| `actionCache.putAuthorizer` | ``contains(authenticationMetadata.private.scopes \|\| `[]`, 'write:cache')`` |
| `contentAddressableStorage.putAuthorizer` | The same, or `'write:cas'` |
| `executeAuthorizer` | ``contains(authenticationMetadata.private.scopes \|\| `[]`, 'exec:rbe')`` |

A read-only key has `write:cas` because Bazel uploads its build event files to
the cache. It can't write action results, so it can't change what other builds
get from the cache.

If only API keys sign in to Buildbarn and `frontend.jwks` is off, copy the
authorizers from
[Authentication with your own service](../charts/buildbarn/README.md#authentication-with-your-own-service).

## Create and use a key

**Once per repository.** A project admin opens the project's **Quickstart**
and expands **Install the credential helper** in **Step 1: Download API Key**.
Choose **Download credential helper**, save it as
`tools/hermetiq-credential-helper` in the Bazel workspace, run
`chmod +x tools/hermetiq-credential-helper` and commit the script. It needs
Python 3 and contains no secret. Refresh an older copy before using new
features. Everyone on the project can use the same script with their own key.

**On your machine.** If the installation and project allow keys and you have
[Builder access](#who-can-have-a-key), select the project in Quickstart.

1. In Step 1, choose **Create personal API key**, give it a name, select its
   access and expiration, and create it. Choose **Copy API key** before you
   close the dialog. The dashboard shows the key only once. If you lose it,
   revoke it on **Users** and create another.
2. With the API-key-only helper, run `tools/hermetiq-credential-helper store`
   from the workspace root and paste the key at the prompt. This saves it in
   the macOS Keychain or in `pass` on Linux. For a generated Entra ID or Okta
   helper, follow **Use a private file with Entra ID or Okta** below.
3. Run `tools/hermetiq-credential-helper check` to verify the key for this
   project. After changing a key, run `bazel shutdown` to clear Bazel's cached
   credentials. Continue with [Step 2](bazel-client-settings.md#sample-bazelrc).

If your administrator provided other sign-in instructions, choose
**Organization setup** in Step 1 to use them. On older dashboards, create a
personal key under **Users → API keys**.

**Use a private file with Entra ID or Okta.** These generated helpers store
a sign-in but have no `store` command for keys. Save the complete key as the
only line of a private file outside the repository. Use a separate file for
each project. In each shell where you run Bazel, set the path to your file,
restrict access to your account and check the key. Replace `work.key` with
your file name.

```bash
export HERMETIQ_CREDENTIAL_FILE="$HOME/.config/hermetiq/work.key"
chmod 600 "$HERMETIQ_CREDENTIAL_FILE"
tools/hermetiq-credential-helper check
```

The file takes precedence over sign-in and any stored key. Unset
`HERMETIQ_CREDENTIAL_FILE` to return to your previous credentials.

The new Quickstart and file support require updated dashboard and API images
and a freshly downloaded helper. Helpers from 1.3.0 and the standalone
[Okta script](okta.md) do not read `HERMETIQ_CREDENTIAL_FILE`. The standalone
script also has no `check` command. Keep using your organization's sign-in
method until you have a compatible helper.

**In CI.** A project admin can follow **Set up a service account for CI** to
the project's **Users** page. Create a service account and give CI its own
key. Store it in the CI secret manager and mount it as a private file
(mode `0600`) for the job. Pass only its path in `HERMETIQ_CREDENTIAL_FILE`
to Bazel. Keep the file outside the checkout and artifacts and remove it
when the job ends.
Bazel records its client environment in build events, so never pass the raw
key in an environment variable, a command line or a Bazel configuration file.

A build that uses a read-only key also needs `--noremote_upload_local_results`
and an empty `--remote_executor=`.

With bb_clientd, forward the key's header: see
[Credentials](bb-clientd.md#credentials).

## Who can have a key

People need Builder or higher in the project. Grant the role directly or
through a directory (SCIM) group. A group in a login token alone cannot grant
personal keys because Hermetiq cannot check that group when a key is used.

To let **every authenticated user** create their own keys for **every project**
that allows them, set `authorization.defaultAccess: builder` alongside
`apiKeys.enabled: true`. This also grants publishing, cache writes and ConfigSet
editing. Viewer remains the default. The Builder setting needs application
images 1.3.1 or later. Service accounts still need explicit grants.

Removing someone's direct role, or lowering it to Viewer, deletes their keys for
that project. If the default is `builder`, they stay a Builder and can create new
keys. Removing them from a group doesn't delete keys, and with a Builder default
those keys keep working. To stop a specific user from using keys while the
Builder default applies, suspend their access and revoke their keys.

Turning on API keys also adds service accounts to each project's Users page.
Their keys keep working when the person who created them leaves.

A key stops working when it expires, when it is revoked, or when its owner is
suspended or loses the Builder role. Build events refuse it within 15 seconds,
and the cache and remote execution within about 75 seconds.

A project admin can turn off keys for one project in **Project Settings**. For a
project declared in `bootstrap.projectSettings`, set `"apiKeysEnabled": false`
in its file instead.
`apiKeys.enabled: false` turns them off everywhere.

## What a key can do

| Key | Build events | Cache reads | Cache writes | Remote execution |
| --- | --- | --- | --- | --- |
| Full access | Yes | Yes | Yes | Yes |
| Read-only cache | Yes | Yes | No | No |

A key sends build events only to its own project. In Buildbarn it reaches the
same cache and workers as any other builder, because Buildbarn doesn't know
about Hermetiq projects.

If Hermetiq is down, builds with an identity provider token carry on. Buildbarn
accepts a key only while it still remembers Hermetiq's last answer about it.

## Troubleshooting

| Symptom | Cause |
| --- | --- |
| The dashboard shows no API keys | `apiKeys.enabled` is off, or the images are older than v1.3.0 |
| Build events work, but the cache or remote execution answers `PERMISSION_DENIED` or `UNAUTHENTICATED` | `frontend.remoteAuthentication` is off, or an authorizer doesn't accept the key's permissions |
| A revoked key can still read the cache | `frontend.jwks.allowAnonymous` is on, so anyone may read. Writes and execution are refused |
| Buildbarn refuses every key | It can't reach `grpc-api` on port 50093. Check the namespace in the address and `networkPolicy.ingressFrom` |
