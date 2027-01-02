#!/usr/bin/env bash
# helm-unittest v0.8.2 cannot assert schema failures: its render pipeline
# returns before failedTemplate assertions. Exercise those guards with Helm.
# Each pattern names the offending field and reason in both Helm 3's
# (gojsonschema) and Helm 4's (santhosh-tekuri/jsonschema) wording.
set -euo pipefail
chart_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
output=$(mktemp)
trap 'rm -f "$output"' EXIT
expect_schema_success() {
  if ! helm template schema-check "$chart_dir" -f "$chart_dir/ci-values/ci.yaml" \
    "$@" >"$output" 2>&1; then
    echo "Expected schema acceptance for $*:" >&2
    cat "$output" >&2
    exit 1
  fi
}
expect_schema_failure() {
  local setting=$1 expected=$2
  if helm template schema-check "$chart_dir" -f "$chart_dir/ci-values/ci.yaml" \
    --set-json "$setting" >"$output" 2>&1; then
    echo "Expected schema rejection for $setting" >&2
    exit 1
  fi
  if ! grep -Eq "$expected" "$output"; then
    echo "Schema rejected $setting without matching /$expected/:" >&2
    cat "$output" >&2
    exit 1
  fi
}
expect_schema_success --set-json 'indexProvisioning.enabled=false'
expect_schema_success --set-json 'indexProvisioning.backoffLimit=0'
expect_schema_failure 'indexProvisioning.enabled="true"' "indexProvisioning.*enabled.*(boolean|type)"
expect_schema_failure 'indexProvisioning.backoffLimit=-1' "backoffLimit.*(greater than or equal|minimum)"
expect_schema_failure 'indexProvisioning.activeDeadlineSeconds=0' "activeDeadlineSeconds.*(greater than or equal|minimum)"
expect_schema_failure 'indexProvisioning.ttlSecondsAfterFinished=-1' "ttlSecondsAfterFinished.*(greater than or equal|minimum)"
expect_schema_failure 'indexProvisioning.enable=true' "enable.*(not allowed|additionalProperties)|additional properties.*enable"
expect_schema_success \
  --set-json 'api.scim={"enabled":true,"issuer":"https://issuer.example","existingSecret":"scim-token","existingSecretKey":"token","groups":[{"id":"directory-builders","displayName":"Directory Builders"}]}' \
  --set-json 'authorization.groupBindings=[{"projectId":"p","issuer":"https://issuer.example","group":"directory-builders","source":"scim","roles":["builder"]},{"projectId":"p","issuer":"https://issuer.example","group":"jwt-builders","source":"jwt","roles":["builder"]},{"projectId":"p","issuer":"https://issuer.example","group":"legacy-builders","roles":["builder"]}]'
expect_schema_failure 'rbe.accessPolicy.projects={"":{"enabled":true,"minimum_role":"viewer"}}' \
  "Property name of \"\" does not match|invalid propertyName ''"
expect_schema_failure 'rbe.accessPolicy.projects={"0":{"enabled":true,"minimum_role":"owner"}}' \
  "projects\.0\.minimum_role must be one of|projects/0/minimum_role': value must be one of"
expect_schema_failure 'rbe.accessPolicy.projects={"0":{"minimum_role":"viewer"}}' \
  "projects\.0: enabled is required|projects/0': missing property 'enabled'"
expect_schema_failure 'rbe.accessPolicy.projects={"0":{"enabled":"yes","minimum_role":"viewer"}}' \
  "projects\.0\.enabled: Invalid type\. Expected: boolean|projects/0/enabled': got string, want boolean"
expect_schema_failure 'assistant.streamTimeoutSeconds=0' \
  "streamTimeoutSeconds: Must be greater than or equal to 1|streamTimeoutSeconds': minimum: got 0, want 1"
expect_schema_failure 'subscriber.dropUnknownInvocations="true"' \
  "dropUnknownInvocations.*(boolean|type)"
expect_schema_success --set-json 'subscriber.workerMetrics.enabled=false'
expect_schema_success --set-json 'subscriber.workerMetrics.enabled=true' \
  --set-string 'victoriaMetrics.baseUrl=http://prometheus.monitoring:9090'
expect_schema_failure 'subscriber.workerMetrics.enabled="false"' \
  "workerMetrics.*enabled.*(boolean|type)"
