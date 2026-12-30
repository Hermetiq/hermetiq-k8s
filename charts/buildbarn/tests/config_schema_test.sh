#!/usr/bin/env bash
# Evaluate every rendered Buildbarn Jsonnet config across default values,
# optional feature flags, and all custom-values/buildbarn-values-*.yaml files,
# and validate the evaluated JSON against the Buildbarn protobuf
# FileDescriptorSets (buildbarn_descriptors_cdc.pb for CDC services,
# buildbarn_descriptors.pb for legacy bb-browser), using the official protobuf
# JSON parser. Fork scheduler modes have their own pinned descriptor fixture.
set -euo pipefail

chart_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python3 - "${chart_dir}" <<'PY'
import pathlib
import json
import subprocess
import sys
import tempfile

import _jsonnet
import jmespath
import yaml
from google.protobuf import descriptor_pb2, descriptor_pool, json_format, message_factory

chart = pathlib.Path(sys.argv[1])
repo_root = chart.parent.parent
testdata = chart / "tests" / "testdata"

def load_descriptor_set(path):
    descriptors = descriptor_pb2.FileDescriptorSet.FromString(path.read_bytes())
    files = {file.name: file for file in descriptors.file}
    pool = descriptor_pool.DescriptorPool()
    loaded = set()
    visiting = set()

    def add_file(name):
        if name in loaded:
            return
        if name in visiting:
            raise AssertionError(f"{path.name}: cyclic protobuf import {name}")
        visiting.add(name)
        file = files[name]
        for dependency in file.dependency:
            add_file(dependency)
        pool.AddSerializedFile(file.SerializeToString())
        visiting.remove(name)
        loaded.add(name)

    for name in files:
        add_file(name)
    return pool


def validate_message(fqn, obj, registry, path=""):
    descriptor = registry.FindMessageTypeByName(fqn)
    # Debian bookworm ships protobuf 3.21; newer protobuf releases replaced
    # MessageFactory.GetPrototype with the module-level GetMessageClass API.
    if hasattr(message_factory, "GetMessageClass"):
        message_class = message_factory.GetMessageClass(descriptor)
    else:
        message_class = message_factory.MessageFactory(registry).GetPrototype(descriptor)
    try:
        json_format.ParseDict(
            obj, message_class(), descriptor_pool=registry, ignore_unknown_fields=False,
        )
    except (json_format.ParseError, ValueError) as exc:
        raise AssertionError(f"{path or fqn}: {exc}") from exc


# See testdata/schema-descriptors.md for immutable source commits and the
# fork fixture regeneration command. The base descriptors are the exact bytes
# used by the application validator for pre-CDC / CDC configurations.
# The fork fixture compiles its pinned source against the same CDC imports.
import hashlib
EXPECTED_DESCRIPTOR_SHA256 = {
    "buildbarn_descriptors.pb": "3c7760bcddbc0516efdfc33f667a5e2c2382e461dac91713d87bfdeeaab60aa0",
    "buildbarn_descriptors_cdc.pb": "e08e0b969d71f8dd41f52063de2e252a9ac77c85a5e3681d62109ab20f73b5b4",
    "scheduler_fork_descriptors.pb": "924058dab98b5d09bf360baa953ab34ee1111c97ee80fc2bc602946e6e932d9d",
    "scheduler_routing_fork.proto": "3c0261d6e5c58e21bd0c76ca4df887418a2b84422e297c21ff4501b8221127bf",
    "bb_scheduler_fork.proto": "aa2512178031613eb7eeaa4830b90b4d56aabfae6566a1a35913124c5dd43faf",
}
for name, expected in EXPECTED_DESCRIPTOR_SHA256.items():
    actual = hashlib.sha256((testdata / name).read_bytes()).hexdigest()
    if actual != expected:
        raise AssertionError(
            f"tests/testdata/{name} has sha256 {actual}, expected {expected}; follow "
            "testdata/schema-descriptors.md and update EXPECTED_DESCRIPTOR_SHA256"
        )

cdc_registry = load_descriptor_set(testdata / "buildbarn_descriptors_cdc.pb")
pre_cdc_registry = load_descriptor_set(testdata / "buildbarn_descriptors.pb")
fork_registry = load_descriptor_set(testdata / "scheduler_fork_descriptors.pb")

CONFIG_SPECS = {
    "storage.jsonnet": (
        "buildbarn.configuration.bb_storage.ApplicationConfiguration",
        cdc_registry,
    ),
    "frontend.jsonnet": (
        "buildbarn.configuration.bb_storage.ApplicationConfiguration",
        cdc_registry,
    ),
    "scheduler.jsonnet": (
        "buildbarn.configuration.bb_scheduler.ApplicationConfiguration",
        cdc_registry,
    ),
    "portal.jsonnet": (
        "buildbarn.configuration.bb_portal.ApplicationConfiguration",
        cdc_registry,
    ),
    "asset.jsonnet": (
        "buildbarn.configuration.bb_remote_asset.ApplicationConfiguration",
        cdc_registry,
    ),
    "browser.jsonnet": (
        "buildbarn.configuration.bb_browser.ApplicationConfiguration",
        pre_cdc_registry,
    ),
}

# Sanity check: ensure our validator catches unknown/removed pre-CDC fields on CDC messages.
try:
    validate_message(
        "buildbarn.configuration.bb_storage.ApplicationConfiguration",
        {
            "contentAddressableStorageServer": {
                "contentAddressableStorage": {
                    "chunkStorage": {
                        "local": {
                            "blocksOnBlockDevice": {
                                "dataIntegrityValidationCache": {"cacheSize": 1000}
                            }
                        }
                    }
                }
            }
        },
        cdc_registry,
    )
except AssertionError as exc:
    assert "dataIntegrityValidationCache" in str(exc), exc
else:
    raise AssertionError("validator failed to reject removed field dataIntegrityValidationCache")


def expect_invalid(label, fqn, value, expected_error, registry=cdc_registry):
    try:
        validate_message(fqn, value, registry, label)
    except AssertionError as exc:
        assert expected_error in str(exc), exc
    else:
        raise AssertionError(f"{label}: invalid protobuf JSON was accepted")


