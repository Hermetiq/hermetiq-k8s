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
	"fmt"
	"strings"
	"time"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	platformPropertyPool    = "pool"
	ubuntu2204Platform      = "ubuntu22-04"
	kedaPausedAnnotation    = "autoscaling.keda.sh/paused"
	kedaNameLabel           = "scaledobject.keda.sh/name"
	victoriaMetricsAddress  = "http://victoriametrics:8428"
	remoteExecutionPrefix   = "remote-execution"
	fallbackIfHigher        = "currentReplicasIfHigher"
	workerJSONNet           = "worker.jsonnet"
	runnerJSONNet           = "runner.jsonnet"
	customWorkerConfig      = "custom-worker-config"
	testCommonConfigMapName = "buildbarn-worker-common"
)

var _ = Describe("RbeWorker Controller", func() {
	var namespace string
	ctx := context.Background()

	BeforeEach(func() {
		namespace = fmt.Sprintf("rbeworker-controller-%d", time.Now().UnixNano())
		Expect(k8sClient.Create(ctx, &corev1.Namespace{
			Name: namespace,
		})).To(Succeed())
	})

	AfterEach(func() {
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &corev1.Namespace{
			Name: namespace,
		}))).To(Succeed())
	})

	It("bounds CAS cache get attempts to Buildbarn's uint8 range", func() {
		for _, attempts := range []int32{0, 1, 255, 256} {
			worker := generatedWorker(fmt.Sprintf("worker-cas-%d", attempts), namespace)
			worker.Spec.Config.Generated.CASCache = &bbv1.CASCacheSpec{
				KeyLocationMapMaximumGetAttempts: &attempts,
			}
			err := k8sClient.Create(ctx, worker)
			if attempts == 0 || attempts == 256 {
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "attempts=%d, create error: %v", attempts, err)
				Expect(err.Error()).To(ContainSubstring("keyLocationMapMaximumGetAttempts"))
			} else {
				Expect(err).To(Succeed(), "attempts=%d", attempts)
			}
		}
	})

	It("renders generated config into a managed ConfigMap and Deployment", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-ubuntu22-04", namespace)
		sizeClass := int32(13)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{
			{Name: platformPropertyPool, Value: ubuntu2204Platform},
			{Name: "OSFamily", Value: "linux"},
		}
		worker.Spec.Config.Generated.SizeClass = &sizeClass
		worker.Spec.Config.Generated.CompletedActionLoggerAddress = "bbcal:8981"
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		configMap := getConfigMap(ctx, namespace, "worker-ubuntu22-04-config")
		Expect(configMap.OwnerReferences).NotTo(BeEmpty())
		Expect(configMap.Data).To(HaveKey(generatedWorkerCommonKey))
		Expect(configMap.Data["worker-worker-ubuntu22-04.jsonnet"]).To(ContainSubstring("completedActionLoggerAddress"))
		Expect(configMap.Data["worker-worker-ubuntu22-04.jsonnet"]).To(ContainSubstring("std.extVar('BBCAL_ADDRESS')"))
		Expect(configMap.Data["worker-worker-ubuntu22-04.jsonnet"]).NotTo(ContainSubstring("bbcal:8981"))
		Expect(configMap.Data["worker-worker-ubuntu22-04.jsonnet"]).To(ContainSubstring(`"sizeClass": 13`))

		deployment := getDeployment(ctx, namespace, "worker-ubuntu22-04")
		Expect(deployment.OwnerReferences).NotTo(BeEmpty())
		Expect(deployment.Spec.Replicas).NotTo(BeNil())
		Expect(*deployment.Spec.Replicas).To(BeNumerically("==", 0))
		Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("kubernetes_service", "worker-ubuntu22-04"))
		Expect(deployment.Spec.Template.Annotations).To(HaveKey(configHashAnnotation))
		Expect(containerNamed(deployment, workerName).Args).To(Equal([]string{"/config/worker-worker-ubuntu22-04.jsonnet"}))
		Expect(envValue(containerNamed(deployment, workerName), bbcalAddressEnvName)).To(Equal("bbcal:8981"))
		Expect(containerNamed(deployment, "runner").Command).To(Equal([]string{runnerBinary, "/config/runner-worker-ubuntu22-04.jsonnet"}))
		Expect(volumeNamed(deployment, volumeConfigs).Projected).NotTo(BeNil())

		stored := getWorker(ctx, namespace, "worker-ubuntu22-04")
		Expect(stored.Status.ConfigMapName).To(Equal("worker-ubuntu22-04-config"))
		Expect(stored.Status.ConfigHash).NotTo(BeEmpty())
		Expect(meta.FindStatusCondition(stored.Status.Conditions, conditionConfigReady).Status).To(Equal(metav1.ConditionTrue))
		Expect(meta.FindStatusCondition(stored.Status.Conditions, conditionReady).Status).To(Equal(metav1.ConditionTrue))
	})

	DescribeTable("preserves selector labels when user pod labels collide", func(labelKey string, conflictOnCreate bool) {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-labels", namespace)
		worker.Spec.Pod.Labels = map[string]string{
			"team":               "infra",
			"app":                "custom-app",
			"instance":           "custom-instance",
			"kubernetes_service": "custom-service",
		}
		if conflictOnCreate {
			worker.Spec.Pod.Labels[labelKey] = "conflicting-label"
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		wantSelector := map[string]string{
			labelName:   "bb-worker",
			labelWorker: worker.Name,
		}
		Expect(deployment.Spec.Selector.MatchLabels).To(Equal(wantSelector))
		for key, value := range wantSelector {
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue(key, value))
		}
		for key, value := range worker.Spec.Pod.Labels {
			if key != labelKey {
				Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue(key, value))
			}
		}
		original := deployment.DeepCopy()

		By("updating the existing Deployment despite a conflicting selector label")
		worker = getWorker(ctx, namespace, worker.Name)
		worker.Spec.Pod.Labels[labelKey] = "updated-conflict"
		worker.Spec.Pod.Labels["team"] = "build"
		Expect(k8sClient.Update(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)

		deployment = getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.UID).To(Equal(original.UID))
		Expect(deployment.Generation).To(BeNumerically(">", original.Generation))
		Expect(deployment.Spec.Selector).To(Equal(original.Spec.Selector))
		for key, value := range wantSelector {
			Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue(key, value))
		}
		Expect(deployment.Spec.Template.Labels).To(HaveKeyWithValue("team", "build"))
		stored := getWorker(ctx, namespace, worker.Name)
		Expect(stored.Spec.Pod.Labels).To(HaveKeyWithValue(labelKey, "updated-conflict"))
		Expect(stored.Status.ObservedGeneration).To(Equal(stored.Generation))

		By("leaving the Deployment unchanged on subsequent reconciles")
		resourceVersion := deployment.ResourceVersion
		reconcileWorker(ctx, worker)
		Expect(getDeployment(ctx, namespace, worker.Name).ResourceVersion).To(Equal(resourceVersion))
	},
		Entry("app name collision on creation", labelName, true),
		Entry("worker identity collision on creation", labelWorker, true),
		Entry("app name collision introduced on update", labelName, false),
		Entry("worker identity collision introduced on update", labelWorker, false),
	)

	It("rolls out address changes through the pod environment without changing generated Jsonnet", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-cal-address", namespace)
		worker.Spec.Config.RolloutOnChange = boolPtr(false)
		worker.Spec.Config.Generated.CompletedActionLoggerAddress = "cal.before:50091"
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)

		configMap := getConfigMap(ctx, namespace, worker.Name+"-config")
		deployment := getDeployment(ctx, namespace, worker.Name)
		generation := deployment.Generation

		worker = getWorker(ctx, namespace, worker.Name)
		worker.Spec.Config.Generated.CompletedActionLoggerAddress = "cal.after:50091"
		Expect(k8sClient.Update(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)

		deployment = getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.Generation).To(BeNumerically(">", generation))
		Expect(deployment.Spec.Template.Annotations).NotTo(HaveKey(configHashAnnotation))
		Expect(envValue(containerNamed(deployment, workerName), bbcalAddressEnvName)).To(Equal("cal.after:50091"))
		Expect(getConfigMap(ctx, namespace, worker.Name+"-config").Data).To(Equal(configMap.Data))

		resourceVersion := deployment.ResourceVersion
		reconcileWorker(ctx, worker)
		Expect(getDeployment(ctx, namespace, worker.Name).ResourceVersion).To(Equal(resourceVersion))
	})

	It("reports a missing common ConfigMap without creating a Deployment", func() {
		worker := generatedWorker("worker-missing-common", namespace)
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := &appsv1.Deployment{}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name, Namespace: namespace}, deployment)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())

		stored := getWorker(ctx, namespace, worker.Name)
		configReady := meta.FindStatusCondition(stored.Status.Conditions, conditionConfigReady)
		Expect(configReady).NotTo(BeNil())
		Expect(configReady.Status).To(Equal(metav1.ConditionFalse))
		Expect(configReady.Reason).To(Equal("CommonConfigMapMissing"))
	})

	It("mounts expert-supplied Jsonnet files without mutating the source ConfigMap", func() {
		commonImport := fmt.Sprintf("local common = import '%s';", commonLibsonnetKey)
		source := &corev1.ConfigMap{
			Name: customWorkerConfig, Namespace: namespace,
			Data: map[string]string{
				workerJSONNet:     commonImport + " common.worker",
				runnerJSONNet:     commonImport + " common.runner",
				"extra.libsonnet": "{}",
			},
		}
		Expect(k8sClient.Create(ctx, source)).To(Succeed())
		worker := generatedWorker("worker-custom-files", namespace)
		worker.Spec.Config.Generated = nil
		worker.Spec.Config.Files = &bbv1.FilesConfigSpec{
			ConfigMapName:    customWorkerConfig,
			WorkerConfigPath: workerJSONNet,
			RunnerConfigPath: runnerJSONNet,
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(containerNamed(deployment, workerName).Args).To(Equal([]string{"/config/worker.jsonnet"}))
		Expect(containerNamed(deployment, "runner").Command).To(Equal([]string{runnerBinary, "/config/runner.jsonnet"}))
		Expect(volumeNamed(deployment, volumeConfigs).ConfigMap.Name).To(Equal(customWorkerConfig))

		generatedConfigMap := &corev1.ConfigMap{}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name + "-config", Namespace: namespace}, generatedConfigMap)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("does not update an unchanged Deployment on repeated reconciliation", func() {
		source := &corev1.ConfigMap{
			Name: "stable-worker-config", Namespace: namespace,
			Data: map[string]string{
				workerJSONNet: "{}",
				runnerJSONNet: "{}",
			},
		}
		Expect(k8sClient.Create(ctx, source)).To(Succeed())
		worker := generatedWorker("worker-stable-files", namespace)
		worker.Spec.Config.Generated = nil
		worker.Spec.Config.Files = &bbv1.FilesConfigSpec{
			ConfigMapName:    "stable-worker-config",
			WorkerConfigPath: workerJSONNet,
			RunnerConfigPath: runnerJSONNet,
			Items: []corev1.KeyToPath{
				{Key: workerJSONNet, Path: workerJSONNet},
				{Key: runnerJSONNet, Path: runnerJSONNet},
			},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		patch := client.MergeFrom(deployment.DeepCopy())
		deployment.Annotations["deployment.kubernetes.io/revision"] = "1"
		Expect(k8sClient.Patch(ctx, deployment, patch)).To(Succeed())
		deployment = getDeployment(ctx, namespace, worker.Name)
		generation := deployment.Generation
		resourceVersion := deployment.ResourceVersion

		reconcileWorker(ctx, worker)

		deployment = getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.Generation).To(Equal(generation))
		Expect(deployment.ResourceVersion).To(Equal(resourceVersion))
		Expect(deployment.Annotations).To(HaveKeyWithValue("deployment.kubernetes.io/revision", "1"))
	})

	It("wires Docker-in-Docker workers for Testcontainers-style actions", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-testcontainers", namespace)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: "testcontainers"}}
		worker.Spec.Docker = bbv1.DockerSpec{
			Mode:          bbv1.DockerModeDind,
			PreloadImages: []string{"postgres:16", "redis:7"},
			Dind: &bbv1.DindSpec{
				Image:           "docker:27-dind",
				RegistryMirrors: []string{"https://mirror.example.test"},
			},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		dind := initContainerNamed(deployment, "dind")
		Expect(dind.Image).To(Equal("docker:27-dind"))
		Expect(dind.Args).To(ContainElement("--registry-mirror=https://mirror.example.test"))
		Expect(dind.ReadinessProbe).NotTo(BeNil())
		// A native sidecar, so dockerd outlives the runner on pod termination.
		Expect(dind.RestartPolicy).To(HaveValue(Equal(corev1.ContainerRestartPolicyAlways)))
		Expect(containerNames(deployment)).NotTo(ContainElement("dind"))
		runnerCommand := containerNamed(deployment, "runner").Command
		Expect(runnerCommand).To(HaveLen(3))
		Expect(runnerCommand[:2]).To(Equal([]string{"sh", "-ceu"}))
		Expect(runnerCommand[2]).To(ContainSubstring("/var/run/docker.sock"))
		Expect(volumeNamed(deployment, volumeDockerSock).EmptyDir).NotTo(BeNil())
		Expect(volumeNamed(deployment, volumeDindStorage).EmptyDir).NotTo(BeNil())

		configMap := getConfigMap(ctx, namespace, worker.Name+"-config")
		Expect(configMap.Data["worker-worker-testcontainers.jsonnet"]).To(ContainSubstring("DOCKER_HOST"))
		Expect(configMap.Data["worker-worker-testcontainers.jsonnet"]).To(ContainSubstring("TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE"))
	})

	It("wires Sysbox workers without a runner installer init container", func() {
		createCommonConfigMap(ctx, namespace)
		hostUsers := false
		worker := generatedWorker("worker-testcontainers-sysbox", namespace)
		worker.Spec.Images.RunnerInstaller = ""
		worker.Spec.Runner.InstallerEnabled = boolPtr(false)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: "testcontainers-sysbox"}}
		worker.Spec.Docker = bbv1.DockerSpec{
			Mode:          bbv1.DockerModeSysbox,
			PreloadImages: []string{"postgres:16"},
			Sysbox: &bbv1.SysboxSpec{
				RuntimeClassName:     "sysbox-runc",
				HostUsers:            &hostUsers,
				PreloadImagesEnvName: "BUILDBARN_PRELOAD_IMAGES",
			},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.Spec.Template.Spec.RuntimeClassName).NotTo(BeNil())
		Expect(*deployment.Spec.Template.Spec.RuntimeClassName).To(Equal("sysbox-runc"))
		Expect(deployment.Spec.Template.Spec.HostUsers).NotTo(BeNil())
		Expect(*deployment.Spec.Template.Spec.HostUsers).To(BeFalse())
		Expect(initContainerNames(deployment)).NotTo(ContainElement("bb-runner-installer"))
		Expect(envValue(containerNamed(deployment, "runner"), "BUILDBARN_PRELOAD_IMAGES")).To(Equal("postgres:16"))
	})

	It("adds the FUSE cleanup sidecar by default", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-fuse-cleanup", namespace)
		worker.Spec.Storage.WorkerMountPath = "/custom-worker"
		worker.Spec.Storage.FUSE = &bbv1.FUSESpec{}
		worker.Spec.Worker.SecurityContext = privilegedSecurityContext()
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		cleanup := initContainerNamed(deployment, fuseCleanupName)
		Expect(cleanup.Image).To(Equal("busybox:1.31.1-uclibc"))
		Expect(cleanup.RestartPolicy).NotTo(BeNil())
		Expect(*cleanup.RestartPolicy).To(Equal(corev1.ContainerRestartPolicyAlways))
		Expect(cleanup.Lifecycle).To(BeNil())
		Expect(cleanup.Command).To(HaveLen(5))
		Expect(cleanup.Command[0]).To(Equal("sh"))
		Expect(cleanup.Command[1]).To(Equal("-c"))
		Expect(cleanup.Command[2]).To(ContainSubstring(`umount -l "$build_directory"`))
		Expect(cleanup.Command[3]).To(Equal(fuseCleanupName))
		Expect(cleanup.Command[4]).To(Equal("/custom-worker/build"))
		Expect(cleanup.SecurityContext).NotTo(BeNil())
		Expect(cleanup.SecurityContext.Privileged).NotTo(BeNil())
		Expect(*cleanup.SecurityContext.Privileged).To(BeTrue())
		Expect(cleanup.VolumeMounts).To(HaveLen(1))
		Expect(cleanup.VolumeMounts[0].Name).To(Equal(volumeWorker))
		Expect(cleanup.VolumeMounts[0].MountPath).To(Equal("/custom-worker"))
		Expect(cleanup.VolumeMounts[0].MountPropagation).NotTo(BeNil())
		Expect(*cleanup.VolumeMounts[0].MountPropagation).To(Equal(corev1.MountPropagationBidirectional))
	})

	It("allows the default FUSE cleanup sidecar to be disabled", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-fuse-no-cleanup", namespace)
		worker.Spec.Storage.FUSE = &bbv1.FUSESpec{CleanupOnTermination: boolPtr(false)}
		worker.Spec.Worker.SecurityContext = privilegedSecurityContext()
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(initContainerNames(deployment)).NotTo(ContainElement(fuseCleanupName))
	})

	It("hardens the init containers no RbeWorker field configures", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-hardened-init", namespace)
		worker.Spec.Storage.FUSE = &bbv1.FUSESpec{}
		worker.Spec.Worker.SecurityContext = privilegedSecurityContext()
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		runtimeDefault := &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault}

		// The installer only writes the shared emptyDir: full PSS "restricted".
		Expect(initContainerNamed(deployment, "bb-runner-installer").SecurityContext).To(Equal(&corev1.SecurityContext{
			RunAsNonRoot:             boolPtr(true),
			RunAsUser:                int64Ptr(65534),
			RunAsGroup:               int64Ptr(65534),
			AllowPrivilegeEscalation: boolPtr(false),
			Privileged:               boolPtr(false),
			ReadOnlyRootFilesystem:   boolPtr(true),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			SeccompProfile:           runtimeDefault,
		}))

		// volume-init chmods root-owned volumes, so it stays root with only the
		// capabilities that needs.
		Expect(initContainerNamed(deployment, "volume-init").SecurityContext).To(Equal(&corev1.SecurityContext{
			RunAsNonRoot:             boolPtr(false),
			RunAsUser:                int64Ptr(0),
			RunAsGroup:               int64Ptr(0),
			AllowPrivilegeEscalation: boolPtr(false),
			Privileged:               boolPtr(false),
			ReadOnlyRootFilesystem:   boolPtr(true),
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
				Add:  []corev1.Capability{"DAC_OVERRIDE", "FOWNER"},
			},
			SeccompProfile: runtimeDefault,
		}))

		// FUSE cleanup must stay privileged to unmount, but never writes its image.
		cleanup := initContainerNamed(deployment, fuseCleanupName)
		Expect(cleanup.SecurityContext.ReadOnlyRootFilesystem).NotTo(BeNil())
		Expect(*cleanup.SecurityContext.ReadOnlyRootFilesystem).To(BeTrue())
	})

	It("sets requests and limits on every container", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-bounded", namespace)
		worker.Spec.Storage.FUSE = &bbv1.FUSESpec{}
		worker.Spec.Worker.SecurityContext = privilegedSecurityContext()
		// The worker and runner are sized by the RbeWorker, as in every example.
		sized := corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")},
			Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("1Gi")},
		}
		worker.Spec.Worker.Resources = sized
		worker.Spec.Runner.Resources = sized
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		podSpec := getDeployment(ctx, namespace, worker.Name).Spec.Template.Spec
		Expect(initContainerNamesFromSpec(podSpec)).To(ContainElements("bb-runner-installer", "volume-init", fuseCleanupName))
		for _, container := range append(podSpec.InitContainers, podSpec.Containers...) {
			for _, list := range []corev1.ResourceList{container.Resources.Requests, container.Resources.Limits} {
				Expect(list).To(HaveKey(corev1.ResourceCPU), "container %q", container.Name)
				Expect(list).To(HaveKey(corev1.ResourceMemory), "container %q", container.Name)
			}
		}
	})

	It("mounts no ServiceAccount token unless the RbeWorker asks for one", func() {
		createCommonConfigMap(ctx, namespace)
		withoutToken := generatedWorker("worker-no-token", namespace)
		Expect(k8sClient.Create(ctx, withoutToken)).To(Succeed())
		withToken := generatedWorker("worker-with-token", namespace)
		withToken.Spec.Pod.AutomountServiceAccountToken = boolPtr(true)
		Expect(k8sClient.Create(ctx, withToken)).To(Succeed())

		reconcileWorker(ctx, withoutToken)
		reconcileWorker(ctx, withToken)

		blocked := meta.FindStatusCondition(getWorker(ctx, namespace, withToken.Name).Status.Conditions, conditionReady)
		Expect(blocked).NotTo(BeNil())
		Expect(blocked.Status).To(Equal(metav1.ConditionFalse))
		Expect(blocked.Reason).To(Equal(reasonSpecInvalid))
		Expect(apierrors.IsNotFound(k8sClient.Get(ctx, types.NamespacedName{Name: withToken.Name, Namespace: namespace}, &appsv1.Deployment{}))).To(BeTrue())

		reconcileWorkerWithPolicy(ctx, withToken, SpecPolicy{AllowedServiceAccounts: []string{"default"}})

		automount := getDeployment(ctx, namespace, withoutToken.Name).Spec.Template.Spec.AutomountServiceAccountToken
		Expect(automount).NotTo(BeNil())
		Expect(*automount).To(BeFalse())
		automount = getDeployment(ctx, namespace, withToken.Name).Spec.Template.Spec.AutomountServiceAccountToken
		Expect(automount).NotTo(BeNil())
		Expect(*automount).To(BeTrue())
	})

	It("does not add the FUSE cleanup sidecar when FUSE is not configured", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-without-fuse", namespace)
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(initContainerNames(deployment)).NotTo(ContainElement(fuseCleanupName))
	})

	It("creates a KEDA ScaledObject from generated platform properties", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-scaled", namespace)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		minReplicas := int32(1)
		maxReplicas := int32(10)
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:     true,
			MinReplicas: &minReplicas,
			MaxReplicas: &maxReplicas,
			Prometheus: bbv1.PrometheusAutoscalingSpec{
				ServerAddress:      victoriaMetricsAddress,
				InstanceNamePrefix: remoteExecutionPrefix,
			},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.Spec.Replicas).NotTo(BeNil())
		Expect(*deployment.Spec.Replicas).To(BeNumerically("==", 1))

		scaledObject := &unstructured.Unstructured{}
		scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name, Namespace: namespace}, scaledObject)).To(Succeed())
		minReplicaCount, found, err := unstructured.NestedInt64(scaledObject.Object, "spec", "minReplicaCount")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(minReplicaCount).To(BeNumerically("==", 1))
		maxReplicaCount, found, err := unstructured.NestedInt64(scaledObject.Object, "spec", "maxReplicaCount")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(maxReplicaCount).To(BeNumerically("==", 10))
		triggers, found, err := unstructured.NestedSlice(scaledObject.Object, "spec", "triggers")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(triggers).To(HaveLen(1))
		metadata := triggers[0].(map[string]any)[metadataKey].(map[string]any)
		Expect(metadata["serverAddress"]).To(Equal(victoriaMetricsAddress))
		query := metadata["query"].(string)
		Expect(strings.Count(query, fmt.Sprintf(`namespace=%q`, namespace))).To(Equal(2))
		Expect(query).NotTo(ContainSubstring("hermetiq_project_id"))
		Expect(query).To(ContainSubstring(fmt.Sprintf(`\"name\":\"%s\"`, platformPropertyPool)))
		Expect(query).To(ContainSubstring(fmt.Sprintf(`\"value\":\"%s\"`, ubuntu2204Platform)))
	})

	It("adds and removes the busy-pod trigger without changing Deployment replicas or rolling the pool", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-protected", namespace)
		worker.Spec.Config.Generated.PlatformProperties = envoyPool
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled: true, MinReplicas: int32Ptr(1),
			Prometheus: bbv1.PrometheusAutoscalingSpec{ServerAddress: victoriaMetricsAddress},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		key := client.ObjectKeyFromObject(worker)
		reconcileWorker(ctx, worker)
		deployment := getDeployment(ctx, namespace, worker.Name)
		deployment.Spec.Replicas = int32Ptr(5)
		Expect(k8sClient.Update(ctx, deployment)).To(Succeed())
		policy := SpecPolicy{ScaleDownProtection: true}
		triggers := func() []any {
			obj := &unstructured.Unstructured{}
			obj.SetGroupVersionKind(kedaScaledObjectGVK)
			Expect(k8sClient.Get(ctx, key, obj)).To(Succeed())
			items, found, err := unstructured.NestedSlice(obj.Object, "spec", "triggers")
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(BeTrue())
			return items
		}
		initial := triggers()
		Expect(initial).To(HaveLen(1))
		Expect(k8sClient.Get(ctx, key, worker)).To(Succeed())
		worker.Spec.Autoscaling.ScaleDownProtection = true
		Expect(k8sClient.Update(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)
		Expect(k8sClient.Get(ctx, key, worker)).To(Succeed())
		Expect(meta.FindStatusCondition(worker.Status.Conditions, conditionReady).Reason).To(Equal(reasonSpecInvalid))
		Expect(triggers()).To(Equal(initial))
		reconcileWorkerWithPolicy(ctx, worker, policy)
		protected := triggers()
		Expect(protected).To(HaveLen(2))
		Expect(protected[0]).To(Equal(initial[0]))
		Expect(protected[1].(map[string]any)[metadataKey].(map[string]any)["query"]).To(ContainSubstring(string(worker.UID)))
		Expect(k8sClient.Get(ctx, key, worker)).To(Succeed())
		worker.Spec.Autoscaling.ScaleDownProtection = false
		Expect(k8sClient.Update(ctx, worker)).To(Succeed())
		reconcileWorkerWithPolicy(ctx, worker, policy)
		Expect(triggers()).To(Equal(initial))
		current := getDeployment(ctx, namespace, worker.Name)
		Expect(current.Spec.Template).To(Equal(deployment.Spec.Template))
		Expect(*current.Spec.Replicas).To(Equal(int32(5)))
	})

	It("patches only managed cost annotations through the Kubernetes API", func() {
		createCommonConfigMap(ctx, namespace)
		w := generatedWorker("worker-cost", namespace)
		w.Spec.Config.Generated.PlatformProperties = envoyPool
		w.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled: true, ScaleDownProtection: true, MinReplicas: int32Ptr(1),
			Prometheus: bbv1.PrometheusAutoscalingSpec{ServerAddress: victoriaMetricsAddress},
		}
		Expect(k8sClient.Create(ctx, w)).To(Succeed())
		reconcileWorkerWithPolicy(ctx, w, SpecPolicy{ScaleDownProtection: true})
		deploy := getDeployment(ctx, namespace, w.Name)
		// envtest has no Deployment or ReplicaSet controller.
		rs := &appsv1.ReplicaSet{
			Name: "worker-rs", Namespace: namespace, Labels: selectorLabels(w),
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(deploy, appsv1.SchemeGroupVersion.WithKind("Deployment"))},
			Spec:            appsv1.ReplicaSetSpec{Selector: deploy.Spec.Selector, Template: deploy.Spec.Template},
		}
		Expect(k8sClient.Create(ctx, rs)).To(Succeed())
		pod := &corev1.Pod{
			Name: "worker-pod", Namespace: namespace, Labels: selectorLabels(w),
			Annotations:     map[string]string{"test.example.com/keep": "yes"},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))},
			Spec:            corev1.PodSpec{NodeName: activityNode, Containers: []corev1.Container{{Name: "test", Image: "example.com/worker:test"}}},
		}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		now := time.Now()
		scheduler := &schedulerStub{list: func(_ *bqs.ListWorkersRequest) (*bqs.ListWorkersResponse, error) {
			return &bqs.ListWorkersResponse{
				PaginationInfo: &bqs.PaginationInfo{TotalEntries: 2},
				Workers:        []*bqs.WorkerState{threadState(pod.Name, "0", false), threadState(pod.Name, "1", false)},
			}, nil
		}}
		r := &protectionReconciler{Client: k8sClient, reader: k8sClient, now: func() time.Time { return now },
			scheduler: scheduler, pools: make(map[types.NamespacedName]activitySnapshot)}
		req := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(w)}
		for _, want := range []string{busyCost, busyCost, idleCost} {
			result, err := r.Reconcile(ctx, req)
			Expect(err).NotTo(HaveOccurred())
			Expect(result.RequeueAfter).To(Equal(activityPoll))
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod)).To(Succeed())
			Expect(pod.Annotations).To(HaveKeyWithValue(corev1.PodDeletionCost, want))
			Expect(pod.Annotations).To(HaveKeyWithValue("test.example.com/keep", "yes"))
			now = now.Add(activityPoll)
		}
		// Simulate a conflicting update between listing the pod and patching.
		stale := pod.DeepCopy()
		pod.Annotations[corev1.PodDeletionCost] = "81"
		Expect(k8sClient.Update(ctx, pod)).To(Succeed())
		Expect(apierrors.IsConflict(r.setCost(ctx, stale, busyCost))).To(BeTrue())
		Expect(k8sClient.Get(ctx, req.NamespacedName, w)).To(Succeed())
		w.Spec.Autoscaling.ScaleDownProtection = false
		Expect(k8sClient.Update(ctx, w)).To(Succeed())
		reconcileWorker(ctx, w)
		_, err := r.Reconcile(ctx, req)
		Expect(err).NotTo(HaveOccurred())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod)).To(Succeed())
		Expect(pod.Annotations).NotTo(HaveKey(managedCost))
		Expect(pod.Annotations).To(HaveKeyWithValue(corev1.PodDeletionCost, "81"))
	})

	It("registers a private pool and scales it on its generated instance name prefix", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-private", namespace)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		worker.Spec.Config.Generated.InstanceNamePrefix = tenantInstanceName
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:    true,
			Prometheus: bbv1.PrometheusAutoscalingSpec{ServerAddress: victoriaMetricsAddress},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		configMap := getConfigMap(ctx, namespace, "worker-private-config")
		Expect(configMap.Data["worker-worker-private.jsonnet"]).To(ContainSubstring(fmt.Sprintf(`"instanceNamePrefix": %q`, tenantInstanceName)))
		triggers, found, err := unstructured.NestedSlice(getScaledObject(ctx, namespace, worker.Name).Object, "spec", "triggers")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		query := triggers[0].(map[string]any)[metadataKey].(map[string]any)["query"].(string)
		Expect(strings.Count(query, fmt.Sprintf(`instance_name_prefix=%q`, tenantInstanceName))).To(Equal(2))
	})

	It("rejects malformed instance name prefixes", func() {
		createCommonConfigMap(ctx, namespace)

		// The CRD pattern catches redundant slashes at admission.
		malformed := generatedWorker("worker-malformed-prefix", namespace)
		malformed.Spec.Config.Generated.InstanceNamePrefix = "a//b"
		err := k8sClient.Create(ctx, malformed)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "create error: %v", err)
		Expect(err.Error()).To(ContainSubstring("instanceNamePrefix"))

		// Reserved components pass admission; the controller rejects them before
		// rendering a config bb_worker would refuse.
		reserved := generatedWorker("worker-reserved-prefix", namespace)
		reserved.Spec.Config.Generated.InstanceNamePrefix = "a/blobs/b"
		Expect(k8sClient.Create(ctx, reserved)).To(Succeed())

		reconcileWorker(ctx, reserved)

		cm := &corev1.ConfigMap{}
		err = k8sClient.Get(ctx, types.NamespacedName{Name: reserved.Name + "-config", Namespace: namespace}, cm)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "invalid prefix must not create a generated ConfigMap")
		configReady := meta.FindStatusCondition(getWorker(ctx, namespace, reserved.Name).Status.Conditions, conditionConfigReady)
		Expect(configReady).NotTo(BeNil())
		Expect(configReady.Status).To(Equal(metav1.ConditionFalse))
		Expect(configReady.Reason).To(Equal(reasonSpecInvalid))
		Expect(configReady.Message).To(ContainSubstring("spec.config.generated.instanceNamePrefix"))
	})

	It("reports Ready from the Deployment's replica target when KEDA owns replicas", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-ready-autoscaled", namespace)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		minReplicas := int32(3)
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:     true,
			MinReplicas: &minReplicas,
			Prometheus:  bbv1.PrometheusAutoscalingSpec{ServerAddress: victoriaMetricsAddress},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		// spec.replicas defaults to 0, but the Deployment wants minReplicas and
		// none of them is available yet.
		reconcileWorker(ctx, worker)
		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(*deployment.Spec.Replicas).To(BeNumerically("==", 3))
		ready := meta.FindStatusCondition(getWorker(ctx, namespace, worker.Name).Status.Conditions, conditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal("WaitingForReplicas"))

		deployment.Status = appsv1.DeploymentStatus{Replicas: 3, UpdatedReplicas: 3, ReadyReplicas: 3, AvailableReplicas: 3}
		Expect(k8sClient.Status().Update(ctx, deployment)).To(Succeed())
		reconcileWorker(ctx, worker)
		ready = meta.FindStatusCondition(getWorker(ctx, namespace, worker.Name).Status.Conditions, conditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
	})

	It("reports an autoscaled pool at zero replicas as Ready whatever spec.replicas says", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-ready-idle", namespace)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		replicas := int32(2)
		worker.Spec.Replicas = &replicas
		minReplicas := int32(0)
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:     true,
			MinReplicas: &minReplicas,
			Prometheus:  bbv1.PrometheusAutoscalingSpec{ServerAddress: victoriaMetricsAddress},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)
		Expect(*getDeployment(ctx, namespace, worker.Name).Spec.Replicas).To(BeNumerically("==", 0))
		ready := meta.FindStatusCondition(getWorker(ctx, namespace, worker.Name).Status.Conditions, conditionReady)
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
	})

	It("leaves replicas and unmanaged ScaledObjects alone when replica management is disabled", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-external-scaled", namespace)
		replicas := int32(2)
		worker.Spec.Replicas = &replicas
		worker.Spec.ManageReplicas = boolPtr(false)
		externalScaledObject := &unstructured.Unstructured{}
		externalScaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
		externalScaledObject.SetName(worker.Name)
		externalScaledObject.SetNamespace(namespace)
		Expect(unstructured.SetNestedMap(externalScaledObject.Object, map[string]any{
			"scaleTargetRef": map[string]any{
				nameKey: worker.Name,
			},
			"triggers": []any{
				map[string]any{
					typeKey: "cron",
					metadataKey: map[string]any{
						"timezone":        "America/Denver",
						"start":           "0 6 * * *",
						"end":             "0 9 * * *",
						"desiredReplicas": "6",
					},
				},
			},
		}, "spec")).To(Succeed())
		Expect(k8sClient.Create(ctx, externalScaledObject)).To(Succeed())
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment := getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.Spec.Replicas).NotTo(BeNil())
		Expect(*deployment.Spec.Replicas).To(BeNumerically("==", 1))
		externalReplicas := int32(6)
		deployment.Spec.Replicas = &externalReplicas
		Expect(k8sClient.Update(ctx, deployment)).To(Succeed())

		reconcileWorker(ctx, worker)

		deployment = getDeployment(ctx, namespace, worker.Name)
		Expect(deployment.Spec.Replicas).NotTo(BeNil())
		Expect(*deployment.Spec.Replicas).To(BeNumerically("==", 6))
		preservedScaledObject := &unstructured.Unstructured{}
		preservedScaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name, Namespace: namespace}, preservedScaledObject)).To(Succeed())
		Expect(preservedScaledObject.GetOwnerReferences()).To(BeEmpty())
	})

	It("adds KEDA cron triggers and advanced autoscaling configuration", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-cron-scaled", namespace)
		minReplicas := int32(0)
		maxReplicas := int32(12)
		cooldownPeriod := int32(300)
		initialCooldownPeriod := int32(90)
		restoreOriginal := false
		useCachedMetrics := true
		scaleUpPolicy := autoscalingv2.MinChangePolicySelect
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:                      true,
			ScaledObjectAnnotations:      map[string]string{kedaPausedAnnotation: trueString},
			MinReplicas:                  &minReplicas,
			MaxReplicas:                  &maxReplicas,
			CooldownPeriodSeconds:        &cooldownPeriod,
			InitialCooldownPeriodSeconds: &initialCooldownPeriod,
			Fallback: &bbv1.KEDAFallbackSpec{
				FailureThreshold: 3,
				Replicas:         4,
				Behavior:         fallbackIfHigher,
			},
			Advanced: &bbv1.KEDAAdvancedSpec{
				RestoreToOriginalReplicaCount: &restoreOriginal,
				HorizontalPodAutoscalerConfig: &bbv1.KEDAHorizontalPodAutoscalerConfig{
					Name: "worker-cron-scaled-hpa",
					Behavior: &autoscalingv2.HorizontalPodAutoscalerBehavior{
						ScaleUp: &autoscalingv2.HPAScalingRules{
							StabilizationWindowSeconds: int32Ptr(30),
							SelectPolicy:               &scaleUpPolicy,
							Policies: []autoscalingv2.HPAScalingPolicy{
								{Type: autoscalingv2.PodsScalingPolicy, Value: 4, PeriodSeconds: 60},
							},
						},
					},
				},
				ScalingModifiers: &bbv1.KEDAScalingModifiersSpec{
					Target:           "1",
					ActivationTarget: "0",
					MetricType:       "AverageValue",
					Formula:          "queue + cpu_floor",
				},
			},
			Prometheus: bbv1.PrometheusAutoscalingSpec{
				ServerAddress:      victoriaMetricsAddress,
				TriggerName:        "queue",
				InstanceNamePrefix: remoteExecutionPrefix,
			},
			Cron: []bbv1.KEDACronTriggerSpec{
				{
					Name:            "morning-floor",
					Timezone:        "America/Denver",
					Start:           "0 6 * * 1-5",
					End:             "0 9 * * 1-5",
					DesiredReplicas: 5,
				},
			},
			AdditionalTriggers: []bbv1.KEDATriggerSpec{
				{
					Name:             "cpu_floor",
					Type:             "cpu",
					MetricType:       "Utilization",
					Metadata:         map[string]string{"value": "80"},
					UseCachedMetrics: &useCachedMetrics,
				},
			},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		scaledObject := &unstructured.Unstructured{}
		scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name, Namespace: namespace}, scaledObject)).To(Succeed())
		Expect(scaledObject.GetAnnotations()).To(HaveKeyWithValue(kedaPausedAnnotation, trueString))
		initialCooldown, found, err := unstructured.NestedInt64(scaledObject.Object, "spec", "initialCooldownPeriod")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(initialCooldown).To(BeNumerically("==", 90))
		fallback, found, err := unstructured.NestedMap(scaledObject.Object, "spec", "fallback")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(fallback["behavior"]).To(Equal(fallbackIfHigher))
		advanced, found, err := unstructured.NestedMap(scaledObject.Object, "spec", "advanced")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(advanced["restoreToOriginalReplicaCount"]).To(BeFalse())
		hpaConfig, found, err := unstructured.NestedMap(advanced, "horizontalPodAutoscalerConfig")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(hpaConfig[nameKey]).To(Equal("worker-cron-scaled-hpa"))
		scaleUp, found, err := unstructured.NestedMap(hpaConfig, "behavior", "scaleUp")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(scaleUp["stabilizationWindowSeconds"]).To(BeNumerically("==", 30))
		scalingModifiers, found, err := unstructured.NestedMap(advanced, "scalingModifiers")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(scalingModifiers["formula"]).To(Equal("queue + cpu_floor"))

		triggers, found, err := unstructured.NestedSlice(scaledObject.Object, "spec", "triggers")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue())
		Expect(triggers).To(HaveLen(3))
		Expect(triggers[0].(map[string]any)[nameKey]).To(Equal("queue"))
		cronTrigger := triggerNamed(triggers, "morning-floor")
		Expect(cronTrigger[typeKey]).To(Equal("cron"))
		cronMetadata := cronTrigger[metadataKey].(map[string]any)
		Expect(cronMetadata["timezone"]).To(Equal("America/Denver"))
		Expect(cronMetadata["start"]).To(Equal("0 6 * * 1-5"))
		Expect(cronMetadata["end"]).To(Equal("0 9 * * 1-5"))
		Expect(cronMetadata["desiredReplicas"]).To(Equal("5"))
		cpuTrigger := triggerNamed(triggers, "cpu_floor")
		Expect(cpuTrigger["metricType"]).To(Equal("Utilization"))
		Expect(cpuTrigger["useCachedMetrics"]).To(BeTrue())
		Expect(cpuTrigger[metadataKey].(map[string]any)[valueKey]).To(Equal("80"))

		By("removing the paused annotation from the RbeWorker unpauses the ScaledObject")
		worker = getWorker(ctx, namespace, worker.Name)
		worker.Spec.Autoscaling.ScaledObjectAnnotations = nil
		Expect(k8sClient.Update(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		scaledObject = getScaledObject(ctx, namespace, worker.Name)
		Expect(scaledObject.GetAnnotations()).NotTo(HaveKey(kedaPausedAnnotation))
	})

	It("keeps KEDA's ScaledObject label so the operator and KEDA stop rewriting the object", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-keda-label", namespace)
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		// Exercise a fallback without an explicit behavior.
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:  true,
			Fallback: &bbv1.KEDAFallbackSpec{FailureThreshold: 3, Replicas: 1},
			Prometheus: bbv1.PrometheusAutoscalingSpec{
				ServerAddress:      victoriaMetricsAddress,
				InstanceNamePrefix: remoteExecutionPrefix,
			},
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		scaledObject := getScaledObject(ctx, namespace, worker.Name)
		behavior, found, err := unstructured.NestedString(scaledObject.Object, "spec", "fallback", "behavior")
		Expect(err).NotTo(HaveOccurred())
		Expect(found).To(BeTrue(), "the KEDA CRD defaults fallback.behavior")
		Expect(behavior).To(Equal("static"))

		By("acting as KEDA's ensureScaledObjectLabel, a full typed Update")
		labels := scaledObject.GetLabels()
		labels[kedaNameLabel] = worker.Name
		scaledObject.SetLabels(labels)
		Expect(unstructured.SetNestedMap(scaledObject.Object, map[string]any{}, "spec", "advanced", "scalingModifiers")).To(Succeed())
		Expect(k8sClient.Update(ctx, scaledObject)).To(Succeed())

		generations := make([]int64, 0, 3)
		resourceVersions := make([]string, 0, 3)
		patches := make([]int, 0, 3)
		for range 3 {
			patches = append(patches, reconcileWorkerCountingScaledObjectPatches(ctx, worker))
			scaledObject = getScaledObject(ctx, namespace, worker.Name)
			Expect(scaledObject.GetLabels()).To(HaveKeyWithValue(kedaNameLabel, worker.Name))
			Expect(scaledObject.GetLabels()).To(HaveKeyWithValue(labelWorker, worker.Name))
			generations = append(generations, scaledObject.GetGeneration())
			resourceVersions = append(resourceVersions, scaledObject.GetResourceVersion())
		}
		Expect(generations[2]).To(Equal(generations[1]))
		Expect(resourceVersions[2]).To(Equal(resourceVersions[1]))
		Expect(patches[1:]).To(Equal([]int{0, 0}), "a converged ScaledObject must not be patched")
	})

	It("does not create a generated ConfigMap when the RbeWorker spec is invalid", func() {
		createCommonConfigMap(ctx, namespace)
		worker := generatedWorker("worker-invalid-spec", namespace)
		worker.Spec.Docker = bbv1.DockerSpec{
			Mode: bbv1.DockerModeDind,
		}
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())

		reconcileWorker(ctx, worker)

		cm := &corev1.ConfigMap{}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name + "-config", Namespace: namespace}, cm)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "invalid spec must not create a generated ConfigMap")

		stored := getWorker(ctx, namespace, worker.Name)
		configReady := meta.FindStatusCondition(stored.Status.Conditions, conditionConfigReady)
		Expect(configReady).NotTo(BeNil())
		Expect(configReady.Status).To(Equal(metav1.ConditionFalse))
		Expect(configReady.Reason).To(Equal(reasonSpecInvalid))
	})

	It("deletes the generated ConfigMap when switching from generated to files mode", func() {
		createCommonConfigMap(ctx, namespace)
		source := &corev1.ConfigMap{
			Name: customWorkerConfig, Namespace: namespace,
			Data: map[string]string{
				workerJSONNet: "{}",
				runnerJSONNet: "{}",
			},
		}
		Expect(k8sClient.Create(ctx, source)).To(Succeed())

		worker := generatedWorker("worker-switch-mode", namespace)
		Expect(k8sClient.Create(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)

		_ = getConfigMap(ctx, namespace, worker.Name+"-config")

		worker = getWorker(ctx, namespace, worker.Name)
		worker.Spec.Config.Generated = nil
		worker.Spec.Config.Files = &bbv1.FilesConfigSpec{
			ConfigMapName:    customWorkerConfig,
			WorkerConfigPath: workerJSONNet,
			RunnerConfigPath: runnerJSONNet,
		}
		Expect(k8sClient.Update(ctx, worker)).To(Succeed())
		reconcileWorker(ctx, worker)

		cm := &corev1.ConfigMap{}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: worker.Name + "-config", Namespace: namespace}, cm)
		Expect(apierrors.IsNotFound(err)).To(BeTrue(), "switching to files mode must delete the generated ConfigMap")
		Expect(getWorker(ctx, namespace, worker.Name).Status.ConfigMapName).To(Equal(customWorkerConfig))
	})
})

