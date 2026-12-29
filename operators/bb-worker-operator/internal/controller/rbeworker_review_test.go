/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/intstr"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

func TestCustomDockerSocketPathInDindMode(t *testing.T) {
	worker := generatedWorker("worker-custom-dind", "buildbarn")
	worker.Spec.Docker = bbv1.DockerSpec{
		Mode:          bbv1.DockerModeDind,
		SocketPath:    "/run/docker/custom.sock",
		PreloadImages: []string{"alpine:3.20"},
		Dind: &bbv1.DindSpec{
			Image: "docker:27-dind",
			ExtraVolumeMounts: []corev1.VolumeMount{
				{Name: "custom-certs", MountPath: "/etc/docker/certs.d", ReadOnly: true},
			},
		},
	}

	dindContainers := dindContainer(worker)
	if len(dindContainers) != 1 {
		t.Fatalf("dindContainer count = %d, want 1", len(dindContainers))
	}
	dind := dindContainers[0]
	if dind.RestartPolicy == nil || *dind.RestartPolicy != corev1.ContainerRestartPolicyAlways {
		t.Errorf("dind restartPolicy = %v, want Always (native sidecar)", dind.RestartPolicy)
	}
	if !sliceContains(dind.Args, "--host=unix:///run/docker/custom.sock") {
		t.Fatalf("dind args = %v, want --host=unix:///run/docker/custom.sock", dind.Args)
	}
	if got := envValue(dind, dockerHostEnvName); got != "unix:///run/docker/custom.sock" {
		t.Errorf("dind DOCKER_HOST env = %q, want unix:///run/docker/custom.sock", got)
	}
	if dind.Lifecycle == nil || dind.Lifecycle.PostStart == nil || dind.Lifecycle.PostStart.Exec == nil {
		t.Fatal("dind postStart hook is nil")
	}
	postStartScript := strings.Join(dind.Lifecycle.PostStart.Exec.Command, " ")
	if !strings.Contains(postStartScript, "[ -S '/run/docker/custom.sock' ]") {
		t.Errorf("dind postStart script does not wait for custom socket path: %s", postStartScript)
	}
	if got := volumeMountPath(dind.VolumeMounts, volumeDockerSock); got != "/run/docker" {
		t.Errorf("dind docker-sock mountPath = %q, want /run/docker", got)
	}
	if got := volumeMountPath(dind.VolumeMounts, "custom-certs"); got != "/etc/docker/certs.d" {
		t.Errorf("dind custom-certs mountPath = %q, want /etc/docker/certs.d", got)
	}

	runner := runnerContainer(
		worker,
		resolvedConfig{runnerConfigPath: configArgPath(runnerJSONNet)},
		"/worker",
		"/storage-worker-cas",
		true,
	)
	if got := volumeMountPath(runner.VolumeMounts, volumeDockerSock); got != "/run/docker" {
		t.Errorf("runner docker-sock mountPath = %q, want /run/docker", got)
	}
	if len(runner.Command) != 3 || !strings.Contains(runner.Command[2], "[ -S '/run/docker/custom.sock' ]") {
		t.Errorf("runner command = %v, want wait for /run/docker/custom.sock", runner.Command)
	}

	cfg := evalWorkerJsonnet(t, worker, false)
	env := extractRunnerEnvironmentVariables(t, cfg)
	if env[dockerHostEnvName] != "unix:///run/docker/custom.sock" {
		t.Errorf("DOCKER_HOST = %v, want unix:///run/docker/custom.sock", env[dockerHostEnvName])
	}
	if env["TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE"] != "/run/docker/custom.sock" {
		t.Errorf("TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE = %v, want /run/docker/custom.sock", env["TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE"])
	}
}

