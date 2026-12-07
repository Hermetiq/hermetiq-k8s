"""Evaluate the rendered BigQuery publication alerts with promtool.

Renders templates/vmrule-olap-publication.yaml with helm, turns the VMRule
into a Prometheus rule file, and checks each alert against sample series of
hermetiq_olap_publication_status{family, status}, which the API reports
one-hot: 1 for the current status, 0 for the others.
"""
import pathlib
import re
import subprocess
import sys
import tempfile

import yaml

CHART = pathlib.Path(__file__).resolve().parent.parent
METRIC = "hermetiq_olap_publication_status"
STATUSES = ("fresh", "stale", "missing", "invalid", "error")
FAMILY = "target_trends"


def render(*settings):
    args = [
        "helm", "template", "olap-alerts", str(CHART),
        "-f", str(CHART / "ci-values/ci.yaml"),
        "--show-only", "templates/vmrule-olap-publication.yaml",
        "--set", "olap.bigquery.enabled=true",
        "--set", "olap.bigquery.project=acme-analytics",
        "--set", "olap.bigquery.dataset=hermetiq_analytics",
        "--set", "olap.bigquery.location=europe-west1",
        "--set", "olap.cdc.publicationPrefix=hermetiq_analytics",
        "--set", "images.bepNats.apiTag=v1.0.4",
        "--set", "olap.bigquery.alerts.enabled=true",
    ]
    for setting in settings:
        args += ["--set-json", setting]
    rendered = subprocess.run(args, check=True, capture_output=True, text=True).stdout
    return yaml.safe_load(rendered)["spec"]


def series(statuses, **labels):
    """statuses maps each status to its promtool values string; others are 0."""
    result = []
    for status in STATUSES:
        values = statuses.get(status, "0x300")
        selector = ",".join(f'{k}="{v}"' for k, v in sorted(dict(labels, family=FAMILY, status=status).items()))
        result.append({"series": f"{METRIC}{{{selector}}}", "values": values})
    return result


def expected(rules, alert, **labels):
    rule = next(r for r in rules if r.get("alert") == alert)
    all_labels = dict(rule.get("labels", {}), family=FAMILY, **labels)
    annotations = {
        key: re.sub(r"\{\{ \$labels\.family \}\}", FAMILY, value)
        for key, value in rule.get("annotations", {}).items()
    }
    return {"exp_labels": all_labels, "exp_annotations": annotations}


def case(name, input_series, checks):
    """checks: list of (eval_time, alert, [expected alerts])."""
    return {
        "name": name,
        "interval": "1m",
        "input_series": input_series,
        "alert_rule_test": [
            {"eval_time": t, "alertname": alert, "exp_alerts": alerts} for t, alert, alerts in checks
        ],
    }


def run(spec, tests):
    rules = spec["groups"][0]["rules"]
    with tempfile.TemporaryDirectory() as tmp:
        rules_path = pathlib.Path(tmp, "rules.yaml")
        rules_path.write_text(yaml.safe_dump({"groups": spec["groups"]}, sort_keys=False))
        test_path = pathlib.Path(tmp, "test.yaml")
        test_path.write_text(yaml.safe_dump({
            "rule_files": [str(rules_path)],
            "evaluation_interval": "1m",
            "tests": tests(rules),
        }, sort_keys=False))
        subprocess.run(["promtool", "test", "rules", str(test_path)], check=True)


def single_install(rules):
    alerts = ("OLAPPublicationNotFresh", "OLAPPublicationMissing", "OLAPPublicationStatusAbsent")
    return [
        case("fresh fires nothing",
             series({"fresh": "1x300"}),
             [("2h", alert, []) for alert in alerts]),
        case("stale fires NotFresh after 15m, and nothing else",
             series({"stale": "1x300"}),
             [("10m", "OLAPPublicationNotFresh", []),
              ("30m", "OLAPPublicationNotFresh", [expected(rules, "OLAPPublicationNotFresh")]),
              ("30m", "OLAPPublicationMissing", []),
              ("30m", "OLAPPublicationStatusAbsent", [])]),
        case("invalid and error fire NotFresh",
             series({"invalid": "1x150", "error": "0x150 1x150"}),
             [("30m", "OLAPPublicationNotFresh", [expected(rules, "OLAPPublicationNotFresh")]),
              ("200m", "OLAPPublicationNotFresh", [expected(rules, "OLAPPublicationNotFresh")])]),
        case("missing on a new install fires Missing after 1h, not NotFresh",
             series({"missing": "1x300"}),
             [("50m", "OLAPPublicationMissing", []),
              ("90m", "OLAPPublicationMissing", [expected(rules, "OLAPPublicationMissing")]),
              ("90m", "OLAPPublicationNotFresh", [])]),
        case("missing after stale keeps NotFresh firing and suppresses Missing",
             series({"stale": "1x60 0x240", "missing": "0x60 1x240"}),
             [("150m", "OLAPPublicationNotFresh", [expected(rules, "OLAPPublicationNotFresh")]),
              ("150m", "OLAPPublicationMissing", [])]),
        case("a fresh marker clears NotFresh",
             series({"stale": "1x60 0x240", "fresh": "0x60 1x240"}),
             [("50m", "OLAPPublicationNotFresh", [expected(rules, "OLAPPublicationNotFresh")]),
              ("90m", "OLAPPublicationNotFresh", [])]),
        case("status that stops reporting fires StatusAbsent",
             [s for s in series({"fresh": "1x60"}) if 'status="fresh"' in s["series"]],
             [("50m", "OLAPPublicationStatusAbsent", []),
              ("100m", "OLAPPublicationStatusAbsent", [expected(rules, "OLAPPublicationStatusAbsent")]),
              ("100m", "OLAPPublicationNotFresh", [])]),
    ]


def two_installs(rules):
    # One install's fresh marker must not hide the other's stale one.
    return [
        case("grouped by namespace, a stale install fires while another is fresh",
             series({"fresh": "1x300"}, namespace="team-a") + series({"stale": "1x300"}, namespace="team-b"),
             [("30m", "OLAPPublicationNotFresh", [expected(rules, "OLAPPublicationNotFresh", namespace="team-b")])]),
    ]


def main():
    run(render(), single_install)
    run(render('olap.bigquery.alerts.groupBy=["namespace"]'), two_installs)
    print("BigQuery publication alert rules passed under promtool")


if __name__ == "__main__":
    sys.exit(main())