# Negative controls exercise semantics the previous handwritten parser missed.
expect_invalid(
    "unknown-null-field", "buildbarn.configuration.bb_storage.ApplicationConfiguration",
    {"contentAddressableStorage": None}, "contentAddressableStorage",
)
expect_invalid(
    "conflicting-backends", "buildbarn.configuration.blobstore.BlobAccessConfiguration",
    {"grpc": {"client": {"address": "storage:8981"}}, "local": {}}, "oneof",
)
expect_invalid("invalid-duration", "google.protobuf.Duration", "garbage", "Duration")
expect_invalid(
    "integer-overflow", "buildbarn.configuration.bb_storage.ApplicationConfiguration",
    {"maximumMessageSizeBytes": 2**80}, "maximumMessageSizeBytes",
)
# CDC CAS fields must not be placed under the old single-store configuration.
expect_invalid(
    "cdc-in-legacy-blobstore", "buildbarn.configuration.blobstore.BlobAccessConfiguration",
    {"chunkStorage": {}, "chunkMappingStorage": {}}, "chunkStorage",
)
expect_invalid(
    "legacy-cas-on-cdc-fork", "buildbarn.configuration.bb_scheduler.ApplicationConfiguration",
    {"legacyContentAddressableStorage": {"chunkStorage": {}}},
    "legacyContentAddressableStorage", registry=fork_registry,
)
print("PASS protobuf negative controls")


# The upstream descriptors have no storage replication fields; strip them
# before validating a config that uses them. Their values are asserted
# separately (see the replication checks below).
def without_replication(value, top=True):
    if isinstance(value, dict):
        fork_fields = ("replication", "failureDomain") + (("peers",) if top else ())
        return {k: without_replication(v, False) for k, v in value.items() if k not in fork_fields}
    if isinstance(value, list):
        return [without_replication(v, False) for v in value]
    return value


# Storage replication and handover are on by default with the chart's images.
# A config that uses them is checked against the fork's scheduler schema and,
# without the replication fields, upstream's. stock_schema=True takes no such
# allowance: with the features off, the config has to parse as it is.
def render_and_validate(label, value_files=(), inline_overrides=None, scheduler_registry=None, expected_files=None, config_map="buildbarn-config", stock_schema=False):
    with tempfile.TemporaryDirectory() as tmpdir:
        tmpdir = pathlib.Path(tmpdir)
        cmd = ["helm", "template", "buildbarn", str(chart), "--namespace", "buildbarn"]
        for vf in value_files:
            cmd.extend(["-f", str(vf)])
        if inline_overrides:
            override_path = tmpdir / "overrides.yaml"
            override_path.write_text(yaml.safe_dump(inline_overrides))
            cmd.extend(["-f", str(override_path)])
        output = subprocess.check_output(cmd, text=True)
        objects = [obj for obj in yaml.safe_load_all(output) if obj]
        config_data = next(
            obj["data"]
            for obj in objects
            if obj.get("kind") == "ConfigMap"
            and obj.get("metadata", {}).get("name") == config_map
        )
        # FAILURE_DOMAIN reaches storage.jsonnet only through the storage
        # StatefulSet's environment, so supply it only there and only when the
        # rendered Pod gets it; any other config that read it would fail at
        # startup.
        storage_env = {
            env.get("name")
            for obj in objects
            if obj.get("kind") == "StatefulSet"
            for container in obj["spec"]["template"]["spec"].get("containers", [])
            for env in container.get("env") or []
        }
        for name, content in config_data.items():
            (tmpdir / name).write_text(content)

        validated = {}
        ext_vars = {
            "POD_NAME": "pod-0",
            "POD_IP": "10.0.0.1",
            "DB_CONNECTION_STRING": "postgres://buildbarn:secret@postgres:5432/buildbarn",
            "K8S_LOCAL_NODE_IP": "10.0.0.2",
            "SERVICE_NAME": "bb-service",
            "POD_NAMESPACE": "buildbarn",
            # From browser.backendAuth.oauth2.existingSecret at runtime.
            "BROWSER_OAUTH2_CLIENT_SECRET": "secret",
        }
        for filename, (fqn, reg) in CONFIG_SPECS.items():
            if filename not in config_data:
                continue
            file_vars = ext_vars
            if filename == "storage.jsonnet" and "FAILURE_DOMAIN" in storage_env:
                file_vars = {**ext_vars, "FAILURE_DOMAIN": "zone-a"}
            rendered_json = json.loads(
                _jsonnet.evaluate_file(str(tmpdir / filename), ext_vars=file_vars)
            )
            checked = rendered_json if stock_schema else without_replication(rendered_json)
            if filename == "scheduler.jsonnet" and scheduler_registry is not None:
                reg = scheduler_registry
            elif filename == "scheduler.jsonnet" and "coordinator" in checked and not stock_schema:
                reg = fork_registry
            elif filename == "scheduler.jsonnet" and "configurationReloadInterval" in checked:
                # Reload is on by default with the chart's (fork) scheduler
                # image, and it is the only fork field these cases may render.
                # Check the whole config against the fork's schema, then the
                # rest against upstream's: with reload off the upstream image
                # gets the same config, and it rejects any other fork field.
                validate_message(fqn, checked, fork_registry, f"{label}:{filename} (fork)")
                checked = {k: v for k, v in checked.items() if k != "configurationReloadInterval"}
            validate_message(fqn, checked, reg, f"{label}:{filename}")
            validated[filename] = rendered_json
        required = set(expected_files or ("storage.jsonnet", "frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet"))
        missing = required - set(validated)
        assert not missing, f"{label}: missing expected jsonnet files {sorted(missing)} (validated: {sorted(validated)})"
        print(f"PASS {label}: {', '.join(validated)}")
        return validated


ci_values = chart / "ci-values" / "ci.yaml"

# 1. Default values (with ci-values image repository fixtures)
defaults = render_and_validate("defaults", value_files=[ci_values])
assert defaults["scheduler.jsonnet"].get("configurationReloadInterval") == "30s", "reload is on by default with the chart's scheduler image"
reload_off = render_and_validate("defaults-reload-off", value_files=[ci_values], inline_overrides={"scheduler": {"configurationReloadInterval": ""}})
assert "configurationReloadInterval" not in reload_off["scheduler.jsonnet"]
assert all(server.get("stopGracefully") is True for server in defaults["frontend.jsonnet"]["grpcServers"])
for name in ("initialSizeClassCache", "fileSystemAccessCache"):
    assert "persistent" in defaults["storage.jsonnet"][name]["backend"]["local"], name

