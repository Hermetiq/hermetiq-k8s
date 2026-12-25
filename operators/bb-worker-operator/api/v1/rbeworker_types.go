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

package v1

import (
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// RbeWorkerSpec defines the desired state of RbeWorker.
//
// +kubebuilder:validation:XValidation:rule="!has(self.runner) || !has(self.runner.actionNetwork) || !has(self.runner.actionNetwork.mode) || self.runner.actionNetwork.mode != 'loopback-only' || has(self.config.generated)",message="runner.actionNetwork.mode loopback-only requires config.generated"
// +kubebuilder:validation:XValidation:rule="!has(self.runner) || !has(self.runner.actionNetwork) || !has(self.runner.actionNetwork.mode) || self.runner.actionNetwork.mode != 'loopback-only' || !has(self.docker) || !has(self.docker.mode) || self.docker.mode == 'disabled'",message="runner.actionNetwork.mode loopback-only requires docker.mode disabled"
// +kubebuilder:validation:XValidation:rule="!has(self.runner) || !has(self.runner.actionNetwork) || !has(self.runner.actionNetwork.mode) || self.runner.actionNetwork.mode != 'loopback-only' || !has(self.pod) || !has(self.pod.hostUsers) || self.pod.hostUsers",message="runner.actionNetwork.mode loopback-only cannot be combined with pod.hostUsers false"
type RbeWorkerSpec struct {
	// +optional
	// +kubebuilder:default=0
	// +kubebuilder:validation:Minimum=0
	Replicas *int32 `json:"replicas,omitempty"`

	// ManageReplicas controls whether the operator writes Deployment.spec.replicas.
	// Set this to false when an external HPA or KEDA ScaledObject owns scaling.
	//
	// +optional
	// +kubebuilder:default=true
	ManageReplicas *bool `json:"manageReplicas,omitempty"`

	// Strategy configures how worker pods are replaced during rollouts.
	// Defaults to RollingUpdate with 25% maxSurge and 25% maxUnavailable.
	//
	// +optional
	Strategy *appsv1.DeploymentStrategy `json:"strategy,omitempty"`

	// MinReadySeconds is the minimum number of seconds for which a newly
	// created worker pod should be ready without any of its containers crashing
	// for it to be considered available.
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	MinReadySeconds *int32 `json:"minReadySeconds,omitempty"`

	// RevisionHistoryLimit is the number of old ReplicaSets to retain to allow
	// rollback. Defaults to 10.
	//
	// +optional
	// +kubebuilder:validation:Minimum=0
	RevisionHistoryLimit *int32 `json:"revisionHistoryLimit,omitempty"`

	// ProgressDeadlineSeconds is the maximum time in seconds for the worker
	// Deployment to make progress before it is considered failed. Defaults to 600.
	//
	// +optional
	// +kubebuilder:validation:Minimum=1
	ProgressDeadlineSeconds *int32 `json:"progressDeadlineSeconds,omitempty"`

	// +required
	Config WorkerConfigSpec `json:"config"`

	// +required
	Images WorkerImagesSpec `json:"images"`

	// +optional
	Worker ContainerTuningSpec `json:"worker,omitempty"`

	// +optional
	Runner RunnerSpec `json:"runner,omitempty"`

	// +optional
	Docker DockerSpec `json:"docker,omitempty"`

	// +optional
	Storage WorkerStorageSpec `json:"storage,omitempty"`

	// +optional
	Pod WorkerPodSpec `json:"pod,omitempty"`

	// +optional
	Autoscaling *AutoscalingSpec `json:"autoscaling,omitempty"`
}

// WorkerConfigSpec chooses how the worker Jsonnet files are supplied.
//
// +kubebuilder:validation:XValidation:rule="has(self.generated) != has(self.files)",message="exactly one of generated or files is required"
type WorkerConfigSpec struct {
	// +optional
	Generated *GeneratedConfigSpec `json:"generated,omitempty"`

	// +optional
	Files *FilesConfigSpec `json:"files,omitempty"`

	// +optional
	// +kubebuilder:default=true
	RolloutOnChange *bool `json:"rolloutOnChange,omitempty"`
}

// GeneratedConfigSpec renders standard Buildbarn worker Jsonnet from common
// worker-pool inputs.
type GeneratedConfigSpec struct {
	// +optional
	// +kubebuilder:default="buildbarn-worker-v1"
	Template string `json:"template,omitempty"`

	// +required
	// +kubebuilder:validation:MinLength=1
	CommonConfigMapName string `json:"commonConfigMapName"`

	// +optional
	CommonItems []corev1.KeyToPath `json:"commonItems,omitempty"`

	// +optional
	// +kubebuilder:validation:MinLength=1
	WorkerConfigPath string `json:"workerConfigPath,omitempty"`

	// +optional
	// +kubebuilder:validation:MinLength=1
	RunnerConfigPath string `json:"runnerConfigPath,omitempty"`

	// +listType=map
	// +listMapKey=name
	// +optional
	PlatformProperties []PlatformProperty `json:"platformProperties,omitempty"`

	// +optional
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	Concurrency *int32 `json:"concurrency,omitempty"`

	// SizeClass is this pool's size relative to other pools serving the SAME
	// platform (recommend: the worker's CPU core count). Pools with the same
	// platform but different sizeClass form multiple size-class queues that
	// bb-scheduler's feedback-driven analyzer + the ISCC use to pick the initial
	// class. 0 (or unset) => "all workers the same size" (no size-class routing).
	// +optional
	// +kubebuilder:validation:Minimum=0
	SizeClass *int32 `json:"sizeClass,omitempty"`

	// InstanceNamePrefix is the Buildbarn instance name prefix the pool's
	// workers register under (bb_worker RunnerConfiguration
	// instance_name_prefix). The workers then only receive operations whose
	// instance name starts with this prefix, compared as whole "/"-separated
	// components, so a pool can serve a single tenant's instance name. Empty
	// (the default) serves every instance name.
	//
	// bb-scheduler needs a predeclaredPlatformQueues entry with the same
	// prefix and platform for the pool to serve multiple size classes or to
	// scale from zero. The generated KEDA query watches this prefix unless
	// autoscaling.prometheus.instanceNamePrefix is set.
	// +optional
	// +kubebuilder:validation:Pattern=`^([^/]+(/[^/]+)*)?$`
	InstanceNamePrefix string `json:"instanceNamePrefix,omitempty"`

	// +optional
	EnvironmentVariables map[string]string `json:"environmentVariables,omitempty"`

	// +optional
	// +kubebuilder:validation:Minimum=1
	InputDownloadConcurrency *int32 `json:"inputDownloadConcurrency,omitempty"`

	// +optional
	// +kubebuilder:validation:Minimum=1
	OutputUploadConcurrency *int32 `json:"outputUploadConcurrency,omitempty"`

	// +optional
	CompletedActionLoggerAddress string `json:"completedActionLoggerAddress,omitempty"`

	// SchedulerAddress overrides the Buildbarn scheduler gRPC endpoint used in
	// generated worker Jsonnet. When unset, the generated config uses
	// common.scheduler if defined in common.libsonnet, or falls back to
	// "scheduler:8983".
	// +optional
	SchedulerAddress string `json:"schedulerAddress,omitempty"`

	// DefaultExecutionTimeout sets defaultExecutionTimeout on each runner entry
	// in generated worker Jsonnet (e.g. "1800s").
	// +optional
	// +kubebuilder:validation:Pattern=`^[0-9]+(\.[0-9]+)?s$`
	DefaultExecutionTimeout string `json:"defaultExecutionTimeout,omitempty"`

	// MaximumExecutionTimeout sets maximumExecutionTimeout on each runner entry
	// in generated worker Jsonnet (e.g. "3600s").
	// +optional
	// +kubebuilder:validation:Pattern=`^[0-9]+(\.[0-9]+)?s$`
	MaximumExecutionTimeout string `json:"maximumExecutionTimeout,omitempty"`

	// +optional
	VirtualBuildDirectory *VirtualBuildDirectorySpec `json:"virtualBuildDirectory,omitempty"`

	// NativeBuildDirectory sizes the cache behind the native build directory
	// that the operator renders whenever virtualBuildDirectory is omitted.
	// bb_worker hardlinks every input file into the action's input root from
	// this cache, so an input root with more files or bytes than the cache
	// holds is downloaded again for every action. The controller rejects this
	// block on a pool that sets virtualBuildDirectory.
	// +optional
	NativeBuildDirectory *NativeBuildDirectorySpec `json:"nativeBuildDirectory,omitempty"`

	// Prefetching makes the worker read each action's recorded input-root access
	// pattern from the File System Access Cache (FSAC) and warm those paths
	// before the action runs, instead of faulting them in one lazy FUSE read at
	// a time. Presence of the block enables the feature.
	//
	// Requires BOTH:
	//   - virtualBuildDirectory set on this pool. Prefetching only means
	//     anything for the virtual build directory; a native build directory
	//     already materializes the whole input root up front. The controller
	//     rejects prefetching on a native pool.
	//   - fileSystemAccessCache present in the common.libsonnet this pool
	//     imports, i.e. storage.persistence.fsac.enabled=true in the buildbarn
	//     chart. Without it the generated Jsonnet has no store to point at and
	//     the worker fails to start.
	// +optional
	Prefetching *PrefetchingSpec `json:"prefetching,omitempty"`

	// PersistentWorkers lets the pool keep compilers and other build tools
	// running between actions (https://bazel.build/remote/persistent).
	// Presence of the block enables the feature. Everything else about the pool
	// works as usual: platformProperties select its actions, and
	// instanceNamePrefix makes it private.
	//
	// Bazel adds the property "persistentWorkerKey" to the platform of actions
	// that can use a persistent worker. Its value differs between tools, so it
	// can't be listed in platformProperties. bb-scheduler needs a
	// platformPropertyPresence action router that sends these actions to the
	// platform that this pool advertises.
	//
	// Requires bb_worker and bb_runner images built from Hermetiq's fork of
	// bb-remote-execution. The upstream ones reject the configuration.
	// +optional
	PersistentWorkers *PersistentWorkersSpec `json:"persistentWorkers,omitempty"`

	// CASCache sizes the worker-local read-caching CAS (/storage-worker-cas)
	// that sits in front of the cluster CAS. When unset, the generated config
	// uses a 1 GiB key_location_map (maximumGetAttempts=16,
	// maximumPutAttempts=64) and a 16 GiB blocks file.
	// +optional
	CASCache *CASCacheSpec `json:"casCache,omitempty"`

	// +optional
	Runner GeneratedRunnerConfigSpec `json:"runner,omitempty"`
}

// CASCacheSpec sizes the worker-local read-caching CAS in generated Buildbarn
// worker Jsonnet.
type CASCacheSpec struct {
	// KeyLocationMapSizeBytes sizes the on-disk lossy hash map that indexes
	// chunks stored in the worker-local CAS. A map that fills before the
	// backing blocks file rotates old blocks cannot evict entries as expired
	// and starts dropping new insertions once probe attempts are exhausted.
	// +optional
	// +kubebuilder:default=1073741824
	// +kubebuilder:validation:Minimum=1
	KeyLocationMapSizeBytes *int64 `json:"keyLocationMapSizeBytes,omitempty"`

	// KeyLocationMapMaximumGetAttempts caps linear/robin-hood probe attempts
	// when looking up a digest in the worker-local CAS key_location_map.
	// Buildbarn stores this limit in an unsigned 8-bit integer.
	// +optional
	// +kubebuilder:default=16
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=255
	KeyLocationMapMaximumGetAttempts *int32 `json:"keyLocationMapMaximumGetAttempts,omitempty"`

	// KeyLocationMapMaximumPutAttempts caps probe displacements when inserting
	// a digest into the worker-local CAS key_location_map.
	// +optional
	// +kubebuilder:default=64
	// +kubebuilder:validation:Minimum=1
	KeyLocationMapMaximumPutAttempts *int32 `json:"keyLocationMapMaximumPutAttempts,omitempty"`

	// BlocksSizeBytes sizes the circular on-disk blocks file that stores
	// cached chunks in the worker-local CAS.
	// +optional
	// +kubebuilder:default=17179869184
	// +kubebuilder:validation:Minimum=1
	BlocksSizeBytes *int64 `json:"blocksSizeBytes,omitempty"`
}

// PersistentWorkersSpec configures the persistent workers of a pool. They run
// in the runner container and are shared by all actions of a pod, but never
// between instance names.
type PersistentWorkersSpec struct {
	// MaximumCount caps the persistent workers a pod keeps, both busy and idle.
	// When an action needs one that isn't running, the one that has been idle
	// longest is stopped. Every tool needs its own, so this can't be lower than
	// the pool's concurrency. Defaults to twice the concurrency.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaximumCount *int32 `json:"maximumCount,omitempty"`

	// MaximumMemorySizeBytes stops idle persistent workers, starting with the
	// one that has been idle longest, when all of them together use more memory
	// than this. Busy ones are never stopped, so keep it below the runner
	// container's memory limit. Omitted by default, which sets no limit.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaximumMemorySizeBytes *int64 `json:"maximumMemorySizeBytes,omitempty"`

	// SessionLeaseDuration is how long persistent workers keep running after
	// the bb_worker that started them crashed. At least 10s.
	// +optional
	// +kubebuilder:default="60s"
	// +kubebuilder:validation:Pattern=`^[0-9]+(\.[0-9]+)?s$`
	SessionLeaseDuration string `json:"sessionLeaseDuration,omitempty"`
}

// PrefetchingSpec configures FSAC-driven input prefetching in generated
// Buildbarn worker Jsonnet.
type PrefetchingSpec struct {
	// BloomFilterBitsPerPath trades FSAC space against false positives: each
	// path in the recorded access pattern costs this many bits, and more bits
	// means fewer spurious prefetches of files the action never reads.
	// +optional
	// +kubebuilder:default=14
	// +kubebuilder:validation:Minimum=1
	BloomFilterBitsPerPath *int32 `json:"bloomFilterBitsPerPath,omitempty"`

	// BloomFilterMaximumSizeBytes caps a single action's filter. Actions whose
	// input roots cannot be described within the cap fall back to lazy reads
	// rather than failing. This is also the worst-case FSAC object size, so it
	// drives FSAC key-location-map sizing on the storage side.
	// +optional
	// +kubebuilder:default=65536
	// +kubebuilder:validation:Minimum=1
	BloomFilterMaximumSizeBytes *int64 `json:"bloomFilterMaximumSizeBytes,omitempty"`
}

// FilesConfigSpec references user-managed Jsonnet files.
type FilesConfigSpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	ConfigMapName string `json:"configMapName"`

	// +optional
	Items []corev1.KeyToPath `json:"items,omitempty"`

	// +required
	// +kubebuilder:validation:MinLength=1
	WorkerConfigPath string `json:"workerConfigPath"`

	// +required
	// +kubebuilder:validation:MinLength=1
	RunnerConfigPath string `json:"runnerConfigPath"`
}