func createCommonConfigMap(ctx context.Context, namespace string) {
	Expect(k8sClient.Create(ctx, &corev1.ConfigMap{
		Name: testCommonConfigMapName, Namespace: namespace,
		Data: map[string]string{
			commonLibsonnetKey: "{}",
		},
	})).To(Succeed())
}

func generatedWorker(name, namespace string) *bbv1.RbeWorker {
	concurrency := int32(2)
	return &bbv1.RbeWorker{
		Name: name, Namespace: namespace,
		Spec: bbv1.RbeWorkerSpec{
			Config: bbv1.WorkerConfigSpec{
				Generated: &bbv1.GeneratedConfigSpec{
					CommonConfigMapName: testCommonConfigMapName,
					Concurrency:         &concurrency,
				},
			},
			Images: bbv1.WorkerImagesSpec{
				Worker:          "example.com/buildbarn/bb_worker:test",
				Runner:          "example.com/buildbarn/runner:test",
				RunnerInstaller: "example.com/buildbarn/runner-installer:test",
			},
		},
	}
}

func reconcileWorker(ctx context.Context, worker *bbv1.RbeWorker) {
	reconcileWorkerWithPolicy(ctx, worker, SpecPolicy{})
}

func reconcileWorkerWithPolicy(ctx context.Context, worker *bbv1.RbeWorker, policy SpecPolicy) {
	reconciler := &RbeWorkerReconciler{
		Client: k8sClient,
		Scheme: k8sClient.Scheme(),
		Policy: policy,
	}
	_, err := reconciler.Reconcile(ctx, reconcile.Request{
		Name: worker.Name, Namespace: worker.Namespace,
	})
	Expect(err).NotTo(HaveOccurred())
}