# The staged release has a deliberately minimal shared config; storage must
# evaluate without any frontend, scheduler or worker configuration present.
green = render_and_validate(
    "storage-only", value_files=[ci_values],
    inline_overrides={"deploymentMode": "storage-only", "storage": {"name": "storage-cdc"}},
    expected_files=("storage.jsonnet",), config_map="storage-cdc-config",
)
assert set(green) == {"storage.jsonnet"}
# A release on its own keeps one copy: it can't tell whether the release that
# uses it keeps two.
one_copy_full = render_and_validate(
    "one-copy", value_files=[ci_values], inline_overrides={"storage": {"replication": {"enabled": False}}},
)
assert green["storage.jsonnet"] == one_copy_full["storage.jsonnet"]
cutover = render_and_validate(
    "external-storage", value_files=[ci_values],
    inline_overrides={"storage": {"enabled": False, "name": "storage-cdc", "replicas": 3}},
    expected_files=("frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet"),
)
assert "storage.jsonnet" not in cutover
assert "initialSizeClassCache" not in defaults["scheduler.jsonnet"], "no queue has size classes to analyze"
disabled = render_and_validate(
    "explicitly-disabled-history-stores", value_files=[ci_values],
    inline_overrides={"storage": {"persistence": {
        "iscc": {"enabled": False}, "fsac": {"enabled": False},
    }}},
)
for name in ("initialSizeClassCache", "fileSystemAccessCache"):
    assert name not in disabled["storage.jsonnet"], name

# 2. All optional components and storage backends enabled
render_and_validate(
    "all-features-shared-cas",
    value_files=[ci_values],
    inline_overrides={
        "portal": {"enabled": True},
        "remoteAsset": {"enabled": True},
        "storage": {
            "persistence": {
                "iscc": {"enabled": True},
                "fsac": {"enabled": True},
                "cms": {"backend": "sharedCas"},
            }
        },
        "frontend": {"readCache": {"enabled": True}},
        "config": {"blobstore": {"deadlineEnforcing": {"timeout": "60s"}}},
    },
    expected_files=("storage.jsonnet", "frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet", "portal.jsonnet", "asset.jsonnet"),
)

# 3. Dedicated CMS filesystem PVC mode
render_and_validate(
    "cms-filesystem-pvc",
    value_files=[ci_values],
    inline_overrides={
        "portal": {"enabled": True},
        "remoteAsset": {"enabled": True},
        "storage": {
            "persistence": {
                "cms": {"backend": "filesystem", "size": "10Gi"},
            }
        },
    },
    expected_files=("storage.jsonnet", "frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet", "portal.jsonnet", "asset.jsonnet"),
)

# 4. Dedicated CMS raw block-device PVC mode (both inMemory and file KLM)
render_and_validate(
    "cms-block-device-pvc",
    value_files=[ci_values],
    inline_overrides={
        "storage": {
            "persistence": {
                "cms": {"backend": "blockDevice", "blockDevice": {"size": "10Gi", "keyLocationMap": "inMemory"}},
            }
        },
    },
)
render_and_validate(
    "cms-block-device-file-klm",
    value_files=[ci_values],
    inline_overrides={
        "storage": {
            "persistence": {
                "cms": {
                    "backend": "blockDevice",
                    "blockDevice": {"size": "10Gi", "keyLocationMap": "file"},
                },
            }
        },
    },
)

# 5. Raw CAS with persistent file-backed KLM + sharedCas CMS
raw_file_configs = render_and_validate(
    "raw-cas-file-klm-shared-cms",
    value_files=[ci_values],
    inline_overrides={
        "storage": {
            "persistence": {
                "cas": {"backend": "blockDevice", "blockDevice": {"keyLocationMap": "file"}},
                "cms": {"backend": "sharedCas"},
            }
        },
    },
)
raw_cas = raw_file_configs["storage.jsonnet"]["contentAddressableStorageServer"]["contentAddressableStorage"]
assert raw_cas["chunkStorage"]["local"]["keyLocationMap"]["onBlockDevice"]["file"]["path"] == "/storage-cas-meta/cdc-v1/keys.db"
assert raw_cas["chunkMappingStorage"]["local"]["keyLocationMap"]["onBlockDevice"]["file"]["path"] == "/storage-cas-meta/cdc-v1/cms-keys.db"
assert raw_cas["chunkMappingStorage"]["local"]["persistent"]["stateDirectoryPath"] == "/storage-cas-meta/cdc-v1/cms_persistent_state"

# 6. Raw CAS without a filesystem mount uses the actual in-memory CMS fallback.
# cas.enabled/ac.enabled are not chart settings: the old "in-memory" scenario
# set those ignored keys and only retested the default filesystem configuration.
memory_configs = render_and_validate(
    "raw-cas-in-memory-cms",
    value_files=[ci_values],
    inline_overrides={
        "storage": {
            "persistence": {
                "cas": {"backend": "blockDevice", "blockDevice": {"keyLocationMap": "inMemory"}},
                "cms": {"backend": "sharedCas", "keyLocationMap": {"type": "inMemory"}},
            }
        },
    },
)
cas = memory_configs["storage.jsonnet"]["contentAddressableStorageServer"]["contentAddressableStorage"]
assert cas["chunkStorage"]["local"]["blocksOnBlockDevice"]["source"]["devicePath"] == "/dev/bb/cas"
cms = cas["chunkMappingStorage"]["local"]
assert "blocksInMemory" in cms and "blocksOnBlockDevice" not in cms, cms
assert "inMemory" in cms["keyLocationMap"] and "persistent" not in cms, cms

# Assert persistence on evaluated stores, not just strings in a manifest. These
# cases deliberately omit the persistent overlay and all KLM selectors so a
# default regression (including a volatile shared CMS) cannot hide behind one.
def storage_stores(configs):
    storage = configs["storage.jsonnet"]
    cas = storage["contentAddressableStorageServer"]["contentAddressableStorage"]
    stores = {
        "cas": cas["chunkStorage"]["local"],
        "cms": cas["chunkMappingStorage"]["local"],
        "ac": storage["actionCache"]["backend"]["local"],
    }
    for name, field in (("iscc", "initialSizeClassCache"), ("fsac", "fileSystemAccessCache")):
        if field in storage:
            stores[name] = storage[field]["backend"]["local"]
    return stores