// PlatformProperty is a Buildbarn platform property advertised by a worker.
type PlatformProperty struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`

	// +required
	Value string `json:"value"`
}

// NativeBuildDirectorySpec sizes the hardlinking cache of a native build
// directory. Both limits evict least recently used files; an action whose
// input root exceeds them still runs, but re-downloads what was evicted.
type NativeBuildDirectorySpec struct {
	// MaximumCacheFileCount caps the number of files kept in the cache.
	// +optional
	// +kubebuilder:default=100000
	// +kubebuilder:validation:Minimum=1
	MaximumCacheFileCount *int64 `json:"maximumCacheFileCount,omitempty"`

	// MaximumCacheSizeBytes caps the total size of the files kept in the
	// cache. The cache shares the worker volume with the build directory, so
	// size that volume for this plus the outputs of concurrent actions.
	// +optional
	// +kubebuilder:default=5368709120
	// +kubebuilder:validation:Minimum=1
	MaximumCacheSizeBytes *int64 `json:"maximumCacheSizeBytes,omitempty"`
}

// VirtualBuildDirectorySpec configures the common Buildbarn virtual build
// directory path used by FUSE-backed workers.
type VirtualBuildDirectorySpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	FilePoolPath string `json:"filePoolPath"`

	// +required
	// +kubebuilder:validation:Minimum=1
	FilePoolSizeBytes int64 `json:"filePoolSizeBytes"`

	// +required
	// +kubebuilder:validation:Minimum=1
	MaximumFilePoolFileCount int64 `json:"maximumFilePoolFileCount"`

	// +required
	// +kubebuilder:validation:Minimum=1
	MaximumFilePoolSizeBytes int64 `json:"maximumFilePoolSizeBytes"`

	// +optional
	// +kubebuilder:default="3600s"
	MaximumExecutionTimeoutCompensation string `json:"maximumExecutionTimeoutCompensation,omitempty"`

	// +optional
	// +kubebuilder:default="60s"
	MaximumWritableFileUploadDelay string `json:"maximumWritableFileUploadDelay,omitempty"`

	// +optional
	ShuffleDirectoryListings *bool `json:"shuffleDirectoryListings,omitempty"`

	// +optional
	FUSE VirtualBuildDirectoryFUSESpec `json:"fuse,omitempty"`
}

// VirtualBuildDirectoryFUSESpec configures FUSE mount behavior in generated
// Buildbarn worker Jsonnet.
type VirtualBuildDirectoryFUSESpec struct {
	// +optional
	// +kubebuilder:default="300s"
	DirectoryEntryValidity string `json:"directoryEntryValidity,omitempty"`

	// +optional
	// +kubebuilder:default="300s"
	InodeAttributeValidity string `json:"inodeAttributeValidity,omitempty"`

	// +optional
	// +kubebuilder:default=true
	AllowOther *bool `json:"allowOther,omitempty"`

	// +optional
	// +kubebuilder:default="DIRECT"
	MountMethod string `json:"mountMethod,omitempty"`

	// MaximumBackgroundTasks caps the asynchronous FUSE requests (mostly
	// page-cache readahead and writeback) the kernel keeps in flight against
	// the build directory mount (the FUSE max_background setting). The kernel
	// default is 12, and it throttles other async requests once more than
	// three quarters of the limit are queued, so a mount shared by many
	// concurrent actions stalls reads at the default. Reasonable starting points
	// are 128 per runner vCPU or 128 per concurrent action, whichever is larger.
	// Omitted by default, which leaves the bb_worker default in place.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaximumBackgroundTasks *int32 `json:"maximumBackgroundTasks,omitempty"`

	// LinuxBackingDevInfoTunables sets files under the mount's
	// /sys/class/bdi/<major>:<minor>/ directory, such as max_ratio and
	// strict_limit, to raise the mount's share of the kernel write-back cache.
	// Buildbarn documents max_ratio "10" with strict_limit "0" for random
	// access writes on large runners. strict_limit requires Linux 6.2 or
	// newer, and the worker container needs write access to /sys, so enable it
	// only on nodes where both hold. Omitted by default.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	LinuxBackingDevInfoTunables map[string]string `json:"linuxBackingDevInfoTunables,omitempty"`
}

// GeneratedRunnerConfigSpec configures generated runner Jsonnet.
type GeneratedRunnerConfigSpec struct {
	// +optional
	RunCommandsAs *RunCommandsAsSpec `json:"runCommandsAs,omitempty"`

	// +optional
	SetTmpdirEnvironmentVariable *bool `json:"setTmpdirEnvironmentVariable,omitempty"`
}

// RunCommandsAsSpec configures the user and group for commands spawned by the
// Buildbarn runner.
type RunCommandsAsSpec struct {
	// +required
	// +kubebuilder:validation:Minimum=0
	UserID int64 `json:"userID"`

	// +required
	// +kubebuilder:validation:Minimum=0
	GroupID int64 `json:"groupID"`
}

// WorkerImagesSpec configures images used by the managed worker pod.
type WorkerImagesSpec struct {
	// Worker is the container image for bb_worker. When unset, the operator
	// falls back to the workerImage key in the referenced config ConfigMap.
	//
	// +optional
	Worker string `json:"worker,omitempty"`

	// +required
	// +kubebuilder:validation:MinLength=1
	Runner string `json:"runner"`

	// RunnerInstaller is the init container image that copies bb_runner into /bb.
	// When unset and runner installer is enabled, the operator falls back to the
	// runnerInstallerImage key in the referenced config ConfigMap. When
	// runner.actionNetwork.mode is loopback-only it falls back to the
	// runnerNetworkInstallerImage key instead, since that image must also
	// provide bb_runner_network.
	//
	// +optional
	RunnerInstaller string `json:"runnerInstaller,omitempty"`

	// +optional
	VolumeInit string `json:"volumeInit,omitempty"`
}

// ContainerTuningSpec configures common container-level settings.
type ContainerTuningSpec struct {
	// +optional
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// +optional
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`

	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// +optional
	EnvFrom []corev1.EnvFromSource `json:"envFrom,omitempty"`

	// +optional
	ExtraVolumeMounts []corev1.VolumeMount `json:"extraVolumeMounts,omitempty"`

	// +optional
	LivenessProbe *corev1.Probe `json:"livenessProbe,omitempty"`

	// +optional
	ReadinessProbe *corev1.Probe `json:"readinessProbe,omitempty"`

	// +optional
	StartupProbe *corev1.Probe `json:"startupProbe,omitempty"`

	// +optional
	Lifecycle *corev1.Lifecycle `json:"lifecycle,omitempty"`
}