// reconcileWorkerCountingScaledObjectPatches reconciles once and returns how many
// patches the reconciler sent for ScaledObjects. The API server drops a patch that
// changes nothing, so the count is the only way to see one.
func reconcileWorkerCountingScaledObjectPatches(ctx context.Context, worker *bbv1.RbeWorker) int {
	watchClient, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
	Expect(err).NotTo(HaveOccurred())
	patches := 0
	countingClient := interceptor.NewClient(watchClient, interceptor.Funcs{
		Patch: func(ctx context.Context, c client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
			if obj.GetObjectKind().GroupVersionKind() == kedaScaledObjectGVK {
				patches++
			}
			return c.Patch(ctx, obj, patch, opts...)
		},
	})
	reconciler := &RbeWorkerReconciler{
		Client: countingClient,
		Scheme: k8sClient.Scheme(),
	}
	_, err = reconciler.Reconcile(ctx, reconcile.Request{
		Name: worker.Name, Namespace: worker.Namespace,
	})
	Expect(err).NotTo(HaveOccurred())
	return patches
}

func getScaledObject(ctx context.Context, namespace, name string) *unstructured.Unstructured {
	scaledObject := &unstructured.Unstructured{}
	scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, scaledObject)).To(Succeed())
	return scaledObject
}