func TestCustomStoragePathsTimeoutAndSchedulerInGeneratedJsonnet(t *testing.T) {
	worker := generatedWorker("worker-custom-paths", "buildbarn")
	worker.Spec.Storage.WorkerMountPath = "/mnt/bb-worker/"
	worker.Spec.Storage.CASMountPath = "/mnt/bb-cas/"
	worker.Spec.Config.Generated.SchedulerAddress = "custom-scheduler.buildbarn.svc:8983"
	worker.Spec.Config.Generated.DefaultExecutionTimeout = "2700s"
	worker.Spec.Config.Generated.MaximumExecutionTimeout = "7200s"

	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
	if err != nil {
		t.Fatalf("renderGeneratedConfig: %v", err)
	}
	data[commonLibsonnetKey] = stubCommonLibsonnet(false)
	extVars := defaultTestExtVars()

	workerCfg := evalRenderedJsonnet(t, data, extVars, workerJSONNet)
	scheduler, ok := workerCfg["scheduler"].(map[string]any)
	if !ok || scheduler["address"] != "custom-scheduler.buildbarn.svc:8983" {
		t.Errorf("scheduler = %#v, want address custom-scheduler.buildbarn.svc:8983", workerCfg["scheduler"])
	}
	stateDir, found, err := unstructured.NestedString(
		workerCfg,
		"blobstore", "contentAddressableStorage", "chunkStorage", "readCaching", "fast", "local", "persistent", "stateDirectoryPath",
	)
	if err != nil || !found || stateDir != "/mnt/bb-cas/persistent_state" {
		t.Errorf("stateDirectoryPath = %q (found=%v, err=%v), want /mnt/bb-cas/persistent_state", stateDir, found, err)
	}

	buildDirs, ok := workerCfg["buildDirectories"].([]any)
	if !ok || len(buildDirs) != 1 {
		t.Fatalf("buildDirectories = %#v", workerCfg["buildDirectories"])
	}
	buildDir0 := buildDirs[0].(map[string]any)
	nativeDir, ok := buildDir0["native"].(map[string]any)
	if !ok {
		t.Fatalf("buildDirectories[0].native = %#v", buildDir0)
	}
	if nativeDir["buildDirectoryPath"] != "/mnt/bb-worker/build" {
		t.Errorf("buildDirectoryPath = %v, want /mnt/bb-worker/build", nativeDir["buildDirectoryPath"])
	}
	if nativeDir["cacheDirectoryPath"] != "/mnt/bb-worker/cache" {
		t.Errorf("cacheDirectoryPath = %v, want /mnt/bb-worker/cache", nativeDir["cacheDirectoryPath"])
	}
	runners, ok := buildDir0["runners"].([]any)
	if !ok || len(runners) != 1 {
		t.Fatalf("runners = %#v", buildDir0["runners"])
	}
	runnerMap := runners[0].(map[string]any)
	if runnerMap["defaultExecutionTimeout"] != "2700s" {
		t.Errorf("defaultExecutionTimeout = %v, want 2700s", runnerMap["defaultExecutionTimeout"])
	}
	if runnerMap["maximumExecutionTimeout"] != "7200s" {
		t.Errorf("maximumExecutionTimeout = %v, want 7200s", runnerMap["maximumExecutionTimeout"])
	}
	endpoint, ok := runnerMap["endpoint"].(map[string]any)
	if !ok || endpoint["address"] != "unix:///mnt/bb-worker/runner" {
		t.Errorf("runner endpoint = %#v, want unix:///mnt/bb-worker/runner", endpoint)
	}

	runnerCfg := evalRenderedJsonnet(t, data, extVars, runnerJSONNet)
	if runnerCfg["buildDirectoryPath"] != "/mnt/bb-worker/build" {
		t.Errorf("runner buildDirectoryPath = %v, want /mnt/bb-worker/build", runnerCfg["buildDirectoryPath"])
	}
	runnerServers, ok := runnerCfg["grpcServers"].([]any)
	if !ok || len(runnerServers) != 1 {
		t.Fatalf("runner grpcServers = %#v", runnerCfg["grpcServers"])
	}
	if !reflect.DeepEqual(runnerServers[0].(map[string]any)["listenPaths"], []any{"/mnt/bb-worker/runner"}) {
		t.Errorf("runner listenPaths = %#v, want [/mnt/bb-worker/runner]", runnerServers[0])
	}
}

func TestSchedulerFallbackFromCommonLibsonnet(t *testing.T) {
	worker := generatedWorker("worker-common-scheduler", "buildbarn")
	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
	if err != nil {
		t.Fatalf("renderGeneratedConfig: %v", err)
	}
	commonWithScheduler := strings.TrimSuffix(stubCommonLibsonnet(false), "}\n") +
		"  scheduler: { address: 'scheduler-from-common:8983' },\n}\n"
	data[commonLibsonnetKey] = commonWithScheduler

	workerCfg := evalRenderedJsonnet(t, data, defaultTestExtVars(), workerJSONNet)
	scheduler, ok := workerCfg["scheduler"].(map[string]any)
	if !ok || scheduler["address"] != "scheduler-from-common:8983" {
		t.Errorf("scheduler = %#v, want scheduler-from-common:8983", workerCfg["scheduler"])
	}
}

