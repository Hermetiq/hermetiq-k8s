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
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-jsonnet"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	isolatedRunnerCommonLibsonnet = "{ global: { tracing: { backends: [] } } }"
	testShell                     = "/bin/sh"
	testCustomRunner              = "/custom/runner"
	testRunnerConfigPath          = "/config/runner.jsonnet"
	secondBBMountPath             = "/opt/bb"
)

func networkIsolatedWorker() *bbv1.RbeWorker {
	worker := generatedWorker("worker-network", "network-test")
	worker.Spec.Runner.ActionNetwork = &bbv1.ActionNetworkSpec{Mode: bbv1.ActionNetworkLoopbackOnly}
	return worker
}

// evalRunnerConfig evaluates the generated runner config the way bb_runner
// would, with a minimal common.libsonnet.
func evalRunnerConfig(data map[string]string, runnerKey string) (map[string]any, error) {
	files := map[string]jsonnet.Contents{commonLibsonnetKey: jsonnet.MakeContents(isolatedRunnerCommonLibsonnet)}
	for name, body := range data {
		if name != commonLibsonnetKey {
			files[name] = jsonnet.MakeContents(body)
		}
	}
	vm := jsonnet.MakeVM()
	vm.Importer(&jsonnet.MemoryImporter{Data: files})
	out, err := vm.EvaluateAnonymousSnippet(runnerKey, data[runnerKey])
	if err != nil {
		return nil, err
	}
	var config map[string]any
	return config, json.Unmarshal([]byte(out), &config)
}

func renderRunnerConfig(t *testing.T, worker *bbv1.RbeWorker) map[string]any {
	t.Helper()
	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
	if err != nil {
		t.Fatal(err)
	}
	config, err := evalRunnerConfig(data, runnerJSONNet)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestActionNetworkRejectsUnsupportedConfiguration(t *testing.T) {
	const invalidActionUser = "runCommandsAs.userID between 1 and 4294967294"
	tests := []struct {
		name   string
		mutate func(*bbv1.RbeWorker)
		want   string
	}{
		{
			name: "unknown mode",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.ActionNetwork.Mode = "off"
			},
			want: `must be "unrestricted" or "loopback-only"`,
		},
		{
			name: "files config",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated = nil
				w.Spec.Config.Files = &bbv1.FilesConfigSpec{ConfigMapName: "custom-files"}
			},
			want: "requires spec.config.generated",
		},
		{
			name: "installer disabled",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.InstallerEnabled = boolPtr(false)
			},
			want: "requires spec.runner.installerEnabled",
		},
		{
			name: "custom command",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.Command = []string{testShell}
			},
			want: "spec.runner.command or spec.runner.args",
		},
		{
			name: "custom arguments",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.Args = []string{"/custom/config"}
			},
			want: "spec.runner.command or spec.runner.args",
		},
		{
			name: "docker sidecar",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Docker.Mode = bbv1.DockerModeDind
			},
			want: "requires spec.docker.mode disabled",
		},
		{
			name: "sysbox",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Docker.Mode = bbv1.DockerModeSysbox
			},
			want: "requires spec.docker.mode disabled",
		},
		{
			name: "user namespace remaps sockets",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.HostUsers = boolPtr(false)
			},
			want: "spec.pod.hostUsers=false",
		},
		{
			name: "root actions",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 0, GroupID: 0}
			},
			want: invalidActionUser,
		},
		{
			name: "action user the kernel treats as unchanged",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 4294967295, GroupID: 0}
			},
			want: invalidActionUser,
		},
		{
			name: "action group the kernel treats as unchanged",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 1000, GroupID: 4294967295}
			},
			want: "runCommandsAs.groupID between 0 and 4294967294",
		},
		{
			name: "overridden runner template",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.CommonItems = []corev1.KeyToPath{{Key: "override-template", Path: generatedWorkerCommonKey}}
			},
			want: "cannot override worker-common.libsonnet",
		},
		{
			name: "implicit template path",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.CommonItems = []corev1.KeyToPath{{Key: generatedWorkerCommonKey}}
			},
			want: "cannot override worker-common.libsonnet",
		},
		{
			name: "shadowed bootstrap",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: "bootstrap-shadow", MountPath: runnerNetworkBinary}}
			},
			want: "cannot shadow /bb",
		},
		{
			name: "shadowed config",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.CommonItems = nil
				w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: "config-shadow", MountPath: "/config/custom.jsonnet"}}
			},
			want: "cannot shadow /config",
		},
		{
			name: "root mount shadows everything",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: "root-shadow", MountPath: "/"}}
			},
			want: "cannot shadow /bb",
		},
		{
			name: "writable second mount of the launcher volume",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: volumeBB, MountPath: secondBBMountPath}}
			},
			want: `cannot mount the "bb" volume`,
		},
		{
			name: "read-only second mount of the launcher volume",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: volumeBB, MountPath: secondBBMountPath, ReadOnly: true}}
			},
			want: `cannot mount the "bb" volume`,
		},
		{
			name: "worker shares filtered user",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Worker.SecurityContext = &corev1.SecurityContext{RunAsUser: int64Ptr(65534)}
			},
			want: "worker container to use a different UID",
		},
		{
			name: "worker inherits filtered user",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Pod.SecurityContext = &corev1.PodSecurityContext{RunAsUser: int64Ptr(65534)}
			},
			want: "worker container to use a different UID",
		},
		{
			name: "worker shares configured action user",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 1000, GroupID: 1000}
				w.Spec.Worker.SecurityContext = &corev1.SecurityContext{RunAsUser: int64Ptr(1000)}
			},
			want: "different UID from action UID 1000",
		},
		{
			name: "privileged runner",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.SecurityContext = &corev1.SecurityContext{Privileged: boolPtr(true)}
			},
			want: "privileged true",
		},
		{
			name: "runner privilege escalation",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.SecurityContext = &corev1.SecurityContext{AllowPrivilegeEscalation: boolPtr(true)}
			},
			want: "allowPrivilegeEscalation true",
		},
		{
			name: "runner capability outside bootstrap set",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.SecurityContext = &corev1.SecurityContext{
					Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"NET_ADMIN", "SYS_ADMIN"}},
				}
			},
			want: `cannot add capability "SYS_ADMIN"`,
		},
		{
			name: "forged pod policy without isolation",
			mutate: func(w *bbv1.RbeWorker) {
				w.Spec.Runner.ActionNetwork = nil
				w.Spec.Pod.Annotations = map[string]string{actionNetworkAnnotation: string(bbv1.ActionNetworkLoopbackOnly)}
			},
			want: "spec.pod.annotations",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			worker := networkIsolatedWorker()
			tt.mutate(worker)
			expectSpecInvalid(t, validateRbeWorkerSpec(worker, SpecPolicy{}), tt.want)
		})
	}
}

func TestActionNetworkAcceptsSupportedConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*bbv1.RbeWorker)
	}{
		{"default credentials", func(*bbv1.RbeWorker) {}},
		{"configured action user and group", func(w *bbv1.RbeWorker) {
			w.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 1000, GroupID: 1000}
		}},
		{"default action user with another group", func(w *bbv1.RbeWorker) {
			w.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 65534, GroupID: 65534}
		}},
		{"worker as root", func(w *bbv1.RbeWorker) {
			w.Spec.Worker.SecurityContext = &corev1.SecurityContext{RunAsUser: int64Ptr(0)}
		}},
		{"identity fields the operator replaces", func(w *bbv1.RbeWorker) {
			w.Spec.Runner.SecurityContext = &corev1.SecurityContext{
				RunAsUser: int64Ptr(65534), RunAsNonRoot: boolPtr(true), Privileged: boolPtr(false),
				AllowPrivilegeEscalation: boolPtr(false),
				Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{allCapabilities}},
			}
		}},
		{"bootstrap capabilities in either spelling", func(w *bbv1.RbeWorker) {
			w.Spec.Runner.SecurityContext = &corev1.SecurityContext{
				Capabilities: &corev1.Capabilities{Add: []corev1.Capability{"CAP_NET_ADMIN", "kill"}},
			}
		}},
		{"unrelated read-only mount", func(w *bbv1.RbeWorker) {
			w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: "tools", MountPath: "/opt/tools", ReadOnly: true}}
		}},
		{"unrestricted keeps every runner option", func(w *bbv1.RbeWorker) {
			w.Spec.Runner.ActionNetwork.Mode = bbv1.ActionNetworkUnrestricted
			w.Spec.Runner.Command = []string{testCustomRunner}
			w.Spec.Docker = bbv1.DockerSpec{Mode: bbv1.DockerModeDind, Dind: &bbv1.DindSpec{Image: dindImage}}
			w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: volumeBB, MountPath: secondBBMountPath}}
		}},
		{"empty mode means unrestricted", func(w *bbv1.RbeWorker) {
			w.Spec.Runner.ActionNetwork.Mode = ""
			w.Spec.Runner.Command = []string{testCustomRunner}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			worker := networkIsolatedWorker()
			tt.mutate(worker)
			expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
		})
	}
}