// RunnerSpec configures the worker pod's runner container.
//
// +kubebuilder:validation:XValidation:rule="!has(self.actionNetwork) || !has(self.actionNetwork.mode) || self.actionNetwork.mode != 'loopback-only' || ((!has(self.command) || size(self.command) == 0) && (!has(self.args) || size(self.args) == 0))",message="actionNetwork.mode loopback-only cannot be combined with command or args"
// +kubebuilder:validation:XValidation:rule="!has(self.actionNetwork) || !has(self.actionNetwork.mode) || self.actionNetwork.mode != 'loopback-only' || !has(self.installerEnabled) || self.installerEnabled",message="actionNetwork.mode loopback-only requires installerEnabled"
type RunnerSpec struct {
	ContainerTuningSpec `json:",inline"`

	// +optional
	Command []string `json:"command,omitempty"`

	// +optional
	Args []string `json:"args,omitempty"`

	// +optional
	InstallerEnabled *bool `json:"installerEnabled,omitempty"`

	// ActionNetwork restricts where build actions can connect. The runner and
	// worker daemons keep the pod's normal network access.
	//
	// +optional
	ActionNetwork *ActionNetworkSpec `json:"actionNetwork,omitempty"`
}

// ActionNetworkMode selects which destinations build actions can reach.
//
// +kubebuilder:validation:Enum=unrestricted;loopback-only
type ActionNetworkMode string