def assert_persistent_stores(configs):
    stores = storage_stores(configs)
    assert set(stores) == {"cas", "cms", "ac", "iscc", "fsac"}, stores.keys()
    for name, store in stores.items():
        assert "onBlockDevice" in store["keyLocationMap"], (name, store)
        assert "persistent" in store and "blocksOnBlockDevice" in store, (name, store)
        assert "blocksInMemory" not in store, (name, store)


for mode in ("pvc", "hostPath"):
    for dedicated_cms in (False, True):
        persistence = {"mode": mode}
        names = ["cas", "ac", "iscc", "fsac"]
        if dedicated_cms:
            names.append("cms")
        for name in names:
            store = {"backend": "blockDevice"}
            if name in ("iscc", "fsac"):
                store["enabled"] = True
            if mode == "hostPath":
                store["blockDevice"] = {
                    "hostPath": {"devicePath": f"/dev/ephemeral/{name}"},
                    "metadata": {"hostPath": {"path": f"/mnt/buildbarn/{name}-meta"}},
                }
            persistence[name] = store
        if mode == "hostPath":
            persistence["blockDevice"] = {"allowHostPath": True}
        overrides = {"storage": {"persistence": persistence}}
        label = f"persistent-raw-defaults-{mode}-{'dedicated' if dedicated_cms else 'shared'}-cms"
        rendered = render_and_validate(label, value_files=[ci_values], inline_overrides=overrides)
        assert_persistent_stores(rendered)

        # The actual opt-out file must remove checkpoint recovery from every
        # store, and does not require metadata paths even on node-local devices.
        if mode == "hostPath":
            for name in names:
                del persistence[name]["blockDevice"]["metadata"]
        ephemeral = render_and_validate(
            f"ephemeral-{label}",
            value_files=[ci_values, repo_root / "custom-values/buildbarn-values-ephemeral.yaml"],
            inline_overrides=overrides,
        )
        for name, store in storage_stores(ephemeral).items():
            assert "inMemory" in store["keyLocationMap"], (name, store)
            assert "persistent" not in store, (name, store)

filesystem = render_and_validate(
    "persistent-filesystem-defaults-all-stores",
    value_files=[ci_values],
    inline_overrides={"storage": {"persistence": {"iscc": {"enabled": True}, "fsac": {"enabled": True}}}},
)
assert_persistent_stores(filesystem)

# 7. Frontend existenceCaching=false branches (with and without readCache)
render_and_validate(
    "frontend-no-existence-cache-readcache",
    value_files=[ci_values],
    inline_overrides={
        "frontend": {
            "contentAddressableStorage": {"existenceCaching": {"enabled": False}},
            "readCache": {"enabled": True},
        }
    },
)
render_and_validate(
    "frontend-no-existence-cache-bare",
    value_files=[ci_values],
    inline_overrides={
        "frontend": {
            "contentAddressableStorage": {"existenceCaching": {"enabled": False}},
            "readCache": {"enabled": False},
        }
    },
)

# 8. In-cluster mTLS + tracing + browser internalService=false + actionResultExpiring
render_and_validate(
    "mtls-tracing-browser-fallback",
    value_files=[ci_values],
    inline_overrides={
        "portal": {"enabled": True},
        "remoteAsset": {"enabled": True},
        "tracing": {"enabled": True},
        "frontend": {"internalService": {"enabled": False}},
        "config": {"actionCache": {"actionResultExpiring": {"enabled": True}}},
        "security": {
            "grpcMtls": {
                "enabled": True,
                "certificateAuthorities": "-----BEGIN CERTIFICATE-----\nZmFrZQ==\n-----END CERTIFICATE-----\n",
            }
        },
    },
    expected_files=("storage.jsonnet", "frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet", "portal.jsonnet", "asset.jsonnet"),
)

# 9. Every custom-values/buildbarn-values*.yaml file (standalone + documented overlay)
custom_files = sorted((repo_root / "custom-values").glob("buildbarn-values*.yaml"))
assert custom_files, "expected at least one custom-values/buildbarn-values*.yaml file"
for cf in custom_files:
    render_and_validate(cf.name, value_files=[cf])
base_values = repo_root / "custom-values" / "buildbarn-values.yaml"
ssd_overlay = repo_root / "custom-values" / "buildbarn-values-local-ssd-block.yaml"
ha_overlay = repo_root / "custom-values" / "buildbarn-values-ha.yaml"
if base_values.exists() and ha_overlay.exists():
    # The HA overlay goes last on an existing install; it must keep the
    # operator's shard count rather than reset it.
    with tempfile.TemporaryDirectory() as tmpdir:
        ten_shards = pathlib.Path(tmpdir) / "ten-shards.yaml"
        ten_shards.write_text(yaml.safe_dump({"storage": {"replicas": 10}}))
        layered = [base_values, ten_shards, ha_overlay]
        ten = render_and_validate(
            "overlay-buildbarn-values+ten-shards+ha", value_files=layered,
            scheduler_registry=fork_registry,
        )
        cmd = ["helm", "template", "buildbarn", str(chart), "--namespace", "buildbarn"]
        for vf in layered:
            cmd.extend(["-f", str(vf)])
        rendered = subprocess.check_output(cmd, text=True)
    storage_replicas = [
        obj["spec"]["replicas"] for obj in yaml.safe_load_all(rendered)
        if obj and obj.get("kind") == "StatefulSet" and obj["metadata"]["name"] == "storage"
    ]
    assert storage_replicas == [10], storage_replicas
    assert "failureDomain" in ten["storage.jsonnet"], "the HA overlay enables replication with a failure domain"
    shards = {m for m in json.dumps(ten["frontend.jsonnet"]).split('"') if m.startswith("storage-") and ".storage" in m}
    assert len(shards) == 10, sorted(shards)
    print("PASS HA overlay keeps ten shards")
if base_values.exists() and ssd_overlay.exists():
    render_and_validate("overlay-buildbarn-values+local-ssd-block", value_files=[base_values, ssd_overlay])

# With the fork-only features off, every config parses as stock Buildbarn's:
# explicitly off, and because the scheduler image is stock.
for label, overrides in [
    ("features-off", {
        "storage": {"replication": {"enabled": False}},
        "scheduler": {"configurationReloadInterval": "", "handover": {"enabled": False}},
    }),
    ("stock-scheduler-image", {"images": {"scheduler": {
        "repository": "ghcr.io/buildbarn/bb-scheduler", "tag": "20261113T075319Z-f22e022", "digest": "",
    }}}),
]:
    render_and_validate(label, value_files=[ci_values], inline_overrides=overrides, stock_schema=True)