func TestActionNetworkGeneratesIsolatedRunnerWithoutChangingWorker(t *testing.T) {
	worker := networkIsolatedWorker()
	worker.Spec.Runner.SecurityContext = &corev1.SecurityContext{
		RunAsUser:              int64Ptr(65534),
		RunAsNonRoot:           boolPtr(true),
		ReadOnlyRootFilesystem: boolPtr(true),
		Capabilities:           &corev1.Capabilities{Drop: []corev1.Capability{allCapabilities}},
	}
	worker.Spec.Config.RolloutOnChange = boolPtr(false)
	worker.Spec.Pod.SecurityContext = &corev1.PodSecurityContext{RunAsUser: int64Ptr(65534)}
	worker.Spec.Worker.SecurityContext = &corev1.SecurityContext{RunAsUser: int64Ptr(0)}
	worker.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 65534, GroupID: 0}
	worker.Spec.Config.Generated.Runner.SetTmpdirEnvironmentVariable = boolPtr(true)
	before := worker.DeepCopy()
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))

	resolved := resolvedConfig{runnerConfigPath: "/config/runner-custom.jsonnet", hash: "config-hash"}
	template := buildPodTemplate(worker, resolved)
	runner := containerFromPod(t, template.Spec.Containers, "runner")
	if !slices.Equal(runner.Command, []string{runnerNetworkBinary}) ||
		!slices.Equal(runner.Args, []string{runnerNetworkUIDFlag, "65534", "--", "/bb/bb_runner", resolved.runnerConfigPath}) {
		t.Fatalf("runner command = %v %v, want static helper around bb_runner", runner.Command, runner.Args)
	}
	security := runner.SecurityContext
	if *security.RunAsUser != 0 || *security.RunAsGroup != 0 || *security.RunAsNonRoot || *security.AllowPrivilegeEscalation || *security.Privileged {
		t.Errorf("runner securityContext = %#v, want root bootstrap without escalation or privileged mode", security)
	}
	if !*security.ReadOnlyRootFilesystem || !slices.Equal(security.Capabilities.Drop, []corev1.Capability{allCapabilities}) ||
		!slices.Equal(security.Capabilities.Add, []corev1.Capability{"NET_ADMIN", "SETPCAP", "SETUID", "SETGID", "KILL"}) {
		t.Errorf("runner securityContext lost read-only filesystem or bounded bootstrap capabilities: %#v", security)
	}
	if len(template.Spec.InitContainers) != 2 || template.Spec.InitContainers[0].Name != "bb-runner-installer" || template.Spec.InitContainers[1].Name != "volume-init" {
		t.Errorf("init containers = %v, want only existing installer and volume init", template.Spec.InitContainers)
	}
	if template.Annotations[actionNetworkAnnotation] != "loopback-only" {
		t.Errorf("template annotations = %v, want the action network marker", template.Annotations)
	}
	if _, exists := template.Annotations[configHashAnnotation]; exists {
		t.Error("rolloutOnChange=false unexpectedly added the config hash")
	}
	baseline := before.DeepCopy()
	baseline.Spec.Runner.ActionNetwork = nil
	baselinePod := buildPodSpec(baseline, resolved)
	if !reflect.DeepEqual(containerFromPod(t, template.Spec.Containers, "worker"), containerFromPod(t, baselinePod.Containers, "worker")) {
		t.Error("action isolation changed the worker container")
	}
	if !reflect.DeepEqual(template.Spec.Volumes, baselinePod.Volumes) || !reflect.DeepEqual(template.Spec.InitContainers, baselinePod.InitContainers) {
		t.Error("action isolation added or changed volumes or init containers")
	}

	config := renderRunnerConfig(t, worker)
	credentials := config["runCommandsAs"].(map[string]any)
	if credentials["userId"] != float64(65534) || credentials["groupId"] != float64(0) {
		t.Errorf("rendered runCommandsAs = %v, want action UID65534/GID0", credentials)
	}
	if config["set_tmpdir_environment_variable"] != true {
		t.Error("action isolation changed the explicit TMPDIR setting")
	}
	if _, ok := config["global"].(map[string]any)["tracing"]; !ok {
		t.Error("action isolation removed runner tracing")
	}
	if !reflect.DeepEqual(worker, before) {
		t.Error("validation or rendering mutated the input RbeWorker")
	}
}