const (
	// ActionNetworkUnrestricted leaves action traffic to the pod's network.
	ActionNetworkUnrestricted ActionNetworkMode = "unrestricted"
	// ActionNetworkLoopbackOnly rejects action traffic that does not use the
	// pod's loopback interface.
	ActionNetworkLoopbackOnly ActionNetworkMode = "loopback-only"
)

// ActionNetworkSpec configures network isolation for build actions.
//
// In loopback-only mode the runner container starts as root through
// bb_runner_network, which installs an nftables rule rejecting non-loopback
// traffic from the action user, drops its setup privileges and execs bb_runner.
// It requires generated config, the runner installer (whose image must provide
// bb_runner_network), Docker mode disabled and host user namespaces. Actions
// run as config.generated.runner.runCommandsAs, which defaults to UID 65534,
// GID 0; the operator manages the runner container's user, group and
// capabilities.
type ActionNetworkSpec struct {
	// Mode selects which destinations build actions can reach.
	//
	// +optional
	// +kubebuilder:default=unrestricted
	Mode ActionNetworkMode `json:"mode,omitempty"`
}

// DockerMode selects the Docker daemon integration mode for Testcontainers
// style worker pools.
//
// +kubebuilder:validation:Enum=disabled;dind;sysbox
type DockerMode string