expect_schema_failure 'subscriber.workerMetrics=true' \
  "workerMetrics.*(object|type)"
expect_schema_failure 'subscriber.workerMetrics.enable=true' \
  "enable.*(not allowed|additionalProperties)|additional properties.*enable"
expect_schema_success --set-json 'api.grpc.maxSendMessageBytes=33554432'
expect_schema_success --set-json 'app.rpcGoogleIdTokenTargets={"cache.example.com:443":"https://cache.example.com","grpcs://Profiles.example.com:8980":"profiles","[2001:db8::1]:443":"ipv6"}'
expect_schema_failure 'app.rpcGoogleIdTokenTargets=["https://cache.example.com"]' \
  "rpcGoogleIdTokenTargets.*(object|type)"
expect_schema_failure 'app.rpcGoogleIdTokenTargets={"cache.example.com:443":""}' \
  "rpcGoogleIdTokenTargets.*(length|minLength|pattern)"
expect_schema_failure 'app.rpcGoogleIdTokenTargets={"cache.example.com:443":true}' \
  "rpcGoogleIdTokenTargets.*(string|type)"
expect_schema_failure 'app.rpcGoogleIdTokenTargets={"cache.example.com:443":" audience "}' \
  "rpcGoogleIdTokenTargets.*pattern"
expect_schema_failure 'app.rpcGoogleIdTokenTargets={"cache.example.com:443":"aud\u0001ience"}' \
  "rpcGoogleIdTokenTargets.*pattern"
expect_schema_failure "app.rpcGoogleIdTokenTargets={\"cache.example.com:443\":\"$(printf 'a%.0s' $(seq 2049))\"}" \
  "rpcGoogleIdTokenTargets.*(length|maxLength)"
# Addresses the application refuses at startup: whitespace, no port, port
# out of range, a resolver or plaintext scheme, and a path.
for address in ' cache.example.com:443' 'cache.example.com' 'cache.example.com:0' \
  'cache.example.com:65536' 'dns:cache.example.com:443' 'dns:///cache.example.com:443' \
  'http://cache.example.com:443' 'cache.example.com/path:443'; do
  expect_schema_failure "app.rpcGoogleIdTokenTargets={\"${address}\":\"audience\"}" \
    "propertyName|Property name|does not match"
done
expect_schema_failure 'api.grpc.maxSendMessageBytes=0' \
  "maxSendMessageBytes.*(greater than or equal|minimum)"
expect_schema_failure 'api.grpc.maxSendMessageBytes=-1' \
  "maxSendMessageBytes.*(greater than or equal|minimum)"
expect_schema_failure 'api.grpc.maxSendMessageBytes=2147483648' \
  "maxSendMessageBytes.*(less than or equal|maximum)"
expect_schema_failure 'api.grpc.maxSendMessageBytes="32Mi"' \
  "maxSendMessageBytes.*(integer|type)"
expect_schema_failure 'gateway.timeouts.apiWeb.requestTimeout="five-minutes"' \
  "apiWeb\.requestTimeout: Does not match pattern|apiWeb/requestTimeout': .* does not match pattern"
expect_schema_failure 'gateway.timeouts.mcp.maxStreamDuration="forever"' \
  "mcp\.maxStreamDuration: Does not match pattern|mcp/maxStreamDuration': .* does not match pattern"
expect_schema_failure 'authorization.mode="legacy"' \
  "mode.*(not allowed|additionalProperties)|additional properties.*mode"
expect_schema_failure 'authorization.mode="enforced"' \
  "mode.*(not allowed|additionalProperties)|additional properties.*mode"
expect_schema_success --set-json 'publisher.env.ENFORCE_PUB_AUTHZ=false'
expect_schema_success --set-json 'publisher.env.ENFORCE_PUB_AUTHZ="false"'
expect_schema_failure 'publisher.env.ENFORCE_PUB_AUTHZ=0' \
  "ENFORCE_PUB_AUTHZ.*(type|boolean|string)"
expect_schema_failure 'publisher.env.ENFORCE_PUB_AUTHZ={"value":"false"}' \
  "ENFORCE_PUB_AUTHZ.*(type|boolean|string)"
expect_schema_failure 'publisher.jwks.source="automatic"' \
  "source.*(one of|enum)"
expect_schema_failure 'publisher.jwks.refreshInterval="eventually"' \
  "refreshInterval.*(pattern|match)"