# 10. Validate all supported combinations against the pinned CDC fork schema.
# Parsing against the upstream descriptor would reject the fork-only fields;
# checking only Jsonnet syntax previously missed CDC data under the legacy CAS.
for reload_enabled, handover_enabled in [(True, False), (False, True), (True, True)]:
    label = f"fork-reload-{reload_enabled}-handover-{handover_enabled}"
    configs = render_and_validate(
        label,
        value_files=[ci_values],
        inline_overrides={
            # One copy, so that only the scheduler's own fork fields remain.
            "storage": {"replication": {"enabled": False}},
            "images": {"scheduler": {"repository": "example.com/bb-scheduler"}},
            "scheduler": {
                "configurationReloadInterval": "30s" if reload_enabled else "",
                "handover": {
                    "enabled": handover_enabled,
                    "cdcCompatibleFork": True,
                    "coordinator": {"image": {
                        "repository": "example.com/bb-scheduler-coordinator", "tag": "test",
                    }},
                },
            },
        },
        scheduler_registry=fork_registry,
    )
    scheduler = configs["scheduler.jsonnet"]
    assert "legacyContentAddressableStorage" not in scheduler, scheduler
    assert "deprecatedPortalUrl" in scheduler, scheduler
    assert {"chunkStorage", "chunkMappingStorage", "cdcParameterCache"} <= set(scheduler["contentAddressableStorage"])
    assert ("configurationReloadInterval" in scheduler) == reload_enabled
    assert ("handoverGrpcServers" in scheduler) == handover_enabled
    assert ("coordinator" in scheduler) == handover_enabled
    # The stock image must continue rejecting these features: the fixture is
    # deliberately specific to the fork, not a permissive replacement schema.
    expect_invalid(
        label + "-not-upstream", "buildbarn.configuration.bb_scheduler.ApplicationConfiguration",
        scheduler, "configurationReloadInterval" if reload_enabled else "coordinator",
    )

# Background learning is part of upstream's scheduler schema, so it has to
# parse for the stock image as well as the fork. Evaluating the config also
# shows that the fields land on the queue with size classes to learn about,
# by default and not when the limit is 0.
size_class_platform = [{"name": "pool", "value": "sizeclass"}]
for label, scheduler_values, registry in [
    ("background-learning-stock-scheduler", {"configurationReloadInterval": ""}, None),
    ("background-learning-fork-scheduler", {
        "configurationReloadInterval": "30s", "handover": {"cdcCompatibleFork": True},
    }, fork_registry),
]:
    single_class_queue = {"platform": {"properties": [{"name": "pool", "value": "single"}]}, "sizeClasses": [0]}
    for variant, analysis, learning in [
        ("", {"enabled": True, "maximumQueuedBackgroundLearningOperations": 1000}, {
            "maximumQueuedBackgroundLearningOperations": 1000,
            "backgroundLearningOperationPriority": 0,
        }),
        ("-default", {}, {
            "maximumQueuedBackgroundLearningOperations": 1000,
            "backgroundLearningOperationPriority": 0,
        }),
        ("-off", {"maximumQueuedBackgroundLearningOperations": 0}, {}),
    ]:
        scheduler = render_and_validate(
            label + variant,
            value_files=[ci_values],
            inline_overrides={
                "images": {"scheduler": {"repository": "example.com/bb-scheduler"}},
                "scheduler": {
                    **scheduler_values,
                    "sizeClassAnalysis": analysis,
                    "predeclaredPlatformQueues": [
                        {"platform": size_class_platform, "sizeClasses": [1, 2]},
                        {"platform": [{"name": "pool", "value": "single"}], "sizeClasses": [0]},
                    ],
                },
            },
            scheduler_registry=registry,
        )["scheduler.jsonnet"]
        assert scheduler["predeclaredPlatformQueues"] == [
            {"platform": {"properties": size_class_platform}, "sizeClasses": [1, 2], **learning},
            single_class_queue,
        ], scheduler["predeclaredPlatformQueues"]
        assert "feedbackDriven" in scheduler["actionRouter"]["simple"]["initialSizeClassAnalyzer"]

persistent_platform = [{"name": "pool", "value": "persistent-workers"}]
persistent_queues = [
    {"platform": persistent_platform, "sizeClasses": [0]},
    {"instanceNamePrefix": "tenant", "platform": persistent_platform, "sizeClasses": [0]},
]
# Only the fork's scheduler can tell which actions use a persistent worker.
scheduler = render_and_validate(
    "persistent-workers-scheduler",
    value_files=[ci_values],
    inline_overrides={
        "images": {"scheduler": {"repository": "example.com/bb-scheduler"}},
        "persistentWorkers": {"enabled": True},
        "scheduler": {"predeclaredPlatformQueues": persistent_queues},
    },
    scheduler_registry=fork_registry,
)["scheduler.jsonnet"]
expect_invalid(
    "persistent-workers-on-stock-scheduler", "buildbarn.configuration.bb_scheduler.ApplicationConfiguration",
    scheduler, "platformPropertyPresence",
)

# Pools for a container image compare the platform without the properties that
# Bazel adds, which takes the fork's scheduler from v1.2.1-beta.2.
image_platform = [{"name": "container-image", "value": "docker://registry.example.com/build/ubuntu:24.04"}]
per_image = render_and_validate(
    "persistent-worker-pools-scheduler",
    value_files=[ci_values],
    inline_overrides={
        "images": {"scheduler": {"repository": "example.com/bb-scheduler", "tag": "test"}},
        "persistentWorkers": {"enabled": True, "pools": [
            {"platform": image_platform, "pool": "persistent-workers-ubuntu24-04"},
            {"instanceNamePrefix": "tenant", "platform": image_platform, "pool": "tenant-persistent"},
        ]},
        "scheduler": {"predeclaredPlatformQueues": persistent_queues},
    },
    scheduler_registry=fork_registry,
)["scheduler.jsonnet"]
router = per_image["actionRouter"]["platformPropertyPresence"]["presentActionRouter"]["demultiplexing"]
assert router["defaultActionRouter"] == scheduler["actionRouter"]["platformPropertyPresence"]["presentActionRouter"]
expect_invalid(
    "stripping-without-base", "buildbarn.configuration.scheduler.PlatformKeyExtractorConfiguration",
    {"stripping": {"propertyName": "persistentWorkerKey"}}, "propertyName", registry=fork_registry,
)