const (
	// DockerModeDisabled disables Docker-specific pod wiring.
	DockerModeDisabled DockerMode = "disabled"
	// DockerModeDind runs Docker in a privileged sidecar.
	DockerModeDind DockerMode = "dind"
	// DockerModeSysbox runs Docker inside the runner container under Sysbox.
	DockerModeSysbox DockerMode = "sysbox"
)

// DockerSpec configures Docker-capable worker pool behavior.
type DockerSpec struct {
	// +optional
	// +kubebuilder:default=disabled
	Mode DockerMode `json:"mode,omitempty"`

	// +optional
	// +kubebuilder:default="/var/run/docker.sock"
	SocketPath string `json:"socketPath,omitempty"`

	// +optional
	PreloadImages []string `json:"preloadImages,omitempty"`

	// +optional
	Dind *DindSpec `json:"dind,omitempty"`

	// +optional
	Sysbox *SysboxSpec `json:"sysbox,omitempty"`
}

// DindSpec configures Docker-in-Docker sidecar mode.
type DindSpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	Image string `json:"image"`

	// +optional
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// +optional
	// +kubebuilder:default="overlay2"
	StorageDriver string `json:"storageDriver,omitempty"`

	// +optional
	RegistryMirrors []string `json:"registryMirrors,omitempty"`

	// +optional
	ExtraArgs []string `json:"extraArgs,omitempty"`

	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`

	// +optional
	Resources corev1.ResourceRequirements `json:"resources,omitempty"`

	// +optional
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`

	// +optional
	StorageVolume *corev1.VolumeSource `json:"storageVolume,omitempty"`

	// +optional
	ExtraVolumeMounts []corev1.VolumeMount `json:"extraVolumeMounts,omitempty"`
}

// SysboxSpec configures Sysbox runner-container Docker mode.
type SysboxSpec struct {
	// +optional
	RuntimeClassName string `json:"runtimeClassName,omitempty"`

	// +optional
	HostUsers *bool `json:"hostUsers,omitempty"`

	// +optional
	// +kubebuilder:default="BUILDBARN_PRELOAD_IMAGES"
	PreloadImagesEnvName string `json:"preloadImagesEnvName,omitempty"`
}

// WorkerStorageSpec configures worker-local storage volumes and mount paths.
type WorkerStorageSpec struct {
	// +optional
	WorkerVolume *corev1.VolumeSource `json:"workerVolume,omitempty"`

	// +optional
	CASVolume *corev1.VolumeSource `json:"casVolume,omitempty"`

	// +optional
	// +kubebuilder:default="/worker"
	WorkerMountPath string `json:"workerMountPath,omitempty"`

	// +optional
	// +kubebuilder:default="/storage-worker-cas"
	CASMountPath string `json:"casMountPath,omitempty"`

	// +optional
	FUSE *FUSESpec `json:"fuse,omitempty"`
}