// Without runCommandsAs, bb_runner would start actions as its own UID 0, which
// the launcher's rule does not match: isolation must force the action user.
func TestActionNetworkDefaultsActionCredentials(t *testing.T) {
	worker := networkIsolatedWorker()
	if worker.Spec.Config.Generated.Runner.RunCommandsAs != nil {
		t.Fatal("fixture unexpectedly sets runCommandsAs")
	}
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	credentials, ok := renderRunnerConfig(t, worker)["runCommandsAs"].(map[string]any)
	if !ok || credentials["userId"] != float64(65534) || credentials["groupId"] != float64(0) {
		t.Errorf("rendered runCommandsAs = %v, want the default action UID 65534/GID 0", credentials)
	}
	runner := containerFromPod(t, buildPodSpec(worker, resolvedConfig{runnerConfigPath: testRunnerConfigPath}).Containers, "runner")
	if !slices.Equal(runner.Args[:2], []string{runnerNetworkUIDFlag, "65534"}) {
		t.Errorf("runner args = %v, want the launcher to filter UID 65534", runner.Args)
	}
}

func TestActionNetworkUsesConfiguredActionCredentials(t *testing.T) {
	worker := networkIsolatedWorker()
	worker.Spec.Config.Generated.Runner.RunCommandsAs = &bbv1.RunCommandsAsSpec{UserID: 1000, GroupID: 1001}
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	credentials := renderRunnerConfig(t, worker)["runCommandsAs"].(map[string]any)
	if credentials["userId"] != float64(1000) || credentials["groupId"] != float64(1001) {
		t.Errorf("rendered runCommandsAs = %v, want UID 1000/GID 1001", credentials)
	}
	runner := containerFromPod(t, buildPodSpec(worker, resolvedConfig{runnerConfigPath: testRunnerConfigPath}).Containers, "runner")
	if !slices.Equal(runner.Args, []string{runnerNetworkUIDFlag, "1000", "--", "/bb/bb_runner", testRunnerConfigPath}) {
		t.Errorf("runner args = %v, want the launcher to filter the configured UID 1000", runner.Args)
	}
}

func TestActionNetworkUnsetLeavesRunnerCredentialsUnset(t *testing.T) {
	for _, network := range []*bbv1.ActionNetworkSpec{nil, {Mode: bbv1.ActionNetworkUnrestricted}} {
		worker := generatedWorker("worker-default", "network-test")
		worker.Spec.Runner.ActionNetwork = network
		if _, exists := renderRunnerConfig(t, worker)["runCommandsAs"]; exists {
			t.Errorf("actionNetwork %v rendered runCommandsAs, want the runner's own credentials", network)
		}
	}
}

func containerFromPod(t *testing.T, containers []corev1.Container, name string) corev1.Container {
	t.Helper()
	for _, container := range containers {
		if container.Name == name {
			return container
		}
	}
	t.Fatalf("container %q missing", name)
	return corev1.Container{}
}