# The published pool has to advertise what the scheduler sends it.
pool = yaml.safe_load((
    repo_root / "custom-values/rbeworkers/optional/persistent-workers/worker-persistent.yaml"
).read_text())["spec"]
generated = pool["config"]["generated"]
route = scheduler["actionRouter"]["platformPropertyPresence"]["presentActionRouter"]["simple"]
assert route["platformKeyExtractor"]["static"]["properties"] == generated["platformProperties"] == persistent_platform
assert "persistentWorkers" in generated and "instanceNamePrefix" not in generated
assert "query" not in pool["autoscaling"]["prometheus"], "the operator generates the query for the pool's queue"
assert pool["autoscaling"]["prometheus"]["threshold"] == str(generated["concurrency"])
print("PASS persistent worker pool matches the scheduler's route")

# 11. Storage keepalive: the client keepalive on every shard client and the
# enforcement policy on the storage listener must parse.
keepalive = {"time": "10s", "timeout": "5s", "permitWithoutStream": True}
policy = {"minTime": "5s", "permitWithoutStream": True}
configs = render_and_validate(
    "storage-keepalive",
    value_files=[ci_values],
    inline_overrides={
        "portal": {"enabled": True},
        "remoteAsset": {"enabled": True},
        "storage": {"grpcServers": {"keepaliveEnforcementPolicy": policy}, "grpcClient": {"keepalive": keepalive}},
    },
    expected_files=("storage.jsonnet", "frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet", "portal.jsonnet", "asset.jsonnet"),
)
assert configs["storage.jsonnet"]["grpcServers"][0]["keepaliveEnforcementPolicy"] == policy, configs["storage.jsonnet"]["grpcServers"]


def shard_clients(value):
    if isinstance(value, dict):
        if "sharding" in value:
            for shard in value["sharding"]["shards"].values():
                yield shard["backend"]["grpc"]["client"]
        for child in value.values():
            yield from shard_clients(child)
    elif isinstance(value, list):
        for child in value:
            yield from shard_clients(child)


for filename in ("frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet", "portal.jsonnet", "asset.jsonnet"):
    clients = list(shard_clients(configs[filename]))
    assert clients and all(client.get("keepalive") == keepalive for client in clients), (filename, clients)

# 12. storage.sharding hook: each component's extra fields reach that
# component's sharding blocks only (frontend and workers here, with different
# values) and nothing else changes. The stock schema rejects the extra field,
# which is why only components on images that know it may have an entry.
with tempfile.TemporaryDirectory() as tmpdir:
    tmpdir = pathlib.Path(tmpdir)
    override_path = tmpdir / "overrides.yaml"
    override_path.write_text(yaml.safe_dump({"storage": {"sharding": {
        "extraConfig": {"frontend": {"replicationFactor": 2}, "worker": {"replicationFactor": 3}},
    }}}))
    output = subprocess.check_output(
        ["helm", "template", "buildbarn", str(chart), "--namespace", "buildbarn", "-f", str(ci_values), "-f", str(override_path)],
        text=True,
    )
    config_maps = {
        obj["metadata"]["name"]: obj["data"]
        for obj in yaml.safe_load_all(output)
        if obj and obj.get("kind") == "ConfigMap"
    }
    ext_vars = {"SERVICE_NAME": "bb-service", "K8S_LOCAL_NODE_IP": "10.0.0.2", "POD_NAMESPACE": "buildbarn"}

    def evaluate(config_map, filename):
        directory = tmpdir / config_map
        directory.mkdir(exist_ok=True)
        for name, content in config_maps[config_map].items():
            (directory / name).write_text(content)
        return json.loads(_jsonnet.evaluate_file(str(directory / filename), ext_vars=ext_vars))

    def sharding_blocks(value):
        if isinstance(value, dict):
            if "sharding" in value:
                yield value["sharding"]
            for child in value.values():
                yield from sharding_blocks(child)
        elif isinstance(value, list):
            for child in value:
                yield from sharding_blocks(child)

    def without_extra(value):
        if isinstance(value, dict):
            return {k: without_extra(v) for k, v in value.items() if k != "replicationFactor"}
        if isinstance(value, list):
            return [without_extra(v) for v in value]
        return value

    frontend = evaluate("buildbarn-config", "frontend.jsonnet")
    browser = evaluate("buildbarn-config", "browser.jsonnet")
    worker_common = evaluate("buildbarn-worker-config", "common.libsonnet")
    for label, value, expected in (("frontend", frontend, 2), ("worker", worker_common["blobstore"], 3), ("browser", browser, None)):
        blocks = list(sharding_blocks(value))
        assert blocks and all(block.get("replicationFactor") == expected for block in blocks), (label, blocks)
    assert "chunkCache" in worker_common["blobstore"]["contentAddressableStorage"], "worker chunk cache lost behind the sharding hook"
    validate_message(CONFIG_SPECS["frontend.jsonnet"][0], without_extra(frontend), cdc_registry, "sharding-hook:frontend")
    expect_invalid("sharding-hook-not-upstream", CONFIG_SPECS["frontend.jsonnet"][0], frontend, "replicationFactor")
print("PASS storage-sharding-hook: frontend and workers only")


# 13. Storage pods restart only for storage settings. The server keepalive
# policy is in storage.jsonnet and must change the storage pods' config
# checksum; the client keepalive and the sharding extras change only the
# clients' side of common.libsonnet and must not, or turning them on restarts
# every storage shard.
def storage_checksum(overrides):
    with tempfile.TemporaryDirectory() as tmpdir:
        override_path = pathlib.Path(tmpdir) / "overrides.yaml"
        override_path.write_text(yaml.safe_dump(overrides))
        output = subprocess.check_output(
            ["helm", "template", "buildbarn", str(chart), "--namespace", "buildbarn", "-f", str(ci_values), "-f", str(override_path)],
            text=True,
        )
    statefulsets = [
        obj for obj in yaml.safe_load_all(output)
        if obj and obj.get("kind") == "StatefulSet" and obj["metadata"]["name"] == "storage"
    ]
    assert len(statefulsets) == 1, [obj["metadata"]["name"] for obj in statefulsets]
    return statefulsets[0]["spec"]["template"]["metadata"]["annotations"]["checksum/config"]