// FUSESpec configures the optional /dev/fuse mount used by virtual build
// directory workers.
type FUSESpec struct {
	// +optional
	// +kubebuilder:default="/dev/fuse"
	Path string `json:"path,omitempty"`

	// +optional
	// +kubebuilder:default=CharDevice
	Type corev1.HostPathType `json:"type,omitempty"`

	// +optional
	// +kubebuilder:default="/dev/fuse"
	MountPath string `json:"mountPath,omitempty"`

	// CleanupOnTermination controls a Kubernetes-native sidecar that remains
	// alive until the worker and runner containers have stopped, then lazily
	// unmounts <workerMountPath>/build on its termination signal (not preStop).
	// Ordering requires sufficient remaining pod termination grace. Cleanup prevents
	// a dead FUSE mount from blocking kubelet cleanup of the worker emptyDir. It defaults to true when
	// FUSE is configured and has no effect when FUSE is not configured. Requires
	// Kubernetes 1.29 or newer, where native sidecars are enabled by default.
	// +optional
	// +kubebuilder:default=true
	CleanupOnTermination *bool `json:"cleanupOnTermination,omitempty"`
}

// WorkerPodSpec configures pod-level settings and extension hooks.
type WorkerPodSpec struct {
	// +optional
	Labels map[string]string `json:"labels,omitempty"`

	// +optional
	Annotations map[string]string `json:"annotations,omitempty"`

	// +optional
	ServiceAccountName string `json:"serviceAccountName,omitempty"`

	// +optional
	AutomountServiceAccountToken *bool `json:"automountServiceAccountToken,omitempty"`

	// +optional
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`

	// +optional
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// +optional
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// +optional
	Affinity *corev1.Affinity `json:"affinity,omitempty"`

	// +optional
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`

	// +optional
	RuntimeClassName *string `json:"runtimeClassName,omitempty"`

	// +optional
	HostUsers *bool `json:"hostUsers,omitempty"`

	// +optional
	PriorityClassName string `json:"priorityClassName,omitempty"`

	// +optional
	SchedulerName string `json:"schedulerName,omitempty"`

	// TerminationGracePeriodSeconds is how long a terminating worker pod's
	// in-flight action can keep running before Kubernetes kills it. Defaults to
	// 60.
	// +optional
	TerminationGracePeriodSeconds *int64 `json:"terminationGracePeriodSeconds,omitempty"`

	// +optional
	SecurityContext *corev1.PodSecurityContext `json:"securityContext,omitempty"`

	// +optional
	ExtraContainers []corev1.Container `json:"extraContainers,omitempty"`

	// +optional
	ExtraInitContainers []corev1.Container `json:"extraInitContainers,omitempty"`

	// +optional
	ExtraVolumes []corev1.Volume `json:"extraVolumes,omitempty"`

	// +optional
	DNSPolicy corev1.DNSPolicy `json:"dnsPolicy,omitempty"`

	// +optional
	DNSConfig *corev1.PodDNSConfig `json:"dnsConfig,omitempty"`

	// +optional
	HostAliases []corev1.HostAlias `json:"hostAliases,omitempty"`

	// +optional
	ShareProcessNamespace *bool `json:"shareProcessNamespace,omitempty"`
}

// AutoscalingSpec configures optional KEDA-based autoscaling.
//
// +kubebuilder:validation:XValidation:rule="!has(self.minReplicas) || !has(self.maxReplicas) || self.maxReplicas >= self.minReplicas",message="maxReplicas must be greater than or equal to minReplicas"
// +kubebuilder:validation:XValidation:rule="!has(self.idleReplicas) || (has(self.minReplicas) && self.minReplicas > self.idleReplicas)",message="idleReplicas must be less than minReplicas"
type AutoscalingSpec struct {
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// ScaleDownProtection prefers idle pods for removal and adds a KEDA
	// replica floor based on the number of pods still running actions.
	// Requires generated workers, operator support and a scrape of the
	// operator metrics endpoint by the pool's Prometheus backend.
	// +optional
	ScaleDownProtection bool `json:"scaleDownProtection,omitempty"`

	// +optional
	// +kubebuilder:validation:MaxProperties=64
	ScaledObjectAnnotations map[string]string `json:"scaledObjectAnnotations,omitempty"`

	// MinReplicas is the lowest replica count KEDA scales the pool to.
	//
	// 0 allows scaling to zero, which only works if bb_scheduler keeps this
	// pool's platform queue while it has no workers: list the queue under
	// predeclaredPlatformQueues in the scheduler config. Otherwise the scheduler
	// removes the queue platformQueueWithNoWorkersTimeout (15m by default) after
	// the last worker leaves. It then rejects every action for the platform with
	// "No workers exist" before counting it, so the queue-depth trigger stays at
	// zero and the pool never scales back up.
	// +optional
	// +kubebuilder:validation:Minimum=0
	MinReplicas *int32 `json:"minReplicas,omitempty"`

	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxReplicas *int32 `json:"maxReplicas,omitempty"`

	// +optional
	// +kubebuilder:default=30
	// +kubebuilder:validation:Minimum=1
	PollingIntervalSeconds *int32 `json:"pollingIntervalSeconds,omitempty"`

	// +optional
	// +kubebuilder:default=600
	// +kubebuilder:validation:Minimum=0
	CooldownPeriodSeconds *int32 `json:"cooldownPeriodSeconds,omitempty"`

	// +optional
	// +kubebuilder:default=0
	// +kubebuilder:validation:Minimum=0
	InitialCooldownPeriodSeconds *int32 `json:"initialCooldownPeriodSeconds,omitempty"`

	// IdleReplicas scales the pool to zero while no trigger is active. Scaling
	// to zero has the same scheduler requirement as minReplicas: 0.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=0
	IdleReplicas *int32 `json:"idleReplicas,omitempty"`

	// +optional
	Fallback *KEDAFallbackSpec `json:"fallback,omitempty"`

	// +optional
	Advanced *KEDAAdvancedSpec `json:"advanced,omitempty"`

	// +required
	Prometheus PrometheusAutoscalingSpec `json:"prometheus"`

	// Cron defines KEDA cron scaling windows that act as dynamic minimum
	// replicas during predictable busy periods.
	//
	// +listType=map
	// +listMapKey=name
	// +optional
	// +kubebuilder:validation:MaxItems=32
	Cron []KEDACronTriggerSpec `json:"cron,omitempty"`

	// AdditionalTriggers are appended to the generated Prometheus trigger and any
	// typed cron triggers. Use this for KEDA scalers that do not have a dedicated
	// RbeWorker field.
	//
	// +optional
	// +kubebuilder:validation:MaxItems=32
	AdditionalTriggers []KEDATriggerSpec `json:"additionalTriggers,omitempty"`
}