func TestValidateRbeWorkerSpecHardening(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*bbv1.RbeWorker)
		wantErr string
	}{
		{
			name: "neither generated nor files config set",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated = nil
				w.Spec.Config.Files = nil
			},
			wantErr: "Either config.generated or config.files is required",
		},
		{
			name: "both generated and files config set",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Files = &bbv1.FilesConfigSpec{ConfigMapName: "cm"}
			},
			wantErr: "exactly one of spec.config.generated or spec.config.files is required",
		},
		{
			name: "relative workerMountPath",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.WorkerMountPath = "worker/relative"
			},
			wantErr: "spec.storage.workerMountPath must be an absolute path other than /",
		},
		{
			name: "root casMountPath",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.CASMountPath = "/"
			},
			wantErr: "spec.storage.casMountPath must be an absolute path other than /",
		},
		{
			name: "top-level socketPath without parent directory",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Docker.SocketPath = "/docker.sock"
			},
			wantErr: "spec.docker.socketPath must be an absolute file path inside a directory",
		},
		{
			name: "socketPath with trailing slash",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Docker.SocketPath = "/var/run/docker.sock/"
			},
			wantErr: "spec.docker.socketPath must be an absolute file path inside a directory",
		},
		{
			name: "workerMountPath and casMountPath resolve to same path",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.WorkerMountPath = "/mnt/shared"
				w.Spec.Storage.CASMountPath = "/mnt/shared/"
			},
			wantErr: "spec.storage.workerMountPath and spec.storage.casMountPath must not resolve to the same path",
		},
		{
			name: "workerMountPath collides with /config",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.WorkerMountPath = "/config"
			},
			wantErr: "spec.storage.workerMountPath must not collide with reserved mount path \"/config\"",
		},
		{
			name: "casMountPath collides with /bb",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Storage.CASMountPath = "/bb"
			},
			wantErr: "spec.storage.casMountPath must not collide with reserved mount path \"/bb\"",
		},
		{
			name: "invalid defaultExecutionTimeout duration",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.DefaultExecutionTimeout = "30m"
			},
			wantErr: "spec.config.generated.defaultExecutionTimeout must be a valid protobuf duration in seconds",
		},
		{
			name: "invalid maximumExecutionTimeout duration",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.MaximumExecutionTimeout = "invalid"
			},
			wantErr: "spec.config.generated.maximumExecutionTimeout must be a valid protobuf duration in seconds",
		},
		{
			name: "commonItems path collides with generated workerConfigPath",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.WorkerConfigPath = "custom-worker.jsonnet"
				w.Spec.Config.Generated.CommonItems = []corev1.KeyToPath{
					{Key: commonLibsonnetKey, Path: commonLibsonnetKey},
					{Key: "extra", Path: "custom-worker.jsonnet"},
				}
			},
			wantErr: "spec.config.generated.commonItems path \"custom-worker.jsonnet\" must not collide with generated worker or runner config path",
		},
		{
			name: "files mode with identical workerConfigPath and runnerConfigPath",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated = nil
				w.Spec.Config.Files = &bbv1.FilesConfigSpec{
					ConfigMapName:    "cm",
					WorkerConfigPath: "/config/same.jsonnet",
					RunnerConfigPath: "same.jsonnet",
				}
			},
			wantErr: "spec.config.files.workerConfigPath and spec.config.files.runnerConfigPath must not resolve to the same file",
		},
		{
			name: "config path outside /config",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.WorkerConfigPath = "/etc/passwd"
			},
			wantErr: "must be relative to /config or start with /config/",
		},
		{
			name: "config path with traversal",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.RunnerConfigPath = "../runner.jsonnet"
			},
			wantErr: "must resolve to a file name directly under /config",
		},
		{
			name: "files mode with autoscaling enabled and empty prometheus query",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated = nil
				w.Spec.Config.Files = &bbv1.FilesConfigSpec{
					ConfigMapName:    "cm",
					WorkerConfigPath: workerJSONNet,
					RunnerConfigPath: runnerJSONNet,
				}
				w.Spec.Autoscaling = &bbv1.AutoscalingSpec{
					Enabled: true,
					Prometheus: bbv1.PrometheusAutoscalingSpec{
						ServerAddress: victoriaMetricsAddress,
					},
				}
			},
			wantErr: "spec.autoscaling.prometheus.query is required when platformProperties are not configured",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			worker := generatedWorker("worker-validate", "buildbarn")
			tc.mutate(worker)
			err := validateRbeWorkerSpec(worker, SpecPolicy{})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestNewDeploymentPodAndContainerFields(t *testing.T) {
	worker := generatedWorker("worker-new-fields", "buildbarn")
	minReady := int32(15)
	revHistory := int32(5)
	progressDeadline := int32(900)
	shareProc := true
	ndots := "2"

	worker.Spec.Strategy = &appsv1.DeploymentStrategy{
		Type: appsv1.RecreateDeploymentStrategyType,
	}
	worker.Spec.MinReadySeconds = &minReady
	worker.Spec.RevisionHistoryLimit = &revHistory
	worker.Spec.ProgressDeadlineSeconds = &progressDeadline

	worker.Spec.Pod.DNSPolicy = corev1.DNSClusterFirstWithHostNet
	worker.Spec.Pod.DNSConfig = &corev1.PodDNSConfig{
		Nameservers: []string{"1.1.1.1"},
		Options:     []corev1.PodDNSConfigOption{{Name: "ndots", Value: &ndots}},
	}
	worker.Spec.Pod.HostAliases = []corev1.HostAlias{
		{IP: "10.0.0.10", Hostnames: []string{"scheduler.internal"}},
	}
	worker.Spec.Pod.ShareProcessNamespace = &shareProc

	probe := &corev1.Probe{
		HTTPGet: &corev1.HTTPGetAction{
			Path: "/-/healthy",
			Port: intstr.FromInt32(9980),
		},
	}
	lifecycle := &corev1.Lifecycle{
		PreStop: &corev1.LifecycleHandler{
			Exec: &corev1.ExecAction{Command: []string{"/bin/sh", "-c", "sleep 5"}},
		},
	}
	worker.Spec.Worker.LivenessProbe = probe
	worker.Spec.Worker.ReadinessProbe = probe
	worker.Spec.Worker.StartupProbe = probe
	worker.Spec.Worker.Lifecycle = lifecycle
	worker.Spec.Runner.LivenessProbe = probe
	worker.Spec.Runner.Lifecycle = lifecycle

	deployment := buildDeployment(worker, resolvedConfig{
		workerConfigPath: configArgPath(workerJSONNet),
		runnerConfigPath: configArgPath(runnerJSONNet),
	})

	if deployment.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType {
		t.Errorf("Strategy.Type = %v, want Recreate", deployment.Spec.Strategy.Type)
	}
	if deployment.Spec.MinReadySeconds != 15 {
		t.Errorf("MinReadySeconds = %d, want 15", deployment.Spec.MinReadySeconds)
	}
	if deployment.Spec.RevisionHistoryLimit == nil || *deployment.Spec.RevisionHistoryLimit != 5 {
		t.Errorf("RevisionHistoryLimit = %v, want 5", deployment.Spec.RevisionHistoryLimit)
	}
	if deployment.Spec.ProgressDeadlineSeconds == nil || *deployment.Spec.ProgressDeadlineSeconds != 900 {
		t.Errorf("ProgressDeadlineSeconds = %v, want 900", deployment.Spec.ProgressDeadlineSeconds)
	}

	podSpec := deployment.Spec.Template.Spec
	if podSpec.DNSPolicy != corev1.DNSClusterFirstWithHostNet {
		t.Errorf("DNSPolicy = %v, want ClusterFirstWithHostNet", podSpec.DNSPolicy)
	}
	if podSpec.DNSConfig == nil || !reflect.DeepEqual(podSpec.DNSConfig.Nameservers, []string{"1.1.1.1"}) {
		t.Errorf("DNSConfig = %#v, want nameserver 1.1.1.1", podSpec.DNSConfig)
	}
	if len(podSpec.HostAliases) != 1 || podSpec.HostAliases[0].IP != "10.0.0.10" {
		t.Errorf("HostAliases = %#v, want 10.0.0.10", podSpec.HostAliases)
	}
	podSpec.HostAliases[0].Hostnames[0] = "mutated.internal"
	if worker.Spec.Pod.HostAliases[0].Hostnames[0] != "scheduler.internal" {
		t.Errorf("HostAliases Hostnames slice was not deep-copied: got %q", worker.Spec.Pod.HostAliases[0].Hostnames[0])
	}
	if podSpec.ShareProcessNamespace == nil || !*podSpec.ShareProcessNamespace {
		t.Errorf("ShareProcessNamespace = %v, want true", podSpec.ShareProcessNamespace)
	}

	wc := containerNamed(deployment, workerName)
	if wc.LivenessProbe == nil || wc.ReadinessProbe == nil || wc.StartupProbe == nil || wc.Lifecycle == nil {
		t.Errorf("worker container probes/lifecycle not wired: %#v", wc)
	}
	rc := containerNamed(deployment, "runner")
	if rc.LivenessProbe == nil || rc.Lifecycle == nil {
		t.Errorf("runner container probes/lifecycle not wired: %#v", rc)
	}
}