one_copy = {"replication": {"enabled": False}}
server_only = {"storage": {**one_copy, "grpcServers": {"keepaliveEnforcementPolicy": policy}}}
with_clients = {"storage": {
    **one_copy,
    "grpcServers": {"keepaliveEnforcementPolicy": policy},
    "grpcClient": {"keepalive": keepalive},
    "sharding": {"extraConfig": {"frontend": {"replicationFactor": 2}, "worker": {"replicationFactor": 2}}},
}}
assert storage_checksum({"storage": one_copy}) != storage_checksum(server_only), "the server keepalive policy must restart storage"
assert storage_checksum(server_only) == storage_checksum(with_clients), "client-only settings must not restart storage"
print("PASS storage-checksum: server policy restarts storage, client settings do not")

# 14. storage.replication: the listed components, and only those, keep two
# copies; frontends alone repair; every shard is asked for its failure domain
# with the client settings of its own backend; and storage pods get their peers.
# Without the fork's fields, every file still matches the stock schema. The
# fork's own binaries check the fields themselves; this fixture cannot.
fork_images = {"images": {
    name: {"repository": f"registry.example/fork/{image}", "tag": "20261215T142201Z-68a2ce6"}
    for name, image in (("storage", "bb-storage"), ("scheduler", "bb-scheduler"), ("worker", "bb-worker"), ("runnerInstaller", "bb-runner-installer"))
}}
# Reload and handover, on by default with a fork scheduler, are fork-only too;
# turn both off so only the replication fields differ from the stock schema.
replicated = {**fork_images, "scheduler": {"configurationReloadInterval": "", "handover": {"enabled": False}}, "storage": {
    "replicas": 4,
    "replication": {"enabled": True},
    "grpcServers": {"keepaliveEnforcementPolicy": policy},
    "grpcClient": {"keepalive": keepalive},
}}


def render_replicated(overrides, pod_name="storage-2"):
    with tempfile.TemporaryDirectory() as tmpdir:
        tmpdir = pathlib.Path(tmpdir)
        (tmpdir / "overrides.yaml").write_text(yaml.safe_dump(overrides))
        output = subprocess.check_output(
            ["helm", "template", "buildbarn", str(chart), "--namespace", "buildbarn", "-f", str(ci_values), "-f", str(tmpdir / "overrides.yaml")],
            text=True,
        )
        evaluated = {}
        for obj in yaml.safe_load_all(output):
            if not obj or obj.get("kind") != "ConfigMap" or obj["metadata"]["name"] not in ("buildbarn-config", "buildbarn-worker-config"):
                continue
            directory = tmpdir / obj["metadata"]["name"]
            directory.mkdir()
            for name, content in obj["data"].items():
                (directory / name).write_text(content)
            for name in obj["data"]:
                if name in CONFIG_SPECS or obj["metadata"]["name"] == "buildbarn-worker-config" and name == "common.libsonnet":
                    evaluated["worker" if name == "common.libsonnet" else name] = json.loads(_jsonnet.evaluate_file(
                        str(directory / name),
                        ext_vars={
                            "POD_NAME": pod_name, "FAILURE_DOMAIN": "zone-a", "POD_IP": "10.0.0.1",
                            "POD_NAMESPACE": "buildbarn", "K8S_LOCAL_NODE_IP": "10.0.0.2", "SERVICE_NAME": "bb-service",
                            "DB_CONNECTION_STRING": "postgres://buildbarn:secret@postgres:5432/buildbarn",
                            "BROWSER_OAUTH2_CLIENT_SECRET": "secret",
                        },
                    ))
        return evaluated


configs = render_replicated(replicated)
addresses = {str(i): f"storage-{i}.storage.buildbarn:8981" for i in range(4)}
for name, repairs in (("frontend.jsonnet", True), ("scheduler.jsonnet", False), ("worker", False)):
    blocks = list(sharding_blocks(configs[name]))
    assert blocks, name
    for block in blocks:
        assert block["replication"]["backendTimeout"] == "5s", (name, block)
        assert block["replication"].get("repair") == (
            {"maximumQueueSize": 100000, "concurrency": 16, "maximumConcurrencyPerShard": 4} if repairs else None
        ), (name, block)
        for key, shard in block["shards"].items():
            assert shard["failureDomain"] == {"grpc": shard["backend"]["grpc"]["client"]}, (name, key, shard)
            assert shard["backend"]["grpc"]["client"] == {"address": addresses[key], "keepalive": keepalive}, (name, key, shard)
assert "chunkCache" in configs["worker"]["blobstore"]["contentAddressableStorage"], "worker chunk cache lost behind replication"
for block in sharding_blocks(configs["browser.jsonnet"]):
    assert "replication" not in block and all("failureDomain" not in shard for shard in block["shards"].values()), block

storage = configs["storage.jsonnet"]
assert storage["failureDomain"] == "zone-a"
assert storage["peers"] == {
    "self": "2",
    "shards": {key: {"address": address, "keepalive": keepalive} for key, address in addresses.items()},
}, storage["peers"]
assert render_replicated(replicated, "storage-12")["storage.jsonnet"]["peers"]["self"] == "12"
for name, store in storage_stores(configs).items():
    assert store["persistent"]["minimumEpochInterval"] == "60s", (name, store)
for name, store in storage_stores(defaults).items():
    assert store["persistent"]["minimumEpochInterval"] == "60s", (name, store)
for name, store in storage_stores(one_copy_full).items():
    assert store["persistent"]["minimumEpochInterval"] == "300s", (name, store)
for name in ("storage.jsonnet", "frontend.jsonnet", "scheduler.jsonnet", "browser.jsonnet"):
    fqn, registry = CONFIG_SPECS[name]
    validate_message(fqn, without_replication(configs[name]), registry, f"replication:{name}")
    if name != "browser.jsonnet":
        try:
            validate_message(fqn, configs[name], registry, f"replication-not-upstream:{name}")
        except AssertionError:
            pass
        else:
            raise AssertionError(f"{name}: the stock schema accepted the replication settings")