func getWorker(ctx context.Context, namespace, name string) *bbv1.RbeWorker {
	worker := &bbv1.RbeWorker{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, worker)).To(Succeed())
	return worker
}

func getConfigMap(ctx context.Context, namespace, name string) *corev1.ConfigMap {
	configMap := &corev1.ConfigMap{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, configMap)).To(Succeed())
	return configMap
}

func getDeployment(ctx context.Context, namespace, name string) *appsv1.Deployment {
	deployment := &appsv1.Deployment{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, deployment)).To(Succeed())
	return deployment
}

func containerNamed(deployment *appsv1.Deployment, name string) corev1.Container {
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Name == name {
			return container
		}
	}
	Fail(fmt.Sprintf("container %q not found; containers=%s", name, strings.Join(containerNames(deployment), ",")))
	return corev1.Container{}
}

func initContainerNamed(deployment *appsv1.Deployment, name string) corev1.Container {
	for _, container := range deployment.Spec.Template.Spec.InitContainers {
		if container.Name == name {
			return container
		}
	}
	Fail(fmt.Sprintf("init container %q not found; initContainers=%s", name, strings.Join(initContainerNames(deployment), ",")))
	return corev1.Container{}
}

func volumeNamed(deployment *appsv1.Deployment, name string) corev1.Volume {
	for _, volume := range deployment.Spec.Template.Spec.Volumes {
		if volume.Name == name {
			return volume
		}
	}
	Fail(fmt.Sprintf("volume %q not found", name))
	return corev1.Volume{}
}