func TestNewPrometheusAutoscalingFields(t *testing.T) {
	worker := generatedWorker("worker-prom-fields", "buildbarn")
	useCached := true
	worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
	worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
		Enabled: true,
		Prometheus: bbv1.PrometheusAutoscalingSpec{
			ServerAddress:       victoriaMetricsAddress,
			ActivationThreshold: "2",
			AuthenticationRef: &bbv1.KEDAAuthenticationRef{
				Name: "prom-auth",
				Kind: "ClusterTriggerAuthentication",
			},
			UseCachedMetrics: &useCached,
			ExtraMetadata: map[string]string{
				"unsafeSsl":   "true",
				"customParam": "val",
			},
		},
	}

	specMap, err := scaledObjectSpec(worker)
	if err != nil {
		t.Fatalf("scaledObjectSpec: %v", err)
	}
	triggers, found, err := unstructured.NestedSlice(specMap, "triggers")
	if err != nil || !found || len(triggers) != 1 {
		t.Fatalf("triggers = %#v, found=%v, err=%v", triggers, found, err)
	}
	promTrigger := triggers[0].(map[string]any)
	if promTrigger["useCachedMetrics"] != true {
		t.Errorf("useCachedMetrics = %v, want true", promTrigger["useCachedMetrics"])
	}
	authRef, ok := promTrigger["authenticationRef"].(map[string]any)
	if !ok || authRef["name"] != "prom-auth" || authRef["kind"] != "ClusterTriggerAuthentication" {
		t.Errorf("authenticationRef = %#v, want prom-auth/ClusterTriggerAuthentication", promTrigger["authenticationRef"])
	}
	metaMap := promTrigger[metadataKey].(map[string]any)
	if metaMap["activationThreshold"] != "2" {
		t.Errorf("activationThreshold = %v, want 2", metaMap["activationThreshold"])
	}
	if metaMap["unsafeSsl"] != "true" || metaMap["customParam"] != "val" {
		t.Errorf("extraMetadata not merged: %#v", metaMap)
	}
}

func defaultTestExtVars() map[string]string {
	return map[string]string{
		"POD_NAME":          "pod-1",
		"NODE_" + "NAME":    "node-1",
		bbcalAddressEnvName: "",
	}
}

func volumeMountPath(mounts []corev1.VolumeMount, name string) string {
	for _, m := range mounts {
		if m.Name == name {
			return m.MountPath
		}
	}
	return ""
}

func sliceContains(items []string, target string) bool {
	return slices.Contains(items, target)
}

func extractRunnerEnvironmentVariables(t *testing.T, workerCfg map[string]any) map[string]any {
	t.Helper()
	buildDirs, ok := workerCfg["buildDirectories"].([]any)
	if !ok || len(buildDirs) == 0 {
		t.Fatalf("buildDirectories = %#v", workerCfg["buildDirectories"])
	}
	runners, ok := buildDirs[0].(map[string]any)["runners"].([]any)
	if !ok || len(runners) == 0 {
		t.Fatalf("runners = %#v", buildDirs[0])
	}
	env, ok := runners[0].(map[string]any)["environmentVariables"].(map[string]any)
	if !ok {
		t.Fatalf("environmentVariables = %#v", runners[0])
	}
	return env
}
