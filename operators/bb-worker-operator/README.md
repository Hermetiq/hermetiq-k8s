# BB Worker Operator

The operator reconciles each `RbeWorker` into a Buildbarn worker Deployment,
its generated configuration, and an optional KEDA autoscaler.
With a trusted BuildQueueState endpoint configured, it also reconciles
[manual replacement requests](../../charts/bb-worker-operator/README.md#drain-and-replace-a-worker)
and reports progress in each `RbeWorkerReplacement` status.

See the [Helm chart guide](../../charts/bb-worker-operator/README.md) for
installation, upgrades, pool configuration, and troubleshooting.

## Development

Run these commands from `operators/bb-worker-operator` with the Go version in
[`go.mod`](go.mod). Make installs tools and envtest binaries in `bin/`.

```sh
make lint-config lint
make check-crd test build
```

The controller builds to `bin/manager`. Unit tests use a local API server
and etcd. Add the `e2e` label to an operator PR to run the Kind suite in
Buildkite.

### API changes

Edit the types and markers in [api/v1](api/v1/), then regenerate and commit
both CRD copies. `make check-crd` compares them with a fresh schema.

```sh
make manifests generate
cp config/crd/bases/bb.hermetiq.com_*.yaml ../../charts/bb-worker-operator/crds/
make check-crd
```

### Runner network installer

With Docker, run `make test-runner-network-kernel` and `make runner-installer-image`.
The [installer Dockerfile](Dockerfile.runner-installer) pins the upstream runner.
To match a different worker build, set `UPSTREAM_RUNNER_INSTALLER` to its
installer image with both tag and index digest. Run
`python3 test/runnernetwork/smoke.py --help` for the local integration test.

## Image releases

Buildkite publishes a private controller image on untagged `main` builds.
Tag a commit on `main` with `bb-worker-operator-image-vX.Y.Z` to publish and
sign the controller and runner network installer. The signing job uploads
`artifacts/release-images.json` and `artifacts/image-digests.txt` for pinning
verified digests. Reserve `bb-worker-operator-vX.Y.Z` for the Helm chart.

## License

[Apache 2.0](LICENSE). The [ScaledObject fixture](config/test/keda_scaledobjects.yaml)
uses the [KEDA 2.19.0 chart](https://github.com/kedacore/charts/tree/v2.19.0/keda)
under [Apache 2.0](https://github.com/kedacore/charts/blob/v2.19.0/LICENSE)
with Helm directives removed for envtest.