expect_schema_failure 'publisher.jwks.principalKind="machine"' \
  "principalKind.*(one of|enum)"
expect_schema_success --set-json 'authorization.defaultAccess="builder"' \
  --set-json 'images.bepNats.apiTag="v1.3.1"' --set-json 'images.bepNats.pubTag="v1.3.1"'
expect_schema_failure 'authorization.defaultAccess="admin"' \
  "defaultAccess.*(one of|enum)"
expect_schema_failure 'authorization.groupBindings=[{"projectId":"p","issuer":"https://issuer.example","group":"engineers","roles":["owner"]}]' \
  "roles.*(one of|enum)"
expect_schema_failure 'authorization.groupBindings=[{"projectId":"p","issuer":"https://issuer.example","group":"engineers","source":"directory","roles":["builder"]}]' \
  "source.*(one of|enum)"
expect_schema_failure 'authorization.serviceAccounts=[{"issuer":"https://issuer.example","subject":"ci"}]' \
  "projectRoles.*required|missing property 'projectRoles'"
expect_schema_failure 'api.scim.token="never-store-provisioning-tokens-in-values"' \
  "token.*(not allowed|additionalProperties)|additional properties.*token"
expect_schema_failure 'api.scim.existingSecretKey="../token"' \
  "existingSecretKey.*(pattern|match)"
expect_schema_failure 'api.scim.groups=[{"id":"build"}]' \
  "displayName.*required|missing property 'displayName'"
expect_schema_failure 'dashboard.oauth2Proxy.emailDomains="example.com"' \
  "emailDomains.*(array|type)"
expect_schema_failure 'dashboard.oauth2Proxy.emailDomains=["example.com,*"]' \
  "emailDomains.*(pattern|match)"
expect_schema_failure 'dashboard.oauth2Proxy.allowedGroups=[""]' \
  "allowedGroups.*(length|minLength)"
expect_schema_failure 'dashboard.oauth2Proxy.allowedGroups=["users,admins"]' \
  "allowedGroups.*(pattern|match)"
expect_schema_success --set-json 'artifactStorage={"s3":{"existingSecret":"hermetiq-s3-keys","accessKeyIdKey":"access-key","secretAccessKeyKey":"secret.key","region":"eu-central-1"}}'
expect_schema_failure 'artifactStorage={"S3":{"existingSecret":"hermetiq-s3-keys"}}' \
  "S3.*(not allowed|additionalProperties)|additional properties.*S3"
expect_schema_failure 'artifactStorage={"s3":{"existingSecrets":"hermetiq-s3-keys"}}' \
  "existingSecrets.*(not allowed|additionalProperties)|additional properties.*existingSecrets"
expect_schema_failure 'artifactStorage.s3.existingSecret="Hermetiq S3 Keys"' \
  "existingSecret.*(pattern|match)"
expect_schema_failure 'artifactStorage.s3.accessKeyIdKey=""' \
  "accessKeyIdKey.*(pattern|match)"
expect_schema_failure 'artifactStorage.s3.secretAccessKeyKey="../key"' \
  "secretAccessKeyKey.*(pattern|match)"
expect_schema_failure 'artifactStorage.s3.region="us east 1"' \
  "region.*(pattern|match)"
expect_schema_failure 'api.mcpAuthDisabled="true"' \
  "mcpAuthDisabled.*(boolean|type)"
expect_schema_failure 'dashboard.oauth2Proxy.enabled="false"' \
  "oauth2Proxy(\.|/)enabled.*(boolean|type)"
expect_schema_failure 'dashboard.oauth2Proxy.cookieSecure="false"' \
  "cookieSecure.*(boolean|type)"
expect_schema_failure 'grafana.oauth2Proxy.enabled="false"' \
  "oauth2Proxy(\.|/)enabled.*(boolean|type)"
expect_schema_failure 'gateway.routes.grafanaEnabled="false"' \
  "grafanaEnabled.*(boolean|type)"
expect_schema_failure 'authorization.groupBindings=[{"projectId":"p","issuer":"https://issuer.example","group":"engineers","roles":[]}]' \
  "roles.*(minItems|at least 1|minimum)"
expect_schema_failure 'authorization.serviceAccounts=[{"issuer":"https://issuer.example","subject":"ci","projectRoles":{"p":[]}}]' \
  "projectRoles.*(minItems|at least 1|minimum)"