// KEDAFallbackSpec configures KEDA fallback behavior.
type KEDAFallbackSpec struct {
	// +required
	// +kubebuilder:validation:Minimum=1
	FailureThreshold int32 `json:"failureThreshold"`

	// +required
	// +kubebuilder:validation:Minimum=0
	Replicas int32 `json:"replicas"`

	// +optional
	// +kubebuilder:validation:Enum=static;currentReplicas;currentReplicasIfHigher;currentReplicasIfLower;scalingModifiers
	Behavior string `json:"behavior,omitempty"`
}

// KEDAAdvancedSpec configures the KEDA ScaledObject advanced block.
type KEDAAdvancedSpec struct {
	// Defaults to true to preserve the operator's existing behavior.
	//
	// +optional
	RestoreToOriginalReplicaCount *bool `json:"restoreToOriginalReplicaCount,omitempty"`

	// +optional
	HorizontalPodAutoscalerConfig *KEDAHorizontalPodAutoscalerConfig `json:"horizontalPodAutoscalerConfig,omitempty"`

	// +optional
	ScalingModifiers *KEDAScalingModifiersSpec `json:"scalingModifiers,omitempty"`
}

// KEDAHorizontalPodAutoscalerConfig configures the HPA created by KEDA.
type KEDAHorizontalPodAutoscalerConfig struct {
	// +optional
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name,omitempty"`

	// +optional
	Behavior *autoscalingv2.HorizontalPodAutoscalerBehavior `json:"behavior,omitempty"`
}

// KEDAScalingModifiersSpec configures KEDA composite metrics.
type KEDAScalingModifiersSpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	Target string `json:"target"`

	// +optional
	ActivationTarget string `json:"activationTarget,omitempty"`

	// +optional
	// +kubebuilder:validation:Enum=AverageValue;Value
	MetricType string `json:"metricType,omitempty"`

	// +required
	// +kubebuilder:validation:MinLength=1
	Formula string `json:"formula"`
}

// KEDACronTriggerSpec configures a KEDA cron trigger.
//
// +kubebuilder:validation:XValidation:rule="self.start != self.end",message="start and end must be different"
type KEDACronTriggerSpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`

	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Timezone string `json:"timezone"`

	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Start string `json:"start"`

	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	End string `json:"end"`

	// +required
	// +kubebuilder:validation:Minimum=1
	DesiredReplicas int32 `json:"desiredReplicas"`
}

// KEDATriggerSpec configures an additional KEDA trigger.
type KEDATriggerSpec struct {
	// +optional
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name,omitempty"`

	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Type string `json:"type"`

	// +optional
	// +kubebuilder:validation:Enum=AverageValue;Value;Utilization
	MetricType string `json:"metricType,omitempty"`

	// +required
	// +kubebuilder:validation:MaxProperties=64
	Metadata map[string]string `json:"metadata"`

	// +optional
	AuthenticationRef *KEDAAuthenticationRef `json:"authenticationRef,omitempty"`

	// +optional
	UseCachedMetrics *bool `json:"useCachedMetrics,omitempty"`
}

// KEDAAuthenticationRef references a KEDA TriggerAuthentication object.
type KEDAAuthenticationRef struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// +optional
	// +kubebuilder:validation:Enum=TriggerAuthentication;ClusterTriggerAuthentication
	Kind string `json:"kind,omitempty"`
}

