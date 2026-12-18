#!/usr/bin/env bash
# Evaluate the rendered Jsonnet: Helm rendering alone cannot catch missing
# imports or lexical-scope regressions when routing moves into its own file.
set -euo pipefail

chart_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python3 - "${chart_dir}" <<'PY'
import copy
import json
import pathlib
import subprocess
import sys
import tempfile

import _jsonnet
import yaml

chart = pathlib.Path(sys.argv[1])


def evaluate(values, ext_vars=None):
    with tempfile.TemporaryDirectory() as directory:
        directory = pathlib.Path(directory)
        overrides = directory / "values.yaml"
        overrides.write_text(yaml.safe_dump(values))
        output = subprocess.check_output(
            ["helm", "template", "scheduler-routing", str(chart),
             "-f", str(chart / "ci-values/ci.yaml"), "-f", str(overrides)],
            text=True,
        )
        config = next(
            obj["data"] for obj in yaml.safe_load_all(output)
            if obj and obj["kind"] == "ConfigMap"
            and obj["metadata"]["name"] == "buildbarn-config"
        )
        for name, content in config.items():
            (directory / name).write_text(content)
        return json.loads(_jsonnet.evaluate_file(
            str(directory / "scheduler.jsonnet"), ext_vars=ext_vars or {},
        ))


platform = [{"name": "pool", "value": "dedicated"}]
routers = [
    {"mode": "simple"},
    {
        "mode": "demultiplexing",
        "backends": [{"instanceNamePrefix": "project", "platform": {"properties": platform}}],
        "catchAll": {"platform": {"properties": [{"name": "pool", "value": "fallback"}]}},
    },
    {
        "mode": "custom",
        # Custom router bodies have always shared scheduler.jsonnet's `common`
        # import. Use it in an evaluated field to detect scope changes.
        "custom": """simple: {
          platformKeyExtractor: { action: {} },
          initialSizeClassAnalyzer: {
            defaultExecutionTimeout: std.toString(common.maximumMessageSizeBytes / 1024 / 1024) + 's',
            maximumExecutionTimeout: '7200s',
          },
        },""",
    },
]
# Object inheritance must also preserve references to scheduler-root fields;
# copying routing.actionRouter into another object loses this `$` context.
root_router = copy.deepcopy(routers[-1])
root_router["custom"] = root_router["custom"].replace("common.maximumMessageSizeBytes", "$.maximumMessageSizeBytes")
routers.append(root_router)
persistent_properties = [{"name": "pool", "value": "persistent-workers"}]
queue_sets = [
    [],
    [{"instanceNamePrefix": "project", "platform": platform, "sizeClasses": [1, 2]}],
    # Persistent worker pools are declared like any other: shared and private.
    [
        {"platform": persistent_properties, "sizeClasses": [0]},
        {"instanceNamePrefix": "project", "platform": persistent_properties, "sizeClasses": [0]},
        {"platform": platform, "sizeClasses": [0]},
    ],
]

persistent_workers = {"enabled": True}
persistent_platform = {"properties": persistent_properties}


def check_persistent_routing(enabled, disabled):
    """Enabling persistentWorkers adds one route, for the actions that can use a
    persistent worker. Every other action keeps the router the release had
    without it, whatever its instance name is."""
    outer = enabled["actionRouter"]["platformPropertyPresence"]
    assert outer["platformPropertyNames"] == ["persistentWorkerKey", "persistentWorkerProtocol"]
    assert outer["absentActionRouter"] == disabled["actionRouter"]
    pool = outer["presentActionRouter"]["simple"]
    assert pool["platformKeyExtractor"] == {"static": persistent_platform}
    assert pool["invocationKeyExtractors"] == [
        {"platformPropertyName": "persistentWorkerKey"},
        {"correlatedInvocationsId": {}},
        {"toolInvocationId": {}},
    ]
    assert set(pool) == {"platformKeyExtractor", "invocationKeyExtractors", "initialSizeClassAnalyzer"}
    # It adds no queue: one without a pool makes actions wait forever. The
    # declared ones keep their prefix and only gain the stickiness.
    assert enabled.get("predeclaredPlatformQueues", []) == [
        {**queue, "workerInvocationStickinessLimits": ["300s"]} if queue["platform"] == persistent_platform else queue
        for queue in disabled.get("predeclaredPlatformQueues", [])
    ]
    rest = ("actionRouter", "predeclaredPlatformQueues")
    assert {k: v for k, v in enabled.items() if k not in rest} == {k: v for k, v in disabled.items() if k not in rest}


for router in routers:
    for queues in queue_sets:
        values = {
            "images": {"scheduler": {"repository": "example.com/bb-scheduler"}},
            "scheduler": {"actionRouter": router, "predeclaredPlatformQueues": queues},
        }
        inline = evaluate(values)
        persistent_values = copy.deepcopy(values)
        persistent_values["persistentWorkers"] = persistent_workers
        check_persistent_routing(evaluate(persistent_values), inline)
        reloading_values = copy.deepcopy(values)
        reloading_values["scheduler"]["configurationReloadInterval"] = "30s"
        reloading_values["scheduler"]["handover"] = {"cdcCompatibleFork": True}
        reloading = evaluate(reloading_values)
        assert inline["actionRouter"] == reloading["actionRouter"], router["mode"]
        assert inline.get("predeclaredPlatformQueues", []) == reloading["predeclaredPlatformQueues"], router["mode"]
        assert reloading["configurationReloadInterval"] == "30s"
        reloading_values["persistentWorkers"] = persistent_workers
        check_persistent_routing(evaluate(reloading_values), reloading)
        if router["mode"] == "custom":
            analyzer = reloading["actionRouter"]["simple"]["initialSizeClassAnalyzer"]
            expected = str(inline["maximumMessageSizeBytes"] // 1024 // 1024) + "s"
            assert analyzer["defaultExecutionTimeout"] == expected

for pod_ip, endpoint_host in [("10.0.0.7", "10.0.0.7"), ("fd00::7", "[fd00::7]")]:
    for handover_port in [8985, 9999]:
        config = evaluate({
            "images": {"scheduler": {"repository": "example.com/bb-scheduler"}},
            "scheduler": {"handover": {
                "enabled": True,
                "cdcCompatibleFork": True,
                "port": handover_port,
                "coordinator": {"image": {
                    "repository": "example.com/bb-scheduler-coordinator", "tag": "test",
                }},
            }},
        }, ext_vars={"POD_NAME": "scheduler-test", "POD_IP": pod_ip})
        coordinator = config["coordinator"]
        assert coordinator["selfId"] == "scheduler-test"
        for field, port in [("selfClientEndpoint", 8982), ("selfWorkerEndpoint", 8983),
                            ("selfStateEndpoint", 8984), ("selfHandoverEndpoint", handover_port)]:
            assert coordinator[field] == f"{endpoint_host}:{port}", (pod_ip, field)

print("Scheduler Jsonnet routing equivalence and handover endpoint checks passed")
PY
