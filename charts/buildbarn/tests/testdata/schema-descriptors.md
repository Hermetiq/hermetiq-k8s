# Buildbarn configuration schema fixtures

`../config_schema_test.sh` uses the official Python protobuf JSON parser with
unknown-field rejection. Its checksums pin these fixtures and the fork source.
The fixtures describe accepted protobuf JSON; they do not establish binary
startup, disk-format compatibility, or successful scheduler handover.

## Upstream application descriptors

The two descriptor sets match the schemas used by the application
configuration validator. Do not edit their serialized fields to make a chart
test pass. The checked-in files have these SHA-256 checksums:

| Fixture | SHA-256 |
| --- | --- |
| `buildbarn_descriptors.pb` | `3c7760bcddbc0516efdfc33f667a5e2c2382e461dac91713d87bfdeeaab60aa0` |
| `buildbarn_descriptors_cdc.pb` | `e08e0b969d71f8dd41f52063de2e252a9ac77c85a5e3681d62109ab20f73b5b4` |

The CDC snapshot corresponds to these Buildbarn application revisions:

| Application | Commit |
| --- | --- |
| bb-storage | `8d2acac49b3b17bad8dade297ef98847685d3699` |
| bb-remote-execution | `f22e022dfa042a91c6cd4b57efd537d2fbb75ffb` |
| bb-portal | `a40873368f235611d83f33690e994ef7d7d9fd04` |
| bb-remote-asset | `e72be5ead773d2e1b836ca818d769ff306b1598f` |

The chart ships bb-storage image `20261118T120531Z-06739f2`, two commits after the
fixture's `8d2acac` (`f76066c` and `06739f2`). Neither commit changes a
configuration proto, so the fixture still describes the shipped binary's schema.

The legacy snapshot (`buildbarn_descriptors.pb`) is retained for `bb-browser`
(built from `bb-browser` commit `ee35c54d5cecfc7a763870fe2187c93fa47aaf85`;
the pinned `bb-browser` image
`6d856c8` uses the same `ApplicationConfiguration` schema). When refreshing a
base fixture, copy it from the configuration validator's reviewed release,
update its Buildbarn revisions and SHA-256 here and in `config_schema_test.sh`, then
run the full matrix.

## CDC fork scheduler descriptor

`bb_scheduler_fork.proto` is the unmodified scheduler configuration source from
[Hermetiq/bb-remote-execution commit `9f75e926d1d1eaf19ff470e9a5863f895cf19d47`](https://github.com/Hermetiq/bb-remote-execution/blob/9f75e926d1d1eaf19ff470e9a5863f895cf19d47/pkg/proto/configuration/bb_scheduler/bb_scheduler.proto).
It uses the CDC `content_addressable_storage` field and includes configuration
reload, handover listeners, and coordinator configuration. Its license is in
`bb_scheduler_fork.LICENSE`.

`scheduler_routing_fork.proto` is the unmodified routing configuration source that
it imports, from
[commit `93c004e7c7bd919aaa594cfaff342c6dbc0590ce`](https://github.com/Hermetiq/bb-remote-execution/blob/93c004e7c7bd919aaa594cfaff342c6dbc0590ce/pkg/proto/configuration/scheduler/scheduler.proto).
It adds the routers and keys that `persistentWorkers` uses.

`scheduler_fork_descriptors.pb` compiles both sources against the other imports
from the pinned CDC descriptor above. This keeps the fork feature contract separate from
the stock image's schema: tests also verify that stock schemas reject the fork
fields. A deployment still needs an actual CDC-capable fork image; this fixture
is not a claim about an arbitrary image selected by the user.

Regenerate from the repository root in a Python environment with
`grpcio-tools==1.78.0` (libprotoc 31.1):

```python
import pathlib
import tempfile
from grpc_tools import protoc

fixtures = pathlib.Path("charts/buildbarn/tests/testdata")
prefix = "github.com/buildbarn/bb-remote-execution/pkg/proto/configuration/"
sources = {
    prefix + "bb_scheduler/bb_scheduler.proto": "bb_scheduler_fork.proto",
    prefix + "scheduler/scheduler.proto": "scheduler_routing_fork.proto",
}
with tempfile.TemporaryDirectory() as directory:
    for name, fixture in sources.items():
        source = pathlib.Path(directory) / name
        source.parent.mkdir(parents=True)
        source.write_bytes((fixtures / fixture).read_bytes())
    assert protoc.main([
        "protoc", "-I" + directory,
        "--descriptor_set_in=" + str(fixtures / "buildbarn_descriptors_cdc.pb"),
        "--include_imports",
        "--descriptor_set_out=" + str(fixtures / "scheduler_fork_descriptors.pb"),
        *sources,
    ]) == 0
```

An intentional fork update must change the source commit, source file, generated
descriptor, and their checksums together. Keep all negative parser controls and
all three reload/handover combinations when updating the fixture.

## Fork worker and runner descriptor

`bb_worker_fork.proto` and `bb_runner_fork.proto` are the unmodified worker and
runner configuration sources from
[Hermetiq/bb-remote-execution commit `a6fb1a91fbb23d429b6da75b31598cbb7fac903b`](https://github.com/Hermetiq/bb-remote-execution/tree/a6fb1a91fbb23d429b6da75b31598cbb7fac903b/pkg/proto/configuration),
under the license in `bb_scheduler_fork.LICENSE`. They add the persistent
worker settings that `persistentWorkers` renders. `worker_fork_descriptors.pb`
compiles both against the pinned CDC descriptor. The tests also check that the
stock schema rejects them.

Regenerate it like the scheduler descriptor, with both sources and
`worker_fork_descriptors.pb` as the output.