undomained = render_replicated({**replicated, "storage": {**replicated["storage"], "failureDomain": {"source": "none"}}})
assert "failureDomain" not in undomained["storage.jsonnet"] and "peers" in undomained["storage.jsonnet"]
for block in sharding_blocks(undomained["frontend.jsonnet"]):
    assert "replication" in block and all("failureDomain" not in shard for shard in block["shards"].values()), block

# Turning replication on restarts storage once. Which components use it, and
# their limits, then don't.
checksum = storage_checksum(replicated)
assert checksum != storage_checksum({**fork_images, "storage": {**replicated["storage"], "replication": {"enabled": False}}})
without_peer_keepalive = {**replicated["storage"], "grpcClient": {"keepalive": False}}
for mode in ("full", "storage-only"):
    ring = {**replicated, "deploymentMode": mode}
    assert storage_checksum(ring) != storage_checksum({**ring, "storage": without_peer_keepalive}), (
        f"changing peer keepalive must restart {mode} storage"
    )
for change in ({"components": ["frontend"]}, {"backendTimeout": "2s"}, {"repair": None}):
    changed = {**replicated, "storage": {**replicated["storage"], "replication": {"enabled": True, **change}}}
    assert storage_checksum(changed) == checksum, change
print("PASS storage-replication: two copies in the listed components, peers in storage")

# Repair settings belong to the frontend. All other workloads, including the
# worker pool ConfigMap watched by the operator, must stay identical.
def render_repair_settings(repair):
    values = {
        **replicated,
        "persistentWorkers": {"enabled": True},
        "storage": {**replicated["storage"], "replication": {"enabled": True, "repair": repair}},
    }
    output = subprocess.check_output(
        ["helm", "template", "buildbarn", str(chart), "--namespace", "buildbarn", "-f", str(ci_values), "-f", "-"],
        input=yaml.safe_dump(values), text=True,
    )
    return {(obj["kind"], obj["metadata"]["name"]): obj for obj in yaml.safe_load_all(output) if obj}


before = render_repair_settings(None)
after = render_repair_settings({"concurrency": 8, "maximumQueueSize": 1000, "maximumConcurrencyPerShard": 2})
main_config = ("ConfigMap", "buildbarn-config")
assert set(before) == set(after)
assert {key for key in before if before[key] != after[key]} == {main_config, ("Deployment", "frontend")}
assert {name for name, value in before[main_config]["data"].items() if after[main_config]["data"][name] != value} == {"frontend.jsonnet"}
print("PASS storage-replication: changing frontend repair rolls only the frontend")

# 15. Remote authentication, with the authorizers from the README. Only the
# in-cluster port skips authentication, and frontend-grpc never targets it.
readme = (chart / "README.md").read_text().split("### Authentication with your own service", 1)[1]
remote_auth = yaml.safe_load(readme.split("```yaml\n", 1)[1].split("```", 1)[0])
remote_auth["browser"] = {"oauth2Proxy": {"enabled": True}}
configs = render_and_validate("remote-authentication", value_files=[ci_values], inline_overrides=remote_auth)
internal, clients = configs["frontend.jsonnet"]["grpcServers"]
assert internal["listenAddresses"] == [":8979"], internal
assert internal["authenticationPolicy"] == {"allow": {"private": {"internal": True}}}, internal
assert clients["listenAddresses"] == [":8980", ":50081"], clients
assert list(clients["authenticationPolicy"]) == ["remote"], clients
for authorizer in ("getAuthorizer", "putAuthorizer"):
    assert "jmespathExpression" in configs["frontend.jsonnet"]["actionCache"][authorizer], authorizer
print("PASS remote-authentication: only the in-cluster port skips authentication")

remote_auth["browser"] = {"replicas": 0}
remote_auth["frontend"]["internalService"] = {"enabled": False}
configs = render_and_validate("remote-authentication-only", value_files=[ci_values], inline_overrides=remote_auth)
policies = [list(server["authenticationPolicy"]) for server in configs["frontend.jsonnet"]["grpcServers"]]
assert policies == [["remote"]], policies
print("PASS remote-authentication-only: no port skips authentication without the internal Service")

# 16. Hermetiq API keys next to the identity provider's tokens (docs/api-keys.md),
# with the Entra and Okta starter values.
guide = (repo_root / "docs" / "api-keys.md").read_text().split("## Accept keys in Buildbarn", 1)[1]
api_keys = yaml.safe_load(guide.split("```yaml\n", 1)[1].split("```", 1)[0])
key_scopes = {
    "full": ["write:bep", "read:cache", "write:cache", "exec:rbe"],
    "read-only": ["write:bep", "read:cache", "write:cas"],
}
for name, anonymous in (("entra", False), ("okta", True)):
    label = f"api-keys-{name}"
    configs = render_and_validate(
        label, value_files=[base_values, repo_root / "custom-values" / f"buildbarn-values-{name}.yaml"], inline_overrides=api_keys,
    )
    frontend = configs["frontend.jsonnet"]
    clients = frontend["grpcServers"][-1]
    assert clients["listenAddresses"] == [":8980"], clients
    policies = clients["authenticationPolicy"]["any"]["policies"]
    assert [list(policy)[0] for policy in policies] == ["jwt", "remote"] + ["allow"] * anonymous, policies
    assert policies[1]["remote"]["headers"] == ["x-hermetiq-api-key"], policies

    def permits(authorizer, metadata):
        if "allow" in authorizer:
            return True
        return bool(jmespath.search(authorizer["jmespathExpression"]["expression"], {"authenticationMetadata": {"private": metadata}}))

    cas, ac = frontend["contentAddressableStorageServer"], frontend["actionCache"]
    for key, scopes in key_scopes.items():
        full = key == "full"
        for what, authorizer, expected in (
            ("CAS get", cas["getAuthorizer"], True),
            ("CAS find missing", cas["findMissingAuthorizer"], True),
            ("CAS put", cas["putAuthorizer"], True),
            ("AC get", ac["getAuthorizer"], True),
            ("AC put", ac["putAuthorizer"], full),
            ("execute", frontend["executeAuthorizer"], full),
        ):
            assert permits(authorizer, {"project": "p", "scopes": scopes}) == expected, (label, key, what)
            if what in ("CAS put", "AC put", "execute"):
                assert not permits(authorizer, {}), (label, "no permission", what)
    print(f"PASS {label}: keys get their own permissions beside provider tokens")

print("All Buildbarn Jsonnet configurations validated against protobuf descriptors.")
PY