func TestActionNetworkDefaultRemainsUnchanged(t *testing.T) {
	worker := generatedWorker("worker-default", "network-test")
	worker.Spec.Runner.Command = []string{testCustomRunner}
	worker.Spec.Runner.Args = []string{"custom-config"}
	worker.Spec.Runner.SecurityContext = &corev1.SecurityContext{RunAsUser: int64Ptr(1000)}
	before := buildPodTemplate(worker, resolvedConfig{})
	worker.Annotations = map[string]string{"example.com/unrelated": "metadata update", actionNetworkAnnotation: "loopback-only"}
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	if got := buildPodTemplate(worker, resolvedConfig{}); !reflect.DeepEqual(got, before) {
		t.Error("RbeWorker annotations changed the default pod template")
	}
	worker.Spec.Runner.ActionNetwork = &bbv1.ActionNetworkSpec{Mode: bbv1.ActionNetworkUnrestricted}
	expectValid(t, validateRbeWorkerSpec(worker, SpecPolicy{}))
	if got := buildPodTemplate(worker, resolvedConfig{}); !reflect.DeepEqual(got, before) {
		t.Error("explicitly unrestricted action networking changed the default pod template")
	}
	if got := actionNetworkPodAnnotations(worker); got != nil {
		t.Errorf("unrestricted action network pod annotations = %v, want nil", got)
	}
}

func TestResolveWorkerImagesRequiresNetworkInstallerForIsolation(t *testing.T) {
	const (
		upstream = "example.com/bb-runner-installer:upstream"
		network  = "example.com/bb-runner-network-installer:variant"
		explicit = "example.com/bb-runner-network-installer:explicit"
	)
	common := func(data map[string]string) *corev1.ConfigMap {
		data[workerImageKey] = "example.com/bb_worker:test"
		return &corev1.ConfigMap{Name: "common", Data: data}
	}
	isolated := networkIsolatedWorker()
	isolated.Spec.Images.RunnerInstaller = ""
	if _, image, err := resolveWorkerImages(isolated, common(map[string]string{runnerInstallerImageKey: upstream, runnerNetworkInstallerImageKey: network})); err != nil || image != network {
		t.Errorf("isolated installer = %q, %v; want the ConfigMap's network installer", image, err)
	}
	_, _, err := resolveWorkerImages(isolated, common(map[string]string{runnerInstallerImageKey: upstream}))
	expectSpecInvalid(t, err, runnerNetworkInstallerImageKey)

	isolated.Spec.Images.RunnerInstaller = explicit
	if _, image, err := resolveWorkerImages(isolated, common(map[string]string{runnerNetworkInstallerImageKey: network})); err != nil || image != explicit {
		t.Errorf("isolated installer = %q, %v; want spec.images.runnerInstaller", image, err)
	}

	unrestricted := generatedWorker("worker-default", "network-test")
	unrestricted.Spec.Images.RunnerInstaller = ""
	if _, image, err := resolveWorkerImages(unrestricted, common(map[string]string{runnerInstallerImageKey: upstream, runnerNetworkInstallerImageKey: network})); err != nil || image != upstream {
		t.Errorf("unrestricted installer = %q, %v; want the ConfigMap's upstream installer", image, err)
	}
}

