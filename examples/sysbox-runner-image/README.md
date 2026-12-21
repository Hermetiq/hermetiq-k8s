# Sysbox Buildbarn runner image

This is an example runner image for the `worker-testcontainers-sysbox` RbeWorker
pool. It adapts EngFlow's Sysbox guidance to the worker operator's runner model: Docker
runs inside the runner container, the image includes Buildbarn's `bb_runner`,
and the image entrypoint starts `dockerd` before execing `/bb/bb_runner`.

The worker operator's regular pods install `bb_runner` with a
`bb-runner-installer` init container. The Sysbox pod does not:
`runtimeClassName` applies to every container in the pod, and the runner image
is the only place that needs `bb_runner`. Baking it into this image keeps the
Sysbox pod simple and avoids running an extra installer container under the
Sysbox runtime.

Build and push the image to a registry reachable by your cluster:

```bash
docker build --platform linux/amd64 -t <registry>/buildbarn-sysbox-runner:latest examples/sysbox-runner-image
docker push <registry>/buildbarn-sysbox-runner:latest
```

The Dockerfile copies `bb_runner` out of a runner-installer image at build time,
by default the one the Buildbarn chart 1.2.0 workers use (Hermetiq's
`bb-runner-installer:v1.2.0-beta.1`). `bb_runner` must come from the same
release as your workers: an older one can't read their run requests, and every
action fails with `Failed to run command: Insufficient number of command
arguments`. Rebuild the image whenever you upgrade the workers, with the
`runnerInstallerImage` from your `buildbarn-worker-config` ConfigMap:

```bash
kubectl -n hermetiq get configmap buildbarn-worker-config \
  -o jsonpath='{.data.runnerInstallerImage}'
docker build --platform linux/amd64 \
  --build-arg RUNNER_INSTALLER_IMAGE=<runnerInstallerImage> \
  -t <registry>/buildbarn-sysbox-runner:latest \
  examples/sysbox-runner-image
```

Then configure `custom-values/rbeworkers/optional/testcontainers-sysbox/worker-testcontainers-sysbox.yaml`:

```yaml
images:
  runner: <registry>/buildbarn-sysbox-runner:latest

docker:
  mode: sysbox
  sysbox:
    runtimeClassName: sysbox-runc
    hostUsers: false
```

The Kubernetes node pool must have Sysbox installed, and the cluster must expose
a `RuntimeClass` named `sysbox-runc`. On Kubernetes 1.33+ with containerd 2,
Sysbox v0.7 also requires Kubernetes user namespaces (`hostUsers: false`) and
containerd 2.0.5 or newer.

The `RbeWorker` example does not select Sysbox nodes by label or tolerate
node-pool taints. Configure scheduling on the RuntimeClass or add a
`spec.pod.nodeSelector` and matching tolerations in your environment overlay
before applying it. See [worker pod scheduling](../../custom-values/rbeworkers/README.md#pod-scheduling).

```yaml
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: sysbox-runc
handler: sysbox-runc
```

The operator passes `spec.docker.preloadImages` to the entrypoint as
`BUILDBARN_PRELOAD_IMAGES`. Do not use a `SYSBOX_` prefix for application
settings: Sysbox reserves that namespace for its own runtime options and
rejects unknown names before the container starts.

After deployment, verify Docker is alive inside the runner:

```bash
kubectl -n hermetiq exec -it deploy/worker-testcontainers-sysbox -c runner -- docker info
```