expect_schema_failure 'api.jwt.profiles=[{"name":"p","issuer":"https://issuer.example","audiences":[""],"jwksUrl":"https://issuer.example/jwks","credentialUse":"browser","principalKind":"human"}]' \
  "audiences.*(minLength|length|minimum)"
# The Microsoft Entra ID example renders on top of the CI values.
expect_schema_success -f "$chart_dir/../../custom-values/hermetiq-values-entra.yaml"
expect_schema_failure 'publisher.jwks.profiles=[{"name":"e","issuer":"https://login.microsoftonline.com/t/v2.0","audiences":["a"],"jwksUrl":"https://login.microsoftonline.com/t/discovery/v2.0/keys","userIdClaim":"oid","credentialUse":"build","classification":"entra","principalKind":"human","delegatedScope":"bep.publish"}]' \
  "oneOf|one and only one"
expect_schema_failure 'publisher.jwks.profiles=[{"name":"e","issuer":"https://issuer.example","audiences":["a"],"jwksUrl":"https://issuer.example/jwks","credentialUse":"build"}]' \
  "oneOf|one and only one"
expect_schema_success --set-json 'bootstrap.projectSettings={"configMap":{"name":"hermetiq-project-settings","key":"project-settings.json","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"existingSecret":"hermetiq-project-settings","dryRun":true}'
expect_schema_failure 'bootstrap.projectSettings.configMap.sha256="ABC"' \
  "sha256.*(Does not match pattern|does not match pattern)"
expect_schema_failure 'bootstrap.projectSettings.configMap.key="nested/settings.json"' \
  "key.*(Does not match pattern|does not match pattern)"
expect_schema_failure 'bootstrap.projectSettings.dryRun="true"' \
  "dryRun.*(boolean|type)"
expect_schema_failure 'bootstrap.projectSettings.rolloutChecksum="1"' \
  "rolloutChecksum.*(not allowed|additionalProperties)|additional properties.*rolloutChecksum"
expect_schema_failure 'bootstrap.administratorRoster.enabled="true"' \
  "enabled.*(boolean|type)"
expect_schema_failure 'bootstrap.administratorRoster.subjects=[123]' \
  "subjects.*(string|type)"
expect_schema_failure 'bootstrap.administratorRoster.subjects=[""]' \
  "subjects.*(length|minLength|pattern)"
expect_schema_failure 'bootstrap.administratorRoster.subjects=["same-subject","same-subject"]' \
  "subjects.*(unique|duplicat|are equal)|items.*(unique|duplicat)"
expect_schema_failure 'bootstrap.administratorRoster.timeoutSeconds=0' \
  "timeoutSeconds.*(greater than or equal|minimum)"
expect_schema_failure 'bootstrap.administratorRoster.groupId=""' \
  "groupId.*(length|minLength|pattern)"
expect_schema_failure 'bootstrap.administratorRoster.token="not-a-values-secret"' \
  "token.*(not allowed|additionalProperties)|additional properties.*token"
expect_schema_failure 'bootstrap.administratorRoster.image.pullPolicy="Sometimes"' \
  "pullPolicy.*(one of|enum)"
# The alert rules match fresh against stale per family and status, so neither
# can be a grouping label; OTLP resource attributes keep their dots.
expect_schema_success --set-json 'olap.bigquery.alerts.groupBy=["k8s.cluster.uid","k8s.namespace.name"]'
expect_schema_failure 'olap.bigquery.alerts.groupBy=["family"]' \
  "groupBy\.0: Must not validate the schema|groupBy/0': 'not' failed"
expect_schema_failure 'olap.bigquery.alerts.groupBy=["status"]' \
  "groupBy\.0: Must not validate the schema|groupBy/0': 'not' failed"
expect_schema_failure 'olap.bigquery.alerts.groupBy=["namespace","namespace"]' \
  "groupBy: array items\[0,1\] must be unique|groupBy': items at 0 and 1 are equal"
# ClickHouse offers only the topologies whose tests pass, takes its password
# only from a Secret, and names its database with an identifier.
expect_schema_success --set-json 'olap.clickhouse.topology="single"'
expect_schema_success --set-json 'olap.clickhouse.topology="cloud"'
expect_schema_failure 'olap.clickhouse.topology="cluster"' \
  "topology.*(one of|enum|must be)"