func TestActionNetworkIsolationRequiresNoOldPods(t *testing.T) {
	rolledOut := &appsv1.Deployment{
		Spec: appsv1.DeploymentSpec{Replicas: int32Ptr(1)},
		Status: appsv1.DeploymentStatus{
			ObservedGeneration: 3, Replicas: 1, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1,
		},
	}
	rolledOut.Generation = 3
	progressDeadlineExceeded := appsv1.DeploymentCondition{
		Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse,
		Reason: "ProgressDeadlineExceeded", Message: `ReplicaSet "worker-abc" has timed out progressing.`,
	}
	tests := []struct {
		name    string
		mutate  func(*appsv1.Deployment)
		want    metav1.ConditionStatus
		reason  string
		message string
	}{
		{"every pod runs the current template", func(*appsv1.Deployment) {}, metav1.ConditionTrue, reasonIsolated, ""},
		{"old generation", func(d *appsv1.Deployment) { d.Status.ObservedGeneration = 2 }, metav1.ConditionFalse, reasonRolloutInProgress, "not observed"},
		{"old ready replica", func(d *appsv1.Deployment) { d.Status.UpdatedReplicas = 0 }, metav1.ConditionFalse, reasonRolloutInProgress, "0 of 1 pods"},
		{"old surge replica", func(d *appsv1.Deployment) { d.Status.Replicas = 2 }, metav1.ConditionFalse, reasonRolloutInProgress, "1 of 2 pods"},
		{"rollout failed with an old pod left", func(d *appsv1.Deployment) {
			d.Status.Replicas = 2
			d.Status.Conditions = []appsv1.DeploymentCondition{progressDeadlineExceeded}
		}, metav1.ConditionFalse, reasonRolloutFailed, "ProgressDeadlineExceeded"},
		{"failure from an earlier generation", func(d *appsv1.Deployment) {
			d.Status.ObservedGeneration = 2
			d.Status.Conditions = []appsv1.DeploymentCondition{progressDeadlineExceeded}
		}, metav1.ConditionFalse, reasonRolloutInProgress, "not observed"},
		// Pods of the current template that are still starting cannot run
		// actions before the launcher installs the policy, so scale-up and
		// unavailable new pods are capacity concerns, not isolation ones.
		{"scale-up pods still starting", func(d *appsv1.Deployment) {
			d.Spec.Replicas = int32Ptr(4)
			d.Status.Replicas, d.Status.UpdatedReplicas, d.Status.UnavailableReplicas = 4, 4, 3
		}, metav1.ConditionTrue, reasonIsolated, ""},
		{"new replica not ready", func(d *appsv1.Deployment) { d.Status.ReadyReplicas = 0 }, metav1.ConditionTrue, reasonIsolated, ""},
		{"new replica not available", func(d *appsv1.Deployment) { d.Status.AvailableReplicas = 0 }, metav1.ConditionTrue, reasonIsolated, ""},
		{"scaled to zero", func(d *appsv1.Deployment) {
			d.Spec.Replicas = int32Ptr(0)
			d.Status.Replicas, d.Status.UpdatedReplicas, d.Status.ReadyReplicas, d.Status.AvailableReplicas = 0, 0, 0, 0
		}, metav1.ConditionTrue, reasonIsolated, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deployment := rolledOut.DeepCopy()
			tt.mutate(deployment)
			got := actionNetworkIsolation(deployment)
			if got.status != tt.want || got.reason != tt.reason {
				t.Errorf("isolation = %+v, want %s/%s", got, tt.want, tt.reason)
			}
			if tt.message != "" && !strings.Contains(got.message, tt.message) {
				t.Errorf("isolation message = %q, want substring %q", got.message, tt.message)
			}
		})
	}
}

