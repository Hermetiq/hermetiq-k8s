"""BigQuery and ClickHouse analytics must not change PostgreSQL partition
maintenance.

Renders the whole chart with and without the olap values and compares every
document. The only differences allowed are the QUERY_OLAP_* settings on the
API Deployment (grpc-api; nothing else in it may change), the schema Job's CDC
and ClickHouse steps, the alert VMRule, the ClickHouse mover CronJob (only
with ClickHouse), and two arguments appended to the main partition maintenance
CronJob: --require-cdc-caught-up and --cdc-publication-prefix. Everything else
in that CronJob (schedule, image, env, deadlines, concurrency) and the whole
progresses CronJob stay identical.
"""
import pathlib
import subprocess
import sys

import yaml

CHART = pathlib.Path(__file__).resolve().parent.parent
BASE = [
    "--set", "images.bepNats.apiTag=v1.1.0",
    "--set", "images.bepNats.bootstrapTag=v1.0.4",
]
BIGQUERY = [
    "--set", "olap.bigquery.enabled=true",
    "--set", "olap.bigquery.project=acme-analytics",
    "--set", "olap.bigquery.dataset=hermetiq_analytics",
    "--set", "olap.bigquery.location=europe-west1",
]
CDC = ["--set", "olap.cdc.publicationPrefix=hermetiq_analytics"]
SLOTS = [
    "--set", "olap.cdc.replicationSlots.enabled=true",
    "--set", "olap.cdc.replicationSlots.password.existingSecret=postgres-datastream",
]
# ensure-schema and the ClickHouse reader need a newer image, which the
# maintenance CronJobs also run, so the ClickHouse case compares against a base
# on that tag.
CLICKHOUSE_TAG = [
    "--set", "images.bepNats.apiTag=v1.2.0",
    "--set", "images.bepNats.bootstrapTag=v1.2.0",
]
CLICKHOUSE = [
    "--set", "olap.clickhouse.enabled=true",
    "--set", "olap.clickhouse.url=http://clickhouse.analytics:8123",
    "--set", "olap.clickhouse.password.existingSecret=clickhouse-auth",
]
ALERTS = ["--set", "olap.bigquery.alerts.enabled=true", "--set-json", 'olap.bigquery.alerts.groupBy=["k8s.namespace.name"]']
API = ("Deployment", "grpc-api")
GUARD = ["--require-cdc-caught-up", "--cdc-publication-prefix=hermetiq_analytics"]

# Documents the integration is meant to change.
ALLOWED = {
    ("Job", "database-schema-bootstrap"),
    ("VMRule", "hermetiq-olap-publication"),
}
# Added by ClickHouse alone: the mover, which loads finished builds.
MOVER = ("CronJob", "olap-ship")


def render(*args):
    out = subprocess.run(
        ["helm", "template", "hermetiq", str(CHART), "-f", str(CHART / "ci-values/ci.yaml"), *BASE, *args],
        check=True, capture_output=True, text=True,
    ).stdout
    docs = {}
    for doc in yaml.safe_load_all(out):
        if doc:
            docs[(doc["kind"], doc["metadata"]["name"])] = doc
    return docs


def maintenance_names(docs):
    return sorted(name for kind, name in docs if kind == "CronJob" and "partition" in name)


def container(cronjob):
    return cronjob["spec"]["jobTemplate"]["spec"]["template"]["spec"]["containers"][0]


def without_olap_env(deployment):
    for c in deployment["spec"]["template"]["spec"]["containers"]:
        c["env"] = [e for e in c.get("env", []) if not e["name"].startswith("QUERY_OLAP_")]
    return deployment


def check(label, base, with_olap, failures, added=frozenset()):
    for key in sorted(set(base) | set(with_olap) | set(added)):
        if key in ALLOWED:
            continue
        if key in added:
            if key in base or key not in with_olap:
                failures.append(f"{label}: {key} should be added by these settings")
            continue
        if key == API and key in base and key in with_olap:
            without_olap_env(base[key])
            without_olap_env(with_olap[key])
        if key not in base or key not in with_olap:
            failures.append(f"{label}: {key} is only in one render")
            continue
        before, after = base[key], with_olap[key]
        if key[0] == "CronJob" and container(before)["args"] == ["run-maintenance"]:
            want = ["run-maintenance", *GUARD] if "--require-cdc-caught-up" in container(after)["args"] else ["run-maintenance"]
            if container(after)["args"] != want:
                failures.append(f"{label}: {key} args are {container(after)['args']}, want {want}")
            container(after)["args"] = container(before)["args"]
        if before != after:
            failures.append(f"{label}: {key} changed")


def main():
    base = render()
    assert API in base, f"{API} isn't rendered; update API to the API Deployment's name"
    assert ("Job", "database-schema-bootstrap") in base, "the schema Job isn't rendered under its expected name"
    names = maintenance_names(base)
    assert len(names) == 2, f"expected both partition maintenance CronJobs, got {names}"
    failures = []
    for label, args in [
        ("CDC only", CDC),
        ("CDC and slots", CDC + SLOTS),
        ("BigQuery, CDC, slots and alerts", BIGQUERY + CDC + SLOTS + ALERTS),
    ]:
        with_olap = render(*args)
        main_job = next(with_olap[("CronJob", n)] for n in names if "progresses" not in n)
        if container(main_job)["args"] != ["run-maintenance", *GUARD]:
            failures.append(f"{label}: the main maintenance CronJob doesn't carry the guard")
        check(label, base, with_olap, failures)
    # ClickHouse alone changes only the schema Job and adds the mover.
    check("ClickHouse", render(*CLICKHOUSE_TAG), render(*CLICKHOUSE_TAG, *CLICKHOUSE), failures, added={MOVER})
    # Partition maintenance off: cacheStream false renders, and the progresses
    # CronJob is still untouched.
    off = ["--set", "partitionMaintenance.enabled=false"]
    check("cache stream off, partition maintenance off", render(*off), render(*off, *CDC, "--set", "olap.cdc.cacheStream=false"), failures)
    if failures:
        print("Analytics settings changed partition maintenance:", file=sys.stderr)
        for failure in failures:
            print(f"  {failure}", file=sys.stderr)
        return 1
    print("Analytics settings leave partition maintenance unchanged apart from the CDC guard")
    return 0


if __name__ == "__main__":
    sys.exit(main())