expect_schema_failure 'olap.clickhouse.password="plain-text"' \
  "password.*(object|type)"
expect_schema_failure 'olap.clickhouse.database="hermetiq-prod"' \
  "database.*(pattern|match)"
expect_schema_failure 'olap.clickhouse.replicas=2' \
  "replicas.*(not allowed|additionalProperties)|additional properties.*replicas"
# The optional target fold delay must be a positive Go duration when set.
expect_schema_success --set-json 'targetTrendsRefresh.closedDuration=""'
expect_schema_success --set-json 'targetTrendsRefresh.closedDuration="1h30m"'
expect_schema_failure 'targetTrendsRefresh.closedDuration="2 hours"' \
  "closedDuration.*(pattern|match)"
expect_schema_failure 'targetTrendsRefresh.closedDuration="-10m"' \
  "closedDuration.*(pattern|match)"
expect_schema_failure 'targetTrendsRefresh.closedDuration="0h0m"' \
  "closedDuration.*(not|Not)"
expect_schema_failure 'targetTrendsRefresh.closedDuration=10' \
  "closedDuration.*(string|type)"
# The mover's settings: a Go duration for the closed delay, a schedule, and
# no unknown keys.
expect_schema_success --set images.bepNats.bootstrapTag=main \
  --set bootstrap.retentionPerTable.targets=7 --set bootstrap.retentionPerTable.target_ledger=7 \
  --set bootstrap.retentionPerTable.remote_actions=15
expect_schema_failure 'bootstrap.retentionPerTable.targets=0' \
  "targets.*(greater than or equal|minimum)"
expect_schema_failure 'bootstrap.retentionPerTable.targets="7 days"' \
  "targets.*(integer|type)"
expect_schema_failure 'bootstrap.retentionPerTable={"targets; true":7}' \
  "Property name of \"targets; true\" does not match|invalid propertyName 'targets; true'"
expect_schema_success --set-json 'olap.clickhouse.ship={"closedDuration":"1h30m","schedule":"45 * * * *"}'
expect_schema_failure 'olap.clickhouse.ship.closedDuration="2 hours"' \
  "closedDuration.*(pattern|match)"
expect_schema_failure 'olap.clickhouse.ship.schedule=""' \
  "schedule.*(length|minLength)"
expect_schema_failure 'olap.clickhouse.ship.backoffLimit=-1' \
  "backoffLimit.*(greater than or equal|minimum)"
expect_schema_success --set-json 'olap.clickhouse.ship={"workMem":"512MB","parallelWorkers":0}'
expect_schema_failure 'olap.clickhouse.ship.workMem="1G"' \
  "workMem.*(pattern|match)"
expect_schema_failure 'olap.clickhouse.ship.parallelWorkers=-1' \
  "parallelWorkers.*(greater than or equal|minimum)"
expect_schema_failure 'olap.clickhouse.ship.batchBuilds=1000' \
  "batchBuilds.*(not allowed|additionalProperties)|additional properties.*batchBuilds"
expect_schema_success --set-json 'olap.clickhouse.reader={"user":"hermetiq_reader","password":{"existingSecret":"ch-reader","existingSecretKey":"password"}}'
expect_schema_success --set-json 'olap.clickhouse.shadow={"sampleRate":0.05,"projects":["proj-a"],"maxWindow":"6d"}'
expect_schema_failure 'olap.clickhouse.shadow.sampleRate=1.5' \
  "sampleRate.*(less than or equal|maximum)"
expect_schema_failure 'olap.clickhouse.alerts.groupBy=["backend"]' \
  "groupBy\.0: Must not validate the schema|groupBy/0': 'not' failed"
expect_schema_success --set-json 'rbe.workerReplacement.enabled=null'
expect_schema_failure 'rbe.workerReplacement.dedicatedServiceAccount="true"' \
  "workerReplacement.*dedicatedServiceAccount.*(boolean|type)"
expect_schema_failure 'rbe.workerReplacement.enabled="true"' \
  "workerReplacement.*enabled.*(boolean|type)"
expect_schema_failure 'olap.clickhouse.parity.family="unknown"' \
  "family.*(one of|enum|must be)"
echo 'Assistant, RBE, publisher, authorization, OAuth admission, artifact storage, declared project settings, administrator roster, BigQuery alert and ClickHouse values schema checks passed'