var _ = Describe("RbeWorker action network isolation", func() {
	var (
		ctx       context.Context
		namespace string
	)
	BeforeEach(func() {
		ctx = context.Background()
		namespace = fmt.Sprintf("rbeworker-network-%d", time.Now().UnixNano())
		Expect(k8sClient.Create(ctx, &corev1.Namespace{Name: namespace})).To(Succeed())
		DeferCleanup(func() {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &corev1.Namespace{Name: namespace}))).To(Succeed())
		})
	})

	updateWorker := func(key types.NamespacedName, mutate func(*bbv1.RbeWorker)) {
		Eventually(func() error {
			worker := &bbv1.RbeWorker{}
			if err := k8sClient.Get(ctx, key, worker); err != nil {
				return err
			}
			mutate(worker)
			return k8sClient.Update(ctx, worker)
		}, watchTimeout).Should(Succeed())
	}
	setDeploymentStatus := func(key types.NamespacedName, status func(*appsv1.Deployment) appsv1.DeploymentStatus) {
		Eventually(func() error {
			deployment := &appsv1.Deployment{}
			if err := k8sClient.Get(ctx, key, deployment); err != nil {
				return err
			}
			deployment.Status = status(deployment)
			return k8sClient.Status().Update(ctx, deployment)
		}, watchTimeout).Should(Succeed())
	}
	rolledOut := func(replicas, available int32) func(*appsv1.Deployment) appsv1.DeploymentStatus {
		return func(d *appsv1.Deployment) appsv1.DeploymentStatus {
			return appsv1.DeploymentStatus{
				ObservedGeneration: d.Generation, Replicas: replicas, UpdatedReplicas: replicas,
				ReadyReplicas: available, AvailableReplicas: available,
			}
		}
	}
	expectCondition := func(key types.NamespacedName, conditionType string, status metav1.ConditionStatus, reason string) {
		Eventually(func(g Gomega) {
			worker := &bbv1.RbeWorker{}
			g.Expect(k8sClient.Get(ctx, key, worker)).To(Succeed())
			condition := meta.FindStatusCondition(worker.Status.Conditions, conditionType)
			g.Expect(condition).NotTo(BeNil())
			g.Expect(condition.Status).To(Equal(status), "%s: %s", condition.Reason, condition.Message)
			g.Expect(condition.Reason).To(Equal(reason), condition.Message)
			g.Expect(condition.ObservedGeneration).To(Equal(worker.Generation))
		}, watchTimeout).Should(Succeed())
	}

	It("rolls out isolation, reports it separately from capacity and restores the original template", func() {
		DeferCleanup(startManager(namespace))
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-network-watch", namespace)
		worker.Spec.Replicas = int32Ptr(1)
		worker.Spec.Config.RolloutOnChange = boolPtr(false)
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		key := types.NamespacedName{Name: worker.Name, Namespace: namespace}
		deployment := &appsv1.Deployment{}
		Eventually(func() error { return k8sClient.Get(ctx, key, deployment) }, watchTimeout).Should(Succeed())
		initialTemplate := deployment.Spec.Template.DeepCopy()
		setDeploymentStatus(key, rolledOut(1, 1))
		expectCondition(key, conditionReady, metav1.ConditionTrue, "Ready")
		initialGeneration := getWorker(ctx, namespace, worker.Name).Generation

		updateWorker(key, func(w *bbv1.RbeWorker) {
			w.Spec.Runner.ActionNetwork = &bbv1.ActionNetworkSpec{Mode: bbv1.ActionNetworkLoopbackOnly}
		})
		Expect(getWorker(ctx, namespace, worker.Name).Generation).To(BeNumerically(">", initialGeneration))
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, key, deployment)).To(Succeed())
			runner := containerNamed(deployment, "runner")
			g.Expect(runner.Command).To(Equal([]string{runnerNetworkBinary}))
			g.Expect(runner.Args[:2]).To(Equal([]string{runnerNetworkUIDFlag, "65534"}))
			g.Expect(*runner.SecurityContext.RunAsUser).To(BeZero())
			g.Expect(deployment.Spec.Template.Annotations).To(HaveKeyWithValue(actionNetworkAnnotation, "loopback-only"))
			g.Expect(deployment.Spec.Template.Annotations).NotTo(HaveKey(configHashAnnotation))

			// The fixture leaves runCommandsAs unset; the generated config
			// must still start actions as the filtered UID.
			configMap := &corev1.ConfigMap{}
			g.Expect(k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name + "-config", Namespace: namespace}, configMap)).To(Succeed())
			runnerKey := configItemPath(fmt.Sprintf("%s/runner-%s.jsonnet", configMountPath, worker.Name))
			config, err := evalRunnerConfig(configMap.Data, runnerKey)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(config).To(HaveKeyWithValue("runCommandsAs", map[string]any{"userId": float64(65534), "groupId": float64(0)}))
		}, watchTimeout).Should(Succeed())
		// The old pod is still the only one: capacity is fine, isolation is not.
		expectCondition(key, conditionActionNetworkIsolated, metav1.ConditionFalse, reasonRolloutInProgress)
		expectCondition(key, conditionDeploymentAvailable, metav1.ConditionTrue, "Available")
		expectCondition(key, conditionReady, metav1.ConditionFalse, reasonRolloutInProgress)

		setDeploymentStatus(key, func(d *appsv1.Deployment) appsv1.DeploymentStatus {
			return appsv1.DeploymentStatus{
				ObservedGeneration: d.Generation, Replicas: 2, UpdatedReplicas: 1, ReadyReplicas: 1, AvailableReplicas: 1,
			}
		})
		expectCondition(key, conditionReady, metav1.ConditionFalse, reasonRolloutInProgress)

		setDeploymentStatus(key, rolledOut(1, 1))
		expectCondition(key, conditionActionNetworkIsolated, metav1.ConditionTrue, reasonIsolated)
		expectCondition(key, conditionReady, metav1.ConditionTrue, "Ready")

		// Autoscaler scale-up: new pods are still starting. Isolation stays
		// complete and Ready follows capacity, as for unisolated pools.
		setDeploymentStatus(key, rolledOut(4, 1))
		expectCondition(key, conditionActionNetworkIsolated, metav1.ConditionTrue, reasonIsolated)
		expectCondition(key, conditionReady, metav1.ConditionTrue, "Ready")
		setDeploymentStatus(key, rolledOut(4, 0))
		expectCondition(key, conditionDeploymentAvailable, metav1.ConditionFalse, "WaitingForReplicas")
		expectCondition(key, conditionReady, metav1.ConditionFalse, "WaitingForReplicas")
		setDeploymentStatus(key, rolledOut(1, 1))

		updateWorker(key, func(w *bbv1.RbeWorker) { w.Spec.Runner.ActionNetwork = nil })
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(ctx, key, deployment)).To(Succeed())
			g.Expect(deployment.Spec.Template).To(Equal(*initialTemplate))
			current := &bbv1.RbeWorker{}
			g.Expect(k8sClient.Get(ctx, key, current)).To(Succeed())
			g.Expect(meta.FindStatusCondition(current.Status.Conditions, conditionActionNetworkIsolated)).To(BeNil())
		}, watchTimeout).Should(Succeed())
	})

	It("rejects incompatible isolation at admission and keeps the isolated template on controller rejection", func() {
		DeferCleanup(startManager(namespace))
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-network-invalid", namespace)
		worker.Spec.Replicas = int32Ptr(1)
		worker.Spec.Runner.ActionNetwork = &bbv1.ActionNetworkSpec{Mode: bbv1.ActionNetworkLoopbackOnly}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		key := types.NamespacedName{Name: worker.Name, Namespace: namespace}

		for name, mutate := range map[string]func(*bbv1.RbeWorker){
			"command or args":   func(w *bbv1.RbeWorker) { w.Spec.Runner.Command = []string{testShell} },
			"installerEnabled":  func(w *bbv1.RbeWorker) { w.Spec.Runner.InstallerEnabled = boolPtr(false) },
			"docker.mode":       func(w *bbv1.RbeWorker) { w.Spec.Docker.Mode = bbv1.DockerModeDind },
			"pod.hostUsers":     func(w *bbv1.RbeWorker) { w.Spec.Pod.HostUsers = boolPtr(false) },
			"Unsupported value": func(w *bbv1.RbeWorker) { w.Spec.Runner.ActionNetwork.Mode = "off" },
			"requires config.generated": func(w *bbv1.RbeWorker) {
				w.Spec.Config.Generated = nil
				w.Spec.Config.Files = &bbv1.FilesConfigSpec{ConfigMapName: "custom-files", WorkerConfigPath: "w.jsonnet", RunnerConfigPath: "r.jsonnet"}
			},
		} {
			invalid := getWorker(ctx, namespace, worker.Name)
			mutate(invalid)
			err := k8sClient.Update(ctx, invalid)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%s: update error %v", name, err)
			Expect(err.Error()).To(ContainSubstring(name))
		}

		var isolatedGeneration int64
		Eventually(func(g Gomega) {
			deployment := &appsv1.Deployment{}
			g.Expect(k8sClient.Get(ctx, key, deployment)).To(Succeed())
			g.Expect(containerNamed(deployment, "runner").Command).To(Equal([]string{runnerNetworkBinary}))
			isolatedGeneration = deployment.Generation
		}, watchTimeout).Should(Succeed())

		// A second mount of the launcher volume passes admission; the
		// controller rejects it and leaves the isolated Deployment alone.
		updateWorker(key, func(w *bbv1.RbeWorker) {
			w.Spec.Runner.ExtraVolumeMounts = []corev1.VolumeMount{{Name: volumeBB, MountPath: secondBBMountPath}}
		})
		expectCondition(key, conditionConfigReady, metav1.ConditionFalse, reasonSpecInvalid)
		Consistently(func(g Gomega) {
			deployment := &appsv1.Deployment{}
			g.Expect(k8sClient.Get(ctx, key, deployment)).To(Succeed())
			g.Expect(deployment.Generation).To(Equal(isolatedGeneration))
		}, 2*time.Second).Should(Succeed())
	})
})