// PrometheusAutoscalingSpec configures a KEDA Prometheus trigger.
type PrometheusAutoscalingSpec struct {
	// +required
	// +kubebuilder:validation:MinLength=1
	ServerAddress string `json:"serverAddress"`

	// +optional
	// +kubebuilder:validation:MinLength=1
	TriggerName string `json:"triggerName,omitempty"`

	// +optional
	MetricName string `json:"metricName,omitempty"`

	// +optional
	Threshold string `json:"threshold,omitempty"`

	// +optional
	ActivationThreshold string `json:"activationThreshold,omitempty"`

	// QueryWindow is the averaging window of the generated queue-depth query
	// (`avg_over_time(...[queryWindow:queryResolution])`).
	//
	// This smooths the backlog signal, and smoothing a bursty signal is the same
	// as understating it. An RBE queue goes from 0 to hundreds of tasks the
	// instant a build starts, and a mean over the window needs the whole window
	// to converge. Measured on a real build: instantaneous backlog 196 tasks,
	// the same expression at 1m read 198, at 5m it read 118 — 60% of the truth,
	// which is the difference between asking for 18 replicas and asking for 11.
	//
	// PROD: raise toward 2m-5m if worker startup is expensive and you would
	// rather queue than over-provision on a spike. Longer windows also damp
	// oscillation when tasks are short relative to pod startup.
	// +optional
	// +kubebuilder:default="1m"
	QueryWindow string `json:"queryWindow,omitempty"`

	// QueryResolution is the subquery step of the generated queue-depth query.
	// The window must hold several steps to be a meaningful average: at the
	// previous 5m/30s that was 10 samples, and 1m/15s keeps 4.
	//
	// Do not set this below the Prometheus/VictoriaMetrics scrape interval for
	// the worker pods (commonly 30s) expecting more resolution — steps between
	// scrapes resolve to the same sample and only cost query work.
	// +optional
	// +kubebuilder:default="15s"
	QueryResolution string `json:"queryResolution,omitempty"`

	// InstanceNamePrefix is the instance_name_prefix label of the queue the
	// generated query watches. Leave it unset to follow
	// spec.config.generated.instanceNamePrefix, the prefix the pool's workers
	// register under.
	// +optional
	InstanceNamePrefix string `json:"instanceNamePrefix,omitempty"`

	// SizeClass is the size_class label of the queue the generated query
	// watches. Leave it unset or "0" to follow spec.config.generated.sizeClass,
	// the queue the pool's workers register in.
	// +optional
	// +kubebuilder:default="0"
	SizeClass string `json:"sizeClass,omitempty"`

	// +optional
	Query string `json:"query,omitempty"`

	// +optional
	AuthenticationRef *KEDAAuthenticationRef `json:"authenticationRef,omitempty"`

	// +optional
	UseCachedMetrics *bool `json:"useCachedMetrics,omitempty"`

	// ExtraMetadata sets additional KEDA Prometheus scaler metadata keys (such as
	// namespace, ignoreNullValues, unsafeSsl, customHeaders, or cortexScopeOrgId).
	// Explicit fields on PrometheusAutoscalingSpec take precedence over matching
	// keys in extraMetadata.
	// +optional
	// +kubebuilder:validation:MaxProperties=64
	ExtraMetadata map[string]string `json:"extraMetadata,omitempty"`
}

// RbeWorkerStatus defines the observed state of RbeWorker.
type RbeWorkerStatus struct {
	// observedGeneration is the most recent generation reconciled into status.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// deploymentName is the name of the managed worker Deployment.
	// +optional
	DeploymentName string `json:"deploymentName,omitempty"`

	// scaledObjectName is the name of the managed KEDA ScaledObject.
	// +optional
	ScaledObjectName string `json:"scaledObjectName,omitempty"`

	// configMapName is the name of the mounted worker config ConfigMap.
	// +optional
	ConfigMapName string `json:"configMapName,omitempty"`

	// selector is the label selector for worker pods.
	// +optional
	Selector string `json:"selector,omitempty"`

	// replicas is the desired replica count reported by the Deployment.
	// +optional
	Replicas int32 `json:"replicas,omitempty"`

	// readyReplicas is the number of ready worker pod replicas.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// availableReplicas is the number of available worker pod replicas.
	// +optional
	AvailableReplicas int32 `json:"availableReplicas,omitempty"`

	// configHash is the hash currently applied to the pod template.
	// +optional
	ConfigHash string `json:"configHash,omitempty"`

	// For Kubernetes API conventions, see:
	// https://github.com/kubernetes/community/blob/master/contributors/devel/sig-architecture/api-conventions.md#typical-status-properties

	// conditions represent the current state of the RbeWorker resource.
	// Each condition has a unique type and reflects the status of a specific aspect of the resource.
	//
	// Standard condition types include:
	// - "Available": the resource is fully functional
	// - "Progressing": the resource is being created or updated
	// - "Degraded": the resource failed to reach or maintain its desired state
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced,path=rbeworkers,singular=rbeworker,shortName=rbew,categories=all;buildbarn
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=".status.conditions[?(@.type=='Ready')].status"
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=".status.replicas"
// +kubebuilder:printcolumn:name="ReadyReplicas",type=integer,JSONPath=".status.readyReplicas",priority=1
// +kubebuilder:printcolumn:name="Available",type=integer,JSONPath=".status.availableReplicas"
// +kubebuilder:printcolumn:name="ConfigMap",type=string,JSONPath=".status.configMapName",priority=1
// +kubebuilder:printcolumn:name="ScaledObject",type=string,JSONPath=".status.scaledObjectName",priority=1
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=".metadata.creationTimestamp"

// RbeWorker is the Schema for the rbeworkers API.
type RbeWorker struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of RbeWorker
	// +required
	Spec RbeWorkerSpec `json:"spec"`

	// status defines the observed state of RbeWorker
	// +optional
	Status RbeWorkerStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RbeWorkerList contains a list of RbeWorker.
type RbeWorkerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []RbeWorker `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RbeWorker{}, &RbeWorkerList{})
		return nil
	})
}