func containerNames(deployment *appsv1.Deployment) []string {
	names := make([]string, 0, len(deployment.Spec.Template.Spec.Containers))
	for _, container := range deployment.Spec.Template.Spec.Containers {
		names = append(names, container.Name)
	}
	return names
}

func initContainerNames(deployment *appsv1.Deployment) []string {
	names := make([]string, 0, len(deployment.Spec.Template.Spec.InitContainers))
	for _, container := range deployment.Spec.Template.Spec.InitContainers {
		names = append(names, container.Name)
	}
	return names
}

func envValue(container corev1.Container, name string) string {
	for _, env := range container.Env {
		if env.Name == name {
			return env.Value
		}
	}
	return ""
}

func boolPtr(value bool) *bool {
	return &value
}

func initContainerNamesFromSpec(podSpec corev1.PodSpec) []string {
	names := make([]string, 0, len(podSpec.InitContainers))
	for _, container := range podSpec.InitContainers {
		names = append(names, container.Name)
	}
	return names
}

func privilegedSecurityContext() *corev1.SecurityContext {
	privileged := true
	return &corev1.SecurityContext{Privileged: &privileged}
}

func triggerNamed(triggers []any, name string) map[string]any {
	for _, trigger := range triggers {
		triggerMap := trigger.(map[string]any)
		if triggerMap[nameKey] == name {
			return triggerMap
		}
	}
	return nil
}
