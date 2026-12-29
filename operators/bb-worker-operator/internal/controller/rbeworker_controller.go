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
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	pathpkg "path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	bbv1 "hermetiq.com/bb-worker/api/v1"
	"hermetiq.com/bb-worker/internal/telemetry"
)

const (
	conditionReady               = "Ready"
	conditionConfigReady         = "ConfigReady"
	conditionDeploymentAvailable = "DeploymentAvailable"
	conditionAutoscalerReady     = "AutoscalerReady"
	conditionReconciling         = "Reconciling"

	reconcileResultSuccess = "success"
	reconcileResultError   = "error"

	reasonSpecInvalid = "SpecInvalid"
	// reasonNameConflict means an object with a name the RbeWorker derives
	// already exists and is not controlled by it.
	reasonNameConflict = "NameConflict"

	reconcileResultNameConflict = "name_conflict"
	// nameConflictRequeueAfter retries a blocked worker: deleting the
	// conflicting object does not trigger a reconcile, because nothing watches
	// objects the worker does not own.
	nameConflictRequeueAfter = time.Minute

	labelName      = "app.kubernetes.io/name"
	labelComponent = "app.kubernetes.io/component"
	labelManagedBy = "app.kubernetes.io/managed-by"
	labelPartOf    = "app.kubernetes.io/part-of"
	labelWorker    = "bb.hermetiq.com/worker"

	configHashAnnotation = "bb.hermetiq.com/config-hash"

	referencedConfigMapIndex = "spec.config.referencedConfigMap"

	configMountPath = "/config"
	bbMountPath     = "/bb"
	runnerBinary    = "/bb/bb_runner"

	defaultRollingUpdatePercent          = "25%"
	defaultProgressDeadlineSeconds int32 = 600
	defaultRevisionHistoryLimit    int32 = 10
	defaultProbeTimeoutSeconds     int32 = 1
	defaultProbePeriodSeconds      int32 = 10
	defaultProbeSuccessThreshold   int32 = 1
	defaultProbeFailureThreshold   int32 = 3

	// defaultTerminationGracePeriodSeconds is how long an in-flight action can
	// keep running after SIGTERM: bb_worker and bb_runner both drain, and
	// kubelet kills them when this runs out.
	defaultTerminationGracePeriodSeconds int64 = 60

	// minimumPersistentWorkerSessionLeaseSeconds is the shortest accepted
	// persistentWorkers.sessionLeaseDuration.
	minimumPersistentWorkerSessionLeaseSeconds = 10

	// nobodyID runs the operator-owned runner installer without root.
	nobodyID int64 = 65534

	commonLibsonnetKey       = "common.libsonnet"
	generatedWorkerCommonKey = "worker-common.libsonnet"
	workerImageKey           = "workerImage"
	runnerInstallerImageKey  = "runnerInstallerImage"
	bbcalAddressEnvName      = "BBCAL_ADDRESS"
	dockerHostEnvName        = "DOCKER_HOST"
	volumeConfigs            = "configs"
	rbeWorkerControllerName  = "rbeworker"
	workerName               = "worker"
	volumeWorker             = workerName
	volumeCAS                = "storage-worker-cas"
	volumeBB                 = "bb"
	volumeFuse               = "dev-fuse"
	fuseCleanupName          = "fuse-cleanup"
	volumeDockerSock         = "docker-sock"
	volumeDindStorage        = "dind-storage"

	typeKey          = "type"
	nameKey          = "name"
	metadataKey      = "metadata"
	valueKey         = "value"
	periodSecondsKey = "periodSeconds"
	trueString       = "true"

	kindConfigMap    = "ConfigMap"
	kindDeployment   = "Deployment"
	kindScaledObject = "ScaledObject"
)

var (
	kedaScaledObjectGVK = schema.GroupVersionKind{
		Group:   "keda.sh",
		Version: "v1alpha1",
		Kind:    kindScaledObject,
	}
	protobufDurationPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?s$`)
	// upstreamWorkerImagePattern matches upstream Buildbarn's images, also when
	// pulled through a mirror that keeps the repository path.
	upstreamWorkerImagePattern = regexp.MustCompile(`(^|/)buildbarn/bb-(worker|runner-installer)(:|@|$)`)
	// bdiTunableNamePattern matches the file names under
	// /sys/class/bdi/<major>:<minor>/ (max_ratio, strict_limit, ...). bb_worker
	// writes each value to the file named by its key, so the key must stay a
	// plain file name and never a path.
	bdiTunableNamePattern  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	bdiTunableValuePattern = regexp.MustCompile(`^[0-9]{1,10}$`)
)

// Recorder records operator-owned metrics.
type Recorder interface {
	RecordReconcile(ctx context.Context, mode string, autoscaling bool, result string, duration time.Duration)
	RecordError(ctx context.Context, reason string)
	RecordRender(ctx context.Context, mode string, err error)
	RecordApply(ctx context.Context, resource string, err error)
	RecordPoolConfig(pool telemetry.PoolConfig)
	ForgetPoolConfig(namespace, name string)
}

// RbeWorkerReconciler reconciles a RbeWorker object.
type RbeWorkerReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder Recorder
	// Policy limits what an RbeWorker may request in the objects the operator
	// writes. The zero value is the most restrictive policy.
	Policy            SpecPolicy
	WorkerReplacement bool
}

type resolvedConfig struct {
	configMapName        string
	workerConfigPath     string
	runnerConfigPath     string
	workerImage          string
	runnerInstallerImage string
	volume               corev1.Volume
	hash                 string
	mode                 string
}

type configNotReadyError struct {
	reason  string
	message string
	requeue bool
}

func (e *configNotReadyError) Error() string {
	return e.message
}

func reconcileResultForConfigError(reason string) string {
	switch reason {
	case reasonSpecInvalid:
		return "spec_invalid"
	case reasonNameConflict:
		return reconcileResultNameConflict
	default:
		return "config_not_ready"
	}
}

// +kubebuilder:rbac:groups=bb.hermetiq.com,resources=rbeworkers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=bb.hermetiq.com,resources=rbeworkers/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=bb.hermetiq.com,resources=rbeworkers/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=deployments,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=keda.sh,resources=scaledobjects,verbs=get;list;watch;create;update;patch;delete

// Reconcile moves cluster resources toward the desired RbeWorker state.
func (r *RbeWorkerReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	start := time.Now()
	log := logf.FromContext(ctx)
	worker := &bbv1.RbeWorker{}
	if err := r.Get(ctx, req.NamespacedName, worker); err != nil {
		r.recordPoolMetrics(req.Namespace, req.Name, nil)
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	var pool *telemetry.PoolConfig
	defer func() {
		r.recordPoolMetrics(worker.Namespace, worker.Name, pool)
	}()

	mode := configMode(worker)
	autoscalingEnabled := isAutoscalingEnabled(worker)
	result := reconcileResultSuccess
	defer func() {
		if r.Recorder != nil {
			r.Recorder.RecordReconcile(ctx, mode, autoscalingEnabled, result, time.Since(start))
		}
	}()

	status := seedStatus(worker)
	status.ObservedGeneration = worker.Generation
	status.Selector = labels.Set(selectorLabels(worker)).String()

	if err := validateRbeWorkerSpec(worker, r.Policy); err != nil {
		notReady := &configNotReadyError{}
		if errors.As(err, &notReady) {
			result = "spec_invalid"
			if r.Recorder != nil {
				r.Recorder.RecordError(ctx, notReady.reason)
			}
			setCondition(&status, conditionConfigReady, metav1.ConditionFalse, notReady.reason, notReady.message, worker.Generation)
			setCondition(&status, conditionReady, metav1.ConditionFalse, notReady.reason, notReady.message, worker.Generation)
			setCondition(&status, conditionReconciling, metav1.ConditionFalse, "Blocked", notReady.message, worker.Generation)
			return ctrl.Result{}, r.patchStatus(ctx, worker, status)
		}
		result = reconcileResultError
		if r.Recorder != nil {
			r.Recorder.RecordError(ctx, "SpecValidationFailed")
		}
		return ctrl.Result{}, fmt.Errorf("validate RbeWorker spec: %w", err)
	}

	resolved, err := r.resolveConfig(ctx, worker)
	if err != nil {
		notReady := &configNotReadyError{}
		if errors.As(err, &notReady) {
			result = reconcileResultForConfigError(notReady.reason)
			if r.Recorder != nil {
				r.Recorder.RecordError(ctx, notReady.reason)
			}
			setCondition(&status, conditionConfigReady, metav1.ConditionFalse, notReady.reason, notReady.message, worker.Generation)
			setCondition(&status, conditionReady, metav1.ConditionFalse, notReady.reason, notReady.message, worker.Generation)
			setCondition(&status, conditionReconciling, metav1.ConditionFalse, "Blocked", notReady.message, worker.Generation)
			res := ctrl.Result{}
			if notReady.reason == reasonNameConflict {
				status.ConfigMapName = ""
				status.ConfigHash = ""
				if notReady.requeue {
					res.RequeueAfter = nameConflictRequeueAfter
				}
			}
			return res, r.patchStatus(ctx, worker, status)
		}
		result = reconcileResultError
		if r.Recorder != nil {
			r.Recorder.RecordError(ctx, "ConfigResolveFailed")
		}
		return ctrl.Result{}, fmt.Errorf("resolve config: %w", err)
	}

	status.ConfigMapName = resolved.configMapName
	status.ConfigHash = resolved.hash
	setCondition(&status, conditionConfigReady, metav1.ConditionTrue, "Resolved", "RbeWorker config resolved", worker.Generation)

	deployment := buildDeployment(worker, resolved)
	op, err := controllerutil.CreateOrPatch(ctx, r.Client, deployment, func() error {
		if err := r.claimControl(worker, deployment, kindDeployment); err != nil {
			return err
		}
		deployment.Labels = mergeStringMaps(deployment.Labels, resourceLabels(worker))
		deployment.Annotations = mergeStringMaps(deployment.Annotations, deploymentAnnotations())
		spec := buildDeploymentSpec(worker, resolved)
		if !managesReplicas(worker) {
			if !deployment.CreationTimestamp.IsZero() {
				spec.Replicas = deployment.Spec.Replicas
			}
		} else if isAutoscalingEnabled(worker) {
			if deployment.CreationTimestamp.IsZero() {
				initialReplicas := defaultInt32(worker.Spec.Autoscaling.MinReplicas, 0)
				spec.Replicas = &initialReplicas
			} else {
				spec.Replicas = deployment.Spec.Replicas
			}
		}
		deployment.Spec = spec
		return nil
	})
	if conflict := nameConflict(err); conflict != nil {
		result = reconcileResultNameConflict
		status.DeploymentName = ""
		return r.blockOnNameConflict(ctx, worker, status, conditionDeploymentAvailable, conflict)
	}
	if r.Recorder != nil {
		r.Recorder.RecordApply(ctx, kindDeployment, err)
	}
	if err != nil {
		result = reconcileResultError
		if r.Recorder != nil {
			r.Recorder.RecordError(ctx, "DeploymentApplyFailed")
		}
		return ctrl.Result{}, fmt.Errorf("apply deployment: %w", err)
	}
	log.Info("Applied Deployment", "deployment", deployment.Name, "operation", op)

	status.DeploymentName = deployment.Name
	status.Replicas = deployment.Status.Replicas
	status.ReadyReplicas = deployment.Status.ReadyReplicas
	status.AvailableReplicas = deployment.Status.AvailableReplicas
	ready := setDeploymentConditions(&status, worker, deployment)

	if autoscalingEnabled {
		scaledObjectName, err := r.applyScaledObject(ctx, worker, resolved)
		if conflict := nameConflict(err); conflict != nil {
			result = reconcileResultNameConflict
			status.ScaledObjectName = ""
			return r.blockOnNameConflict(ctx, worker, status, conditionAutoscalerReady, conflict)
		}
		if err != nil {
			result = reconcileResultError
			if r.Recorder != nil {
				r.Recorder.RecordError(ctx, "ScaledObjectApplyFailed")
			}
			setCondition(&status, conditionAutoscalerReady, metav1.ConditionFalse, "ApplyFailed", err.Error(), worker.Generation)
			_ = r.patchStatus(ctx, worker, status)
			return ctrl.Result{}, fmt.Errorf("apply scaledobject: %w", err)
		}
		status.ScaledObjectName = scaledObjectName
		setCondition(&status, conditionAutoscalerReady, metav1.ConditionTrue, "Applied", "KEDA ScaledObject applied", worker.Generation)
	} else {
		if err := r.deleteScaledObject(ctx, worker); err != nil {
			result = reconcileResultError
			if r.Recorder != nil {
				r.Recorder.RecordError(ctx, "ScaledObjectDeleteFailed")
			}
			setCondition(&status, conditionAutoscalerReady, metav1.ConditionFalse, "DeleteFailed", err.Error(), worker.Generation)
			_ = r.patchStatus(ctx, worker, status)
			return ctrl.Result{}, fmt.Errorf("delete scaledobject: %w", err)
		}
		status.ScaledObjectName = ""
		setCondition(&status, conditionAutoscalerReady, metav1.ConditionTrue, "Disabled", "Autoscaling is disabled", worker.Generation)
	}

	setCondition(&status, conditionReady, ready.status, ready.reason, ready.message, worker.Generation)
	setCondition(&status, conditionReconciling, metav1.ConditionFalse, "Reconciled", "RbeWorker reconciliation completed", worker.Generation)

	// All managed resources now reflect this validated specification. A status
	// write failure does not invalidate the configuration we just applied.
	pool = poolMetricConfig(worker)
	return ctrl.Result{}, r.patchStatus(ctx, worker, status)
}

// SetupWithManager sets up the controller with the Manager.
func (r *RbeWorkerReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &bbv1.RbeWorker{}, referencedConfigMapIndex, func(obj client.Object) []string {
		return referencedConfigMaps(obj.(*bbv1.RbeWorker))
	}); err != nil {
		return fmt.Errorf("index RbeWorkers by referenced ConfigMap: %w", err)
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&bbv1.RbeWorker{}).
		Owns(&appsv1.Deployment{}).
		Owns(&corev1.ConfigMap{}).
		// The common and files ConfigMaps belong to the user, so Owns does not
		// see them. Watch them so a late ConfigMap unblocks the worker and an
		// edit rolls it out.
		Watches(&corev1.ConfigMap{}, handler.EnqueueRequestsFromMapFunc(r.rbeWorkersForConfigMap)).
		Named(rbeWorkerControllerName).
		Complete(r)
}

// referencedConfigMaps returns the user-owned ConfigMaps a worker reads its
// config from.
func referencedConfigMaps(worker *bbv1.RbeWorker) []string {
	switch {
	case worker.Spec.Config.Generated != nil:
		return []string{worker.Spec.Config.Generated.CommonConfigMapName}
	case worker.Spec.Config.Files != nil:
		return []string{worker.Spec.Config.Files.ConfigMapName}
	}
	return nil
}

func (r *RbeWorkerReconciler) rbeWorkersForConfigMap(ctx context.Context, configMap client.Object) []reconcile.Request {
	workers := &bbv1.RbeWorkerList{}
	if err := r.List(ctx, workers, client.InNamespace(configMap.GetNamespace()), client.MatchingFields{referencedConfigMapIndex: configMap.GetName()}); err != nil {
		logf.FromContext(ctx).Error(err, "Failed to list RbeWorkers referencing ConfigMap", "configmap", client.ObjectKeyFromObject(configMap))
		return nil
	}
	requests := make([]reconcile.Request, 0, len(workers.Items))
	for i := range workers.Items {
		requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&workers.Items[i])})
	}
	return requests
}

func (r *RbeWorkerReconciler) resolveConfig(ctx context.Context, worker *bbv1.RbeWorker) (resolvedConfig, error) {
	if worker.Spec.Config.Generated != nil {
		return r.resolveGeneratedConfig(ctx, worker)
	}
	return r.resolveFilesConfig(ctx, worker)
}

func (r *RbeWorkerReconciler) resolveGeneratedConfig(ctx context.Context, worker *bbv1.RbeWorker) (resolvedConfig, error) {
	generated := worker.Spec.Config.Generated
	generatedConfigMapName := fmt.Sprintf("%s-config", worker.Name)
	if generated.CommonConfigMapName == generatedConfigMapName {
		return resolvedConfig{}, &configNotReadyError{reason: reasonNameConflict, message: fmt.Sprintf("spec.config.generated.commonConfigMapName %q is the name of the ConfigMap the operator generates for this RbeWorker", generatedConfigMapName)}
	}
	commonItems := normalizedItems(generated.CommonItems, []corev1.KeyToPath{{Key: commonLibsonnetKey, Path: commonLibsonnetKey}})
	// A user may override the built-in buildbarn-worker-v1 worker-common.libsonnet
	// by projecting their own at that path via commonItems. When they do we must
	// NOT also emit the embedded default: two projections at one path make the
	// pod's projected volume invalid. Their file must implement workerConfig(config)
	// and runnerConfig(runner) (the signatures rendered below).
	userWorkerCommon := slices.ContainsFunc(commonItems, func(i corev1.KeyToPath) bool {
		return i.Path == generatedWorkerCommonKey
	})
	common := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: generated.CommonConfigMapName, Namespace: worker.Namespace}, common); err != nil {
		if apierrors.IsNotFound(err) {
			return resolvedConfig{}, &configNotReadyError{reason: "CommonConfigMapMissing", message: fmt.Sprintf("Common ConfigMap %q was not found", generated.CommonConfigMapName)}
		}
		return resolvedConfig{}, err
	}
	commonData, err := dataForItems(common, commonItems)
	if err != nil {
		return resolvedConfig{}, &configNotReadyError{reason: "CommonConfigInvalid", message: err.Error()}
	}
	workerImage, runnerInstallerImage, err := resolveWorkerImages(worker, common)
	if err != nil {
		return resolvedConfig{}, err
	}
	if err := validatePersistentWorkerImages(worker, workerImage, runnerInstallerImage); err != nil {
		return resolvedConfig{}, err
	}

	workerConfigPath := defaultString(generated.WorkerConfigPath, fmt.Sprintf("%s/worker-%s.jsonnet", configMountPath, worker.Name))
	runnerConfigPath := defaultString(generated.RunnerConfigPath, fmt.Sprintf("%s/runner-%s.jsonnet", configMountPath, worker.Name))
	workerKey := configItemPath(workerConfigPath)
	runnerKey := configItemPath(runnerConfigPath)
	data, err := renderGeneratedConfig(worker, workerKey, runnerKey, !userWorkerCommon)
	if r.Recorder != nil {
		r.Recorder.RecordRender(ctx, "generated", err)
	}
	if err != nil {
		return resolvedConfig{}, err
	}

	configMap := &corev1.ConfigMap{
		Name:      generatedConfigMapName,
		Namespace: worker.Namespace,
	}
	op, err := controllerutil.CreateOrPatch(ctx, r.Client, configMap, func() error {
		if err := r.claimControl(worker, configMap, kindConfigMap); err != nil {
			return err
		}
		configMap.Labels = resourceLabels(worker)
		configMap.Data = data
		return nil
	})
	if r.Recorder != nil && nameConflict(err) == nil {
		r.Recorder.RecordApply(ctx, kindConfigMap, err)
	}
	if err != nil {
		return resolvedConfig{}, fmt.Errorf("apply generated configmap: %w", err)
	}
	logf.FromContext(ctx).Info("Applied generated ConfigMap", "configmap", configMap.Name, "operation", op)

	hash := hashConfigData(commonData, data)
	// worker-common.libsonnet is projected from the generated ConfigMap only when
	// the user did not supply their own via commonItems (see userWorkerCommon).
	generatedItems := []corev1.KeyToPath{
		{Key: workerKey, Path: workerKey},
		{Key: runnerKey, Path: runnerKey},
	}
	if !userWorkerCommon {
		generatedItems = append(generatedItems, corev1.KeyToPath{Key: generatedWorkerCommonKey, Path: generatedWorkerCommonKey})
	}
	defaultMode := corev1.ProjectedVolumeSourceDefaultMode
	volume := corev1.Volume{
		Name: volumeConfigs,
		Projected: &corev1.ProjectedVolumeSource{
			DefaultMode: &defaultMode,
			Sources: []corev1.VolumeProjection{
				{
					ConfigMap: &corev1.ConfigMapProjection{
						Name:  generated.CommonConfigMapName,
						Items: commonItems,
					},
				},
				{
					ConfigMap: &corev1.ConfigMapProjection{
						Name:  generatedConfigMapName,
						Items: generatedItems,
					},
				},
			},
		},
	}
	return resolvedConfig{
		configMapName:        generatedConfigMapName,
		workerConfigPath:     configArgPath(workerConfigPath),
		runnerConfigPath:     configArgPath(runnerConfigPath),
		workerImage:          workerImage,
		runnerInstallerImage: runnerInstallerImage,
		volume:               volume,
		hash:                 hash,
		mode:                 "generated",
	}, nil
}

func (r *RbeWorkerReconciler) resolveFilesConfig(ctx context.Context, worker *bbv1.RbeWorker) (resolvedConfig, error) {
	files := worker.Spec.Config.Files
	if files == nil {
		return resolvedConfig{}, &configNotReadyError{reason: "ConfigMissing", message: "Either config.generated or config.files is required"}
	}
	configMap := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: files.ConfigMapName, Namespace: worker.Namespace}, configMap); err != nil {
		if apierrors.IsNotFound(err) {
			return resolvedConfig{}, &configNotReadyError{reason: "ConfigMapMissing", message: fmt.Sprintf("ConfigMap %q was not found", files.ConfigMapName)}
		}
		return resolvedConfig{}, err
	}
	items := normalizedItems(files.Items, nil)
	data, err := dataForItems(configMap, items)
	if err != nil {
		return resolvedConfig{}, &configNotReadyError{reason: "ConfigMapInvalid", message: err.Error()}
	}
	workerImage, runnerInstallerImage, err := resolveWorkerImages(worker, configMap)
	if err != nil {
		return resolvedConfig{}, err
	}
	if err := r.deleteGeneratedConfigMap(ctx, worker); err != nil {
		return resolvedConfig{}, err
	}
	defaultMode := corev1.ConfigMapVolumeSourceDefaultMode
	volumeSource := corev1.VolumeSource{
		ConfigMap: &corev1.ConfigMapVolumeSource{
			Name:        files.ConfigMapName,
			Items:       items,
			DefaultMode: &defaultMode,
		},
	}
	return resolvedConfig{
		configMapName:        files.ConfigMapName,
		workerConfigPath:     configArgPath(files.WorkerConfigPath),
		runnerConfigPath:     configArgPath(files.RunnerConfigPath),
		workerImage:          workerImage,
		runnerInstallerImage: runnerInstallerImage,
		volume:               corev1.Volume{Name: volumeConfigs, VolumeSource: volumeSource},
		hash:                 hashConfigData(data),
		mode:                 "files",
	}, nil
}

func resolveWorkerImages(worker *bbv1.RbeWorker, configMap *corev1.ConfigMap) (string, string, error) {
	workerImage := strings.TrimSpace(worker.Spec.Images.Worker)
	if workerImage == "" && configMap != nil {
		workerImage = strings.TrimSpace(configMap.Data[workerImageKey])
	}
	if workerImage == "" {
		return "", "", &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("spec.images.worker is required when ConfigMap %q does not set %q", configMap.Name, workerImageKey),
		}
	}
	runnerInstallerImage := strings.TrimSpace(worker.Spec.Images.RunnerInstaller)
	if isolatesActionNetwork(worker) {
		// The plain runnerInstallerImage lacks bb_runner_network, so isolated
		// pools never fall back to it.
		if runnerInstallerImage == "" && configMap != nil {
			runnerInstallerImage = strings.TrimSpace(configMap.Data[runnerNetworkInstallerImageKey])
		}
		if runnerInstallerImage == "" {
			return "", "", &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: fmt.Sprintf("%s requires spec.images.runnerInstaller or the %q key in ConfigMap %q, naming an installer image that provides bb_runner_network", actionNetworkField, runnerNetworkInstallerImageKey, configMap.Name),
			}
		}
	} else if runnerInstallerEnabled(worker) {
		if runnerInstallerImage == "" && configMap != nil {
			runnerInstallerImage = strings.TrimSpace(configMap.Data[runnerInstallerImageKey])
		}
		if runnerInstallerImage == "" {
			return "", "", &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: fmt.Sprintf("spec.images.runnerInstaller is required when runner installer is enabled and ConfigMap %q does not set %q", configMap.Name, runnerInstallerImageKey),
			}
		}
	}
	return workerImage, runnerInstallerImage, nil
}

func (r *RbeWorkerReconciler) deleteGeneratedConfigMap(ctx context.Context, worker *bbv1.RbeWorker) error {
	generatedConfigMapName := fmt.Sprintf("%s-config", worker.Name)
	if worker.Spec.Config.Files != nil && worker.Spec.Config.Files.ConfigMapName == generatedConfigMapName {
		return nil
	}
	configMap := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: generatedConfigMapName, Namespace: worker.Namespace}, configMap); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !metav1.IsControlledBy(configMap, worker) {
		return nil
	}
	if err := r.Delete(ctx, configMap); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete stale generated configmap: %w", err)
	}
	return nil
}

func validateRbeWorkerSpec(worker *bbv1.RbeWorker, policy SpecPolicy) error {
	if strings.TrimSpace(worker.Spec.Images.Runner) == "" {
		return &configNotReadyError{reason: reasonSpecInvalid, message: "spec.images.runner is required"}
	}
	if err := validateActionNetwork(worker); err != nil {
		return err
	}
	if err := validateConfigSpec(worker); err != nil {
		return err
	}
	if err := validateStorageMountPath("spec.storage.workerMountPath", worker.Spec.Storage.WorkerMountPath); err != nil {
		return err
	}
	if err := validateStorageMountPath("spec.storage.casMountPath", worker.Spec.Storage.CASMountPath); err != nil {
		return err
	}
	if workerStorageMountPath(worker) == casStorageMountPath(worker) {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: "spec.storage.workerMountPath and spec.storage.casMountPath must not resolve to the same path",
		}
	}
	if err := validateDockerSpec(worker); err != nil {
		return err
	}
	if err := validatePodPolicy(worker, policy); err != nil {
		return err
	}
	return validateAutoscalingSpec(worker, policy)
}

func validateConfigSpec(worker *bbv1.RbeWorker) error {
	if worker.Spec.Config.Generated != nil && worker.Spec.Config.Files != nil {
		return &configNotReadyError{reason: reasonSpecInvalid, message: "exactly one of spec.config.generated or spec.config.files is required"}
	}
	if worker.Spec.Config.Generated == nil && worker.Spec.Config.Files == nil {
		return &configNotReadyError{reason: "ConfigMissing", message: "Either config.generated or config.files is required"}
	}
	if generated := worker.Spec.Config.Generated; generated != nil {
		if strings.TrimSpace(generated.CommonConfigMapName) == "" {
			return &configNotReadyError{reason: reasonSpecInvalid, message: "spec.config.generated.commonConfigMapName is required"}
		}
		template := defaultString(generated.Template, "buildbarn-worker-v1")
		if template != "buildbarn-worker-v1" {
			return &configNotReadyError{reason: reasonSpecInvalid, message: fmt.Sprintf("unsupported generated config template %q", template)}
		}
		// Prefetching warms paths in the virtual (FUSE) build directory ahead of
		// the action. A native build directory already materializes the entire
		// input root before the action starts, so there is nothing to prefetch
		// and the request is a configuration mistake worth surfacing rather than
		// silently ignoring.
		if generated.Prefetching != nil && generated.VirtualBuildDirectory == nil {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: "spec.config.generated.prefetching requires spec.config.generated.virtualBuildDirectory (prefetching only applies to the virtual build directory)",
			}
		}
		// The native cache only exists when virtualBuildDirectory is omitted, so
		// sizing it on a virtual pool would be silently ignored.
		if generated.NativeBuildDirectory != nil && generated.VirtualBuildDirectory != nil {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: "spec.config.generated.nativeBuildDirectory cannot be combined with spec.config.generated.virtualBuildDirectory (the native cache only exists when virtualBuildDirectory is omitted)",
			}
		}
		if generated.VirtualBuildDirectory != nil {
			if err := validateLinuxBackingDevInfoTunables(generated.VirtualBuildDirectory.FUSE.LinuxBackingDevInfoTunables); err != nil {
				return err
			}
		}
		if err := validateProtobufDuration("spec.config.generated.defaultExecutionTimeout", generated.DefaultExecutionTimeout); err != nil {
			return err
		}
		if err := validateProtobufDuration("spec.config.generated.maximumExecutionTimeout", generated.MaximumExecutionTimeout); err != nil {
			return err
		}
		if err := validateInstanceNamePrefix("spec.config.generated.instanceNamePrefix", generated.InstanceNamePrefix); err != nil {
			return err
		}
		if err := validatePersistentWorkers(worker); err != nil {
			return err
		}
		workerConfigPath := defaultString(generated.WorkerConfigPath, fmt.Sprintf("%s/worker-%s.jsonnet", configMountPath, worker.Name))
		runnerConfigPath := defaultString(generated.RunnerConfigPath, fmt.Sprintf("%s/runner-%s.jsonnet", configMountPath, worker.Name))
		workerKey, err := validateGeneratedConfigPath("spec.config.generated.workerConfigPath", workerConfigPath)
		if err != nil {
			return err
		}
		runnerKey, err := validateGeneratedConfigPath("spec.config.generated.runnerConfigPath", runnerConfigPath)
		if err != nil {
			return err
		}
		if workerKey == runnerKey {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: "spec.config.generated.workerConfigPath and spec.config.generated.runnerConfigPath must not resolve to the same file",
			}
		}
		for _, item := range normalizedItems(generated.CommonItems, nil) {
			if item.Path == workerKey || item.Path == runnerKey {
				return &configNotReadyError{
					reason:  reasonSpecInvalid,
					message: fmt.Sprintf("spec.config.generated.commonItems path %q must not collide with generated worker or runner config path", item.Path),
				}
			}
		}
	}
	if files := worker.Spec.Config.Files; files != nil {
		if strings.TrimSpace(files.ConfigMapName) == "" {
			return &configNotReadyError{reason: reasonSpecInvalid, message: "spec.config.files.configMapName is required"}
		}
		if err := validateMountedConfigPath("spec.config.files.workerConfigPath", files.WorkerConfigPath); err != nil {
			return err
		}
		if err := validateMountedConfigPath("spec.config.files.runnerConfigPath", files.RunnerConfigPath); err != nil {
			return err
		}
		if pathpkg.Clean(configArgPath(files.WorkerConfigPath)) == pathpkg.Clean(configArgPath(files.RunnerConfigPath)) {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: "spec.config.files.workerConfigPath and spec.config.files.runnerConfigPath must not resolve to the same file",
			}
		}
	}
	return nil
}

// validatePersistentWorkers rejects settings that bb_worker and bb_runner
// refuse to start with, or with which the pool would never receive an action
// that can use a persistent worker.
func validatePersistentWorkers(worker *bbv1.RbeWorker) error {
	pw := worker.Spec.Config.Generated.PersistentWorkers
	if pw == nil {
		return nil
	}
	if concurrency := generatedConcurrency(worker); persistentWorkersMaximumCount(worker) < concurrency {
		return policyError("spec.config.generated.persistentWorkers.maximumCount %d is lower than spec.config.generated.concurrency %d", *pw.MaximumCount, concurrency)
	}
	const leaseField = "spec.config.generated.persistentWorkers.sessionLeaseDuration"
	if err := validateProtobufDuration(leaseField, pw.SessionLeaseDuration); err != nil {
		return err
	}
	if lease := pw.SessionLeaseDuration; lease != "" {
		// bb_worker renews leases periodically. Shorter ones expire while
		// bb_worker is merely slow, stopping persistent workers it still uses.
		if seconds, err := strconv.ParseFloat(strings.TrimSuffix(lease, "s"), 64); err != nil || seconds < minimumPersistentWorkerSessionLeaseSeconds {
			return policyError("%s %q must be at least %ds", leaseField, lease, minimumPersistentWorkerSessionLeaseSeconds)
		}
	}
	for _, property := range worker.Spec.Config.Generated.PlatformProperties {
		if property.Name == "persistentWorkerKey" || property.Name == "persistentWorkerProtocol" {
			return policyError("spec.config.generated.platformProperties must not contain %q: Bazel sets it on actions, and its value differs between tools. Advertise the platform that bb-scheduler's platformPropertyPresence router sends these actions to", property.Name)
		}
	}
	return nil
}

// validatePersistentWorkerImages rejects upstream Buildbarn images on a pool
// with persistent workers. They parse their configuration strictly, so the pod
// would crash-loop on the settings they don't know. Images usually come from the
// Buildbarn chart's ConfigMap, where this is easy to miss.
func validatePersistentWorkerImages(worker *bbv1.RbeWorker, workerImage, runnerInstallerImage string) error {
	if worker.Spec.Config.Generated.PersistentWorkers == nil {
		return nil
	}
	type image struct{ field, value string }
	images := []image{{"spec.images.worker", workerImage}}
	// Runner images may contain bb_runner themselves. The installer is unused
	// then, even if spec.images.runnerInstaller is still set.
	if runnerInstallerEnabled(worker) {
		images = append(images, image{"spec.images.runnerInstaller", runnerInstallerImage})
	}
	for _, image := range images {
		if upstreamWorkerImagePattern.MatchString(image.value) {
			return policyError("spec.config.generated.persistentWorkers needs images built from Hermetiq's fork of bb-remote-execution, but %s resolves to %q. Set it on the RbeWorker, or set the image in the Buildbarn chart's values", image.field, image.value)
		}
	}
	return nil
}

// validateLinuxBackingDevInfoTunables rejects tunable names that are not plain
// sysfs file names and values that are not unsigned integers. Every BDI tunable
// Buildbarn documents (max_ratio, min_ratio, strict_limit, ...) takes an
// integer, and a malformed entry would otherwise only surface as a bb_worker
// crash loop once the pod starts.
func validateLinuxBackingDevInfoTunables(tunables map[string]string) error {
	const field = "spec.config.generated.virtualBuildDirectory.fuse.linuxBackingDevInfoTunables"
	for _, name := range slices.Sorted(maps.Keys(tunables)) {
		if !bdiTunableNamePattern.MatchString(name) {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: fmt.Sprintf("%s key %q must be a sysfs file name made of lowercase letters, digits, and underscores", field, name),
			}
		}
		if !bdiTunableValuePattern.MatchString(tunables[name]) {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: fmt.Sprintf("%s[%q] must be an unsigned integer", field, name),
			}
		}
	}
	return nil
}

func validateProtobufDuration(field, value string) error {
	if value == "" {
		return nil
	}
	if !protobufDurationPattern.MatchString(value) {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must be a valid protobuf duration in seconds (for example \"1800s\")", field),
		}
	}
	return nil
}

// reservedInstanceNameComponents are the components REv2 forbids in instance
// names, because they would make ByteStream resource names ambiguous. Keep in
// sync with reservedInstanceNameKeywords in bb-storage's
// pkg/digest/instance_name.go.
var reservedInstanceNameComponents = []string{
	"blobs",
	"uploads",
	"actions",
	"actionResults",
	"operations",
	"capabilities",
	"compressed-blobs",
}

// validateInstanceNamePrefix applies bb-storage's digest.NewInstanceName rules,
// which bb_worker and bb_scheduler enforce on an instance name prefix: no
// leading, trailing or repeated "/", and no reserved component. The empty
// prefix matches every instance name and is valid.
func validateInstanceNamePrefix(field, value string) error {
	if value == "" {
		return nil
	}
	if strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") || strings.Contains(value, "//") {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s %q must not start or end with \"/\" or contain empty components", field, value),
		}
	}
	for component := range strings.SplitSeq(value, "/") {
		if slices.Contains(reservedInstanceNameComponents, component) {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: fmt.Sprintf("%s %q contains reserved instance name component %q", field, value, component),
			}
		}
	}
	return nil
}

func validateDockerSpec(worker *bbv1.RbeWorker) error {
	if worker.Spec.Docker.SocketPath != "" {
		clean := pathpkg.Clean(worker.Spec.Docker.SocketPath)
		if !strings.HasPrefix(worker.Spec.Docker.SocketPath, "/") ||
			strings.HasSuffix(worker.Spec.Docker.SocketPath, "/") ||
			clean == "/" ||
			pathpkg.Dir(clean) == "/" {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: "spec.docker.socketPath must be an absolute file path inside a directory (for example /var/run/docker.sock)",
			}
		}
	}
	if worker.Spec.Docker.Mode == bbv1.DockerModeDind {
		if worker.Spec.Docker.Dind == nil {
			return &configNotReadyError{reason: reasonSpecInvalid, message: "spec.docker.dind is required when spec.docker.mode is dind"}
		}
		if strings.TrimSpace(worker.Spec.Docker.Dind.Image) == "" {
			return &configNotReadyError{reason: reasonSpecInvalid, message: "spec.docker.dind.image is required when spec.docker.mode is dind"}
		}
	}
	return nil
}

func validateAutoscalingSpec(worker *bbv1.RbeWorker, policy SpecPolicy) error {
	if err := validateScaleDownProtection(worker, policy); err != nil {
		return err
	}
	if worker.Spec.Autoscaling != nil && worker.Spec.Autoscaling.Enabled {
		if strings.TrimSpace(worker.Spec.Autoscaling.Prometheus.ServerAddress) == "" {
			return &configNotReadyError{reason: reasonSpecInvalid, message: "spec.autoscaling.prometheus.serverAddress is required when autoscaling is enabled"}
		}
		if strings.TrimSpace(worker.Spec.Autoscaling.Prometheus.Query) == "" &&
			(worker.Spec.Config.Generated == nil || len(worker.Spec.Config.Generated.PlatformProperties) == 0) {
			return &configNotReadyError{
				reason:  reasonSpecInvalid,
				message: "spec.autoscaling.prometheus.query is required when platformProperties are not configured",
			}
		}
		if err := validateInstanceNamePrefix("spec.autoscaling.prometheus.instanceNamePrefix", worker.Spec.Autoscaling.Prometheus.InstanceNamePrefix); err != nil {
			return err
		}
		if err := validateTriggerAuthenticationPolicy("spec.autoscaling.prometheus.authenticationRef", worker.Spec.Autoscaling.Prometheus.AuthenticationRef, policy); err != nil {
			return err
		}
		for i, trigger := range worker.Spec.Autoscaling.AdditionalTriggers {
			field := fmt.Sprintf("spec.autoscaling.additionalTriggers[%d].authenticationRef", i)
			if err := validateTriggerAuthenticationPolicy(field, trigger.AuthenticationRef, policy); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateGeneratedConfigPath(field, rawPath string) (string, error) {
	if strings.HasPrefix(rawPath, "/") && !strings.HasPrefix(rawPath, configMountPath+"/") {
		return "", &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must be relative to %s or start with %s/", field, configMountPath, configMountPath),
		}
	}
	key := configItemPath(rawPath)
	if key == "" || key == "." || key == ".." || strings.Contains(key, "/") {
		return "", &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must resolve to a file name directly under %s", field, configMountPath),
		}
	}
	if key == commonLibsonnetKey || key == generatedWorkerCommonKey {
		return "", &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must not collide with reserved key %q", field, key),
		}
	}
	return key, nil
}

func validateMountedConfigPath(field, rawPath string) error {
	if strings.TrimSpace(rawPath) == "" {
		return &configNotReadyError{reason: reasonSpecInvalid, message: fmt.Sprintf("%s is required", field)}
	}
	if strings.HasPrefix(rawPath, "/") && !strings.HasPrefix(rawPath, configMountPath+"/") {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must be relative to %s or start with %s/", field, configMountPath, configMountPath),
		}
	}
	argPath := configArgPath(rawPath)
	clean := pathpkg.Clean(argPath)
	if clean != argPath || !strings.HasPrefix(clean, configMountPath+"/") {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must resolve inside %s", field, configMountPath),
		}
	}
	return nil
}

func validateStorageMountPath(field, mountPath string) error {
	if mountPath == "" {
		return nil
	}
	clean := pathpkg.Clean(mountPath)
	if !strings.HasPrefix(mountPath, "/") || clean == "/" {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must be an absolute path other than /", field),
		}
	}
	if clean == configMountPath || clean == bbMountPath {
		return &configNotReadyError{
			reason:  reasonSpecInvalid,
			message: fmt.Sprintf("%s must not collide with reserved mount path %q", field, clean),
		}
	}
	return nil
}

func buildDeployment(worker *bbv1.RbeWorker, resolved resolvedConfig) *appsv1.Deployment {
	return &appsv1.Deployment{
		Name:      worker.Name,
		Namespace: worker.Namespace,
		Labels:    resourceLabels(worker),
		Spec:      buildDeploymentSpec(worker, resolved),
	}
}

func buildDeploymentSpec(worker *bbv1.RbeWorker, resolved resolvedConfig) appsv1.DeploymentSpec {
	replicas := desiredReplicas(worker)
	var replicaPtr *int32
	if managesReplicas(worker) && !isAutoscalingEnabled(worker) {
		replicaPtr = &replicas
	}
	spec := appsv1.DeploymentSpec{
		Replicas:                replicaPtr,
		Selector:                &metav1.LabelSelector{MatchLabels: selectorLabels(worker)},
		Strategy:                buildDeploymentStrategy(worker.Spec.Strategy),
		RevisionHistoryLimit:    int32Ptr(defaultInt32(worker.Spec.RevisionHistoryLimit, defaultRevisionHistoryLimit)),
		ProgressDeadlineSeconds: int32Ptr(defaultInt32(worker.Spec.ProgressDeadlineSeconds, defaultProgressDeadlineSeconds)),
		Template:                buildPodTemplate(worker, resolved),
	}
	if worker.Spec.MinReadySeconds != nil {
		spec.MinReadySeconds = *worker.Spec.MinReadySeconds
	}
	return spec
}

func buildDeploymentStrategy(custom *appsv1.DeploymentStrategy) appsv1.DeploymentStrategy {
	maxSurge := intstr.FromString(defaultRollingUpdatePercent)
	maxUnavailable := intstr.FromString(defaultRollingUpdatePercent)
	if custom == nil {
		return appsv1.DeploymentStrategy{
			Type: appsv1.RollingUpdateDeploymentStrategyType,
			RollingUpdate: &appsv1.RollingUpdateDeployment{
				MaxSurge:       &maxSurge,
				MaxUnavailable: &maxUnavailable,
			},
		}
	}
	strategy := *custom.DeepCopy()
	if strategy.Type == "" {
		strategy.Type = appsv1.RollingUpdateDeploymentStrategyType
	}
	if strategy.Type == appsv1.RollingUpdateDeploymentStrategyType {
		if strategy.RollingUpdate == nil {
			strategy.RollingUpdate = &appsv1.RollingUpdateDeployment{}
		}
		if strategy.RollingUpdate.MaxSurge == nil {
			strategy.RollingUpdate.MaxSurge = &maxSurge
		}
		if strategy.RollingUpdate.MaxUnavailable == nil {
			strategy.RollingUpdate.MaxUnavailable = &maxUnavailable
		}
	} else {
		strategy.RollingUpdate = nil
	}
	return strategy
}

func buildPodTemplate(worker *bbv1.RbeWorker, resolved resolvedConfig) corev1.PodTemplateSpec {
	// Selector labels must match the Deployment selector even when user labels conflict.
	podLabels := mergeStringMaps(map[string]string{
		"app":                workerName,
		"instance":           instanceName(worker),
		"kubernetes_service": worker.Name,
	}, worker.Spec.Pod.Labels, selectorLabels(worker))
	annotations := mergeStringMaps(map[string]string{
		"prometheus.io/port":   "9980",
		"prometheus.io/scrape": trueString,
	}, worker.Spec.Pod.Annotations, actionNetworkPodAnnotations(worker))
	if rolloutOnChange(worker) && resolved.hash != "" {
		annotations[configHashAnnotation] = resolved.hash
	}
	return corev1.PodTemplateSpec{
		Labels:      podLabels,
		Annotations: annotations,
		Spec:        buildPodSpec(worker, resolved),
	}
}

func buildPodSpec(worker *bbv1.RbeWorker, resolved resolvedConfig) corev1.PodSpec {
	installerEnabled := runnerInstallerEnabled(worker)
	workerMountPath := workerStorageMountPath(worker)
	casMountPath := casStorageMountPath(worker)
	volumes := []corev1.Volume{
		resolved.volume,
		{Name: volumeWorker, VolumeSource: defaultVolume(worker.Spec.Storage.WorkerVolume)},
		{Name: volumeCAS, VolumeSource: defaultVolume(worker.Spec.Storage.CASVolume)},
	}
	if installerEnabled {
		volumes = append(volumes, corev1.Volume{Name: volumeBB, EmptyDir: &corev1.EmptyDirVolumeSource{}})
	}
	if worker.Spec.Storage.FUSE != nil {
		fuse := worker.Spec.Storage.FUSE
		path := defaultString(fuse.Path, "/dev/fuse")
		hostPathType := fuse.Type
		if hostPathType == "" {
			hostPathType = corev1.HostPathCharDev
		}
		volumes = append(volumes, corev1.Volume{
			Name:     volumeFuse,
			HostPath: &corev1.HostPathVolumeSource{Path: path, Type: &hostPathType},
		})
	}
	volumes = append(volumes, dockerVolumes(worker)...)
	volumes = append(volumes, worker.Spec.Pod.ExtraVolumes...)

	initContainers := make([]corev1.Container, 0, 3+len(worker.Spec.Pod.ExtraInitContainers))
	if installerEnabled {
		initContainers = append(initContainers, runnerInstallerContainer(worker, resolved))
	}
	initContainers = append(initContainers, volumeInitContainer(worker, workerMountPath, casMountPath))
	if worker.Spec.Storage.FUSE != nil && boolValue(worker.Spec.Storage.FUSE.CleanupOnTermination, true) {
		initContainers = append(initContainers, fuseCleanupContainer(worker, workerMountPath))
	}
	initContainers = append(initContainers, dindContainer(worker)...)
	initContainers = append(initContainers, cloneContainers(worker.Spec.Pod.ExtraInitContainers)...)
	applyContainerDefaults(initContainers)

	containers := make([]corev1.Container, 0, 2+len(worker.Spec.Pod.ExtraContainers))
	containers = append(containers,
		workerContainer(worker, resolved, workerMountPath, casMountPath),
		runnerContainer(worker, resolved, workerMountPath, casMountPath, installerEnabled),
	)
	containers = append(containers, cloneContainers(worker.Spec.Pod.ExtraContainers)...)
	applyContainerDefaults(containers)

	terminationGracePeriodSeconds := worker.Spec.Pod.TerminationGracePeriodSeconds
	if terminationGracePeriodSeconds == nil {
		terminationGracePeriodSeconds = int64Ptr(defaultTerminationGracePeriodSeconds)
	}
	podSecurityContext := worker.Spec.Pod.SecurityContext
	if podSecurityContext == nil {
		podSecurityContext = &corev1.PodSecurityContext{}
	}
	// Worker pods never call the Kubernetes API, and the runner executes
	// arbitrary build actions, so no ServiceAccount token is mounted unless the
	// RbeWorker asks for one.
	automountServiceAccountToken := worker.Spec.Pod.AutomountServiceAccountToken
	if automountServiceAccountToken == nil {
		noToken := false
		automountServiceAccountToken = &noToken
	}
	dnsPolicy := worker.Spec.Pod.DNSPolicy
	if dnsPolicy == "" {
		dnsPolicy = corev1.DNSClusterFirst
	}
	var dnsConfig *corev1.PodDNSConfig
	if worker.Spec.Pod.DNSConfig != nil {
		dnsConfig = worker.Spec.Pod.DNSConfig.DeepCopy()
	}

	podSpec := corev1.PodSpec{
		ServiceAccountName:            worker.Spec.Pod.ServiceAccountName,
		AutomountServiceAccountToken:  automountServiceAccountToken,
		ImagePullSecrets:              worker.Spec.Pod.ImagePullSecrets,
		NodeSelector:                  worker.Spec.Pod.NodeSelector,
		Tolerations:                   worker.Spec.Pod.Tolerations,
		Affinity:                      worker.Spec.Pod.Affinity,
		TopologySpreadConstraints:     worker.Spec.Pod.TopologySpreadConstraints,
		RuntimeClassName:              worker.Spec.Pod.RuntimeClassName,
		HostUsers:                     worker.Spec.Pod.HostUsers,
		PriorityClassName:             worker.Spec.Pod.PriorityClassName,
		SchedulerName:                 defaultString(worker.Spec.Pod.SchedulerName, "default-scheduler"),
		TerminationGracePeriodSeconds: terminationGracePeriodSeconds,
		SecurityContext:               podSecurityContext,
		InitContainers:                initContainers,
		Containers:                    containers,
		Volumes:                       volumes,
		RestartPolicy:                 corev1.RestartPolicyAlways,
		DNSPolicy:                     dnsPolicy,
		DNSConfig:                     dnsConfig,
		HostAliases:                   cloneHostAliases(worker.Spec.Pod.HostAliases),
		ShareProcessNamespace:         worker.Spec.Pod.ShareProcessNamespace,
	}
	if worker.Spec.Docker.Mode == bbv1.DockerModeSysbox && worker.Spec.Docker.Sysbox != nil {
		if podSpec.RuntimeClassName == nil && worker.Spec.Docker.Sysbox.RuntimeClassName != "" {
			podSpec.RuntimeClassName = &worker.Spec.Docker.Sysbox.RuntimeClassName
		}
		if podSpec.HostUsers == nil && worker.Spec.Docker.Sysbox.HostUsers != nil {
			podSpec.HostUsers = worker.Spec.Docker.Sysbox.HostUsers
		}
	}
	return podSpec
}

func workerContainer(worker *bbv1.RbeWorker, resolved resolvedConfig, workerMountPath, casMountPath string) corev1.Container {
	volumeMounts := []corev1.VolumeMount{
		{Name: volumeConfigs, MountPath: configMountPath, ReadOnly: true},
		{Name: volumeWorker, MountPath: workerMountPath},
		{Name: volumeCAS, MountPath: casMountPath},
	}
	if worker.Spec.Storage.FUSE != nil {
		bidirectional := corev1.MountPropagationBidirectional
		mountPath := defaultString(worker.Spec.Storage.FUSE.MountPath, "/dev/fuse")
		volumeMounts = append(volumeMounts,
			corev1.VolumeMount{Name: volumeFuse, MountPath: mountPath},
		)
		volumeMounts[1].MountPropagation = &bidirectional
	}
	volumeMounts = append(volumeMounts, worker.Spec.Worker.ExtraVolumeMounts...)

	return corev1.Container{
		Name:            workerName,
		Image:           defaultString(resolved.workerImage, worker.Spec.Images.Worker),
		ImagePullPolicy: defaultPullPolicy(worker.Spec.Worker.ImagePullPolicy),
		Args:            []string{resolved.workerConfigPath},
		Env:             workerEnv(worker),
		EnvFrom:         worker.Spec.Worker.EnvFrom,
		Ports:           []corev1.ContainerPort{{Name: "metrics", ContainerPort: 9980, Protocol: corev1.ProtocolTCP}},
		Resources:       worker.Spec.Worker.Resources,
		SecurityContext: worker.Spec.Worker.SecurityContext,
		VolumeMounts:    volumeMounts,
		LivenessProbe:   cloneProbe(worker.Spec.Worker.LivenessProbe),
		ReadinessProbe:  cloneProbe(worker.Spec.Worker.ReadinessProbe),
		StartupProbe:    cloneProbe(worker.Spec.Worker.StartupProbe),
		Lifecycle:       cloneLifecycle(worker.Spec.Worker.Lifecycle),
	}
}

func workerEnv(worker *bbv1.RbeWorker) []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: "SERVICE_NAME", Value: "bb-worker-" + instanceName(worker)},
		fieldEnv("NODE_NAME", "spec.nodeName"),
		fieldEnv("POD_NAME", "metadata.name"),
	}
	if generated := worker.Spec.Config.Generated; generated != nil && !slices.ContainsFunc(worker.Spec.Worker.Env, func(v corev1.EnvVar) bool {
		return v.Name == bbcalAddressEnvName
	}) {
		// Always define the ext var for generated config. An empty address keeps
		// completed-action logging disabled; an explicit env entry takes precedence.
		env = append(env, corev1.EnvVar{Name: bbcalAddressEnvName, Value: generated.CompletedActionLoggerAddress})
	}
	return append(env, worker.Spec.Worker.Env...)
}

func runnerContainer(worker *bbv1.RbeWorker, resolved resolvedConfig, workerMountPath, casMountPath string, installerEnabled bool) corev1.Container {
	volumeMounts := []corev1.VolumeMount{
		{Name: volumeConfigs, MountPath: configMountPath, ReadOnly: true},
		{Name: volumeWorker, MountPath: workerMountPath},
		{Name: volumeCAS, MountPath: casMountPath},
	}
	if installerEnabled {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{Name: volumeBB, MountPath: bbMountPath, ReadOnly: true})
	}
	if worker.Spec.Storage.FUSE != nil {
		hostToContainer := corev1.MountPropagationHostToContainer
		volumeMounts[1].MountPropagation = &hostToContainer
	}
	socketPath := dockerSocketPath(worker)
	if worker.Spec.Docker.Mode == bbv1.DockerModeDind {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{Name: volumeDockerSock, MountPath: pathpkg.Dir(socketPath)})
	}
	volumeMounts = append(volumeMounts, worker.Spec.Runner.ExtraVolumeMounts...)

	env := append([]corev1.EnvVar{{Name: "SERVICE_NAME", Value: "bb-runner-" + instanceName(worker)}}, worker.Spec.Runner.Env...)
	if worker.Spec.Docker.Mode == bbv1.DockerModeDind && socketPath != "/var/run/docker.sock" && !slices.ContainsFunc(env, func(v corev1.EnvVar) bool {
		return v.Name == dockerHostEnvName
	}) {
		env = append(env, corev1.EnvVar{Name: dockerHostEnvName, Value: "unix://" + socketPath})
	}
	if worker.Spec.Docker.Mode == bbv1.DockerModeSysbox {
		envName := "BUILDBARN_PRELOAD_IMAGES"
		if worker.Spec.Docker.Sysbox != nil && worker.Spec.Docker.Sysbox.PreloadImagesEnvName != "" {
			envName = worker.Spec.Docker.Sysbox.PreloadImagesEnvName
		}
		env = append(env, corev1.EnvVar{Name: envName, Value: strings.Join(worker.Spec.Docker.PreloadImages, " ")})
	}

	command, args := runnerCommand(worker, resolved.runnerConfigPath)
	return corev1.Container{
		Name:            "runner",
		Image:           worker.Spec.Images.Runner,
		ImagePullPolicy: defaultPullPolicy(worker.Spec.Runner.ImagePullPolicy),
		Command:         command,
		Args:            args,
		Env:             env,
		EnvFrom:         worker.Spec.Runner.EnvFrom,
		Resources:       worker.Spec.Runner.Resources,
		SecurityContext: runnerSecurityContext(worker),
		VolumeMounts:    volumeMounts,
		LivenessProbe:   cloneProbe(worker.Spec.Runner.LivenessProbe),
		ReadinessProbe:  cloneProbe(worker.Spec.Runner.ReadinessProbe),
		StartupProbe:    cloneProbe(worker.Spec.Runner.StartupProbe),
		Lifecycle:       cloneLifecycle(worker.Spec.Runner.Lifecycle),
	}
}

func runnerCommand(worker *bbv1.RbeWorker, runnerConfigPath string) ([]string, []string) {
	if isolatesActionNetwork(worker) {
		uid := strconv.FormatInt(actionCredentials(worker).UserID, 10)
		return []string{runnerNetworkBinary}, []string{runnerNetworkUIDFlag, uid, "--", runnerBinary, runnerConfigPath}
	}
	if len(worker.Spec.Runner.Command) > 0 || len(worker.Spec.Runner.Args) > 0 {
		return worker.Spec.Runner.Command, worker.Spec.Runner.Args
	}
	if worker.Spec.Docker.Mode == bbv1.DockerModeDind {
		socketPath := dockerSocketPath(worker)
		quotedSocket := shellQuote(socketPath)
		script := fmt.Sprintf(`for i in $(seq 1 120); do
  if [ -S %[3]s ] && [ -w %[3]s ]; then
    if ! command -v docker >/dev/null 2>&1 || docker info >/dev/null 2>&1; then
      exec %[1]s %[2]s
    fi
  fi
  sleep 1
done
echo "timed out waiting for usable %[4]s" >&2
exit 1`, runnerBinary, shellQuote(runnerConfigPath), quotedSocket, socketPath)
		return []string{"sh", "-ceu", script}, nil
	}
	return []string{runnerBinary, runnerConfigPath}, nil
}

// runnerInstallerContainer copies bb_runner into the shared emptyDir. It only
// writes that volume, so it runs with the full Pod Security Standards
// "restricted" set; no RbeWorker field configures it.
func runnerInstallerContainer(worker *bbv1.RbeWorker, resolved resolvedConfig) corev1.Container {
	nonRoot, noEscalation, notPrivileged, readOnly := true, false, false, true
	uid, gid := nobodyID, nobodyID
	return corev1.Container{
		Name:            "bb-runner-installer",
		Image:           defaultString(resolved.runnerInstallerImage, worker.Spec.Images.RunnerInstaller),
		ImagePullPolicy: corev1.PullIfNotPresent,
		Resources:       initResources(),
		SecurityContext: &corev1.SecurityContext{
			RunAsNonRoot:             &nonRoot,
			RunAsUser:                &uid,
			RunAsGroup:               &gid,
			AllowPrivilegeEscalation: &noEscalation,
			Privileged:               &notPrivileged,
			ReadOnlyRootFilesystem:   &readOnly,
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		VolumeMounts: []corev1.VolumeMount{{Name: volumeBB, MountPath: bbMountPath + "/"}},
	}
}

// volumeInitContainer creates and chmods the build, cache and persistent-state
// directories in root-owned emptyDir and hostPath volumes, so it has to run as
// root. Keep only the capabilities that needs; nothing else is writable.
func volumeInitContainer(worker *bbv1.RbeWorker, workerMountPath, casMountPath string) corev1.Container {
	image := defaultString(worker.Spec.Images.VolumeInit, "busybox:1.31.1-uclibc")
	command := fmt.Sprintf("mkdir -pm 0777 %[1]s/build && mkdir -pm 0700 %[1]s/cache && mkdir -pm 0777 %[2]s/persistent_state && chmod 0777 %[1]s", shellQuote(workerMountPath), shellQuote(casMountPath))
	runAsRoot, nonRoot, noEscalation, notPrivileged, readOnly := int64(0), false, false, false, true
	return corev1.Container{
		Name:            "volume-init",
		Image:           image,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command:         []string{"sh", "-c", command},
		Resources:       initResources(),
		SecurityContext: &corev1.SecurityContext{
			RunAsNonRoot:             &nonRoot,
			RunAsUser:                &runAsRoot,
			RunAsGroup:               &runAsRoot,
			AllowPrivilegeEscalation: &noEscalation,
			Privileged:               &notPrivileged,
			ReadOnlyRootFilesystem:   &readOnly,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
				Add:  []corev1.Capability{"DAC_OVERRIDE", "FOWNER"},
			},
			SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeWorker, MountPath: workerMountPath},
			{Name: volumeCAS, MountPath: casMountPath},
		},
	}
}

// fuseCleanupContainer is a Kubernetes-native sidecar. Cleanup runs on SIGTERM,
// which kubelet delays until the application containers stop (while grace remains).
// Do not move cleanup into preStop: kubelet can execute that hook before waiting
// for the application containers, unmounting a build directory still in use.
func fuseCleanupContainer(worker *bbv1.RbeWorker, workerMountPath string) corev1.Container {
	image := defaultString(worker.Spec.Images.VolumeInit, "busybox:1.31.1-uclibc")
	always := corev1.ContainerRestartPolicyAlways
	// Privileged is required: Bidirectional mount propagation and umount both
	// need it. The sidecar only sleeps and unmounts, so its image stays
	// read-only.
	privileged := true
	readOnly := true
	runAsRoot := int64(0)
	bidirectional := corev1.MountPropagationBidirectional
	workerMountPath = defaultString(workerMountPath, "/worker")
	buildDirectoryPath := pathpkg.Join(workerMountPath, "build")

	return corev1.Container{
		Name:            fuseCleanupName,
		Image:           image,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Command: []string{
			"sh",
			"-c",
			`build_directory=$1
cleanup() {
    trap '' TERM INT
    if [ -n "$!" ]; then
        kill "$!" 2>/dev/null || true
        wait "$!" 2>/dev/null || true
    fi
    echo "Unmounting FUSE build directory: $build_directory"
    if umount -l "$build_directory"; then
        echo "Unmounted FUSE build directory: $build_directory"
        exit 0
    else
        echo "Failed to unmount FUSE build directory: $build_directory" >&2
        exit 1
    fi
}
trap cleanup TERM INT
while :; do
    sleep 86400 &
    wait "$!"
done`,
			"fuse-cleanup",
			buildDirectoryPath,
		},
		RestartPolicy: &always,
		Resources:     sidecarResources(),
		SecurityContext: &corev1.SecurityContext{
			Privileged:               &privileged,
			AllowPrivilegeEscalation: &privileged,
			ReadOnlyRootFilesystem:   &readOnly,
			RunAsUser:                &runAsRoot,
			RunAsGroup:               &runAsRoot,
		},
		VolumeMounts: []corev1.VolumeMount{
			{
				Name:             volumeWorker,
				MountPath:        workerMountPath,
				MountPropagation: &bidirectional,
			},
		},
	}
}

// dindContainer is a Kubernetes-native sidecar, like fuseCleanupContainer, so
// kubelet stops dockerd only after bb_runner has drained. As a regular
// container it got SIGTERM with the runner and took running test containers down.
func dindContainer(worker *bbv1.RbeWorker) []corev1.Container {
	if worker.Spec.Docker.Mode != bbv1.DockerModeDind || worker.Spec.Docker.Dind == nil {
		return nil
	}
	always := corev1.ContainerRestartPolicyAlways
	dind := worker.Spec.Docker.Dind
	socketPath := dockerSocketPath(worker)
	socketDir := pathpkg.Dir(socketPath)
	args := []string{
		"--host=unix://" + socketPath,
		"--storage-driver=" + defaultString(dind.StorageDriver, "overlay2"),
	}
	for _, mirror := range dind.RegistryMirrors {
		args = append(args, "--registry-mirror="+mirror)
	}
	args = append(args, dind.ExtraArgs...)

	securityContext := dind.SecurityContext
	if securityContext == nil {
		privileged := true
		runAsRoot := int64(0)
		securityContext = &corev1.SecurityContext{
			Privileged:               &privileged,
			AllowPrivilegeEscalation: &privileged,
			RunAsUser:                &runAsRoot,
			RunAsGroup:               &runAsRoot,
		}
	}
	env := []corev1.EnvVar{{Name: "DOCKER_TLS_CERTDIR", Value: ""}}
	if socketPath != "/var/run/docker.sock" && !slices.ContainsFunc(dind.Env, func(v corev1.EnvVar) bool {
		return v.Name == dockerHostEnvName
	}) {
		env = append(env, corev1.EnvVar{Name: dockerHostEnvName, Value: "unix://" + socketPath})
	}
	env = append(env, dind.Env...)
	volumeMounts := make([]corev1.VolumeMount, 0, 2+len(dind.ExtraVolumeMounts))
	volumeMounts = append(volumeMounts,
		corev1.VolumeMount{Name: volumeDockerSock, MountPath: socketDir},
		corev1.VolumeMount{Name: volumeDindStorage, MountPath: "/var/lib/docker"},
	)
	volumeMounts = append(volumeMounts, dind.ExtraVolumeMounts...)
	return []corev1.Container{{
		Name:            "dind",
		Image:           dind.Image,
		ImagePullPolicy: defaultPullPolicy(dind.ImagePullPolicy),
		Args:            args,
		Env:             env,
		Lifecycle:       dindLifecycle(socketPath, worker.Spec.Docker.PreloadImages),
		RestartPolicy:   &always,
		ReadinessProbe: &corev1.Probe{
			Exec:                &corev1.ExecAction{Command: []string{"docker", "info"}},
			InitialDelaySeconds: 5,
			TimeoutSeconds:      defaultProbeTimeoutSeconds,
			PeriodSeconds:       5,
			SuccessThreshold:    defaultProbeSuccessThreshold,
			FailureThreshold:    12,
		},
		Resources:       dind.Resources,
		SecurityContext: securityContext,
		VolumeMounts:    volumeMounts,
	}}
}

func dindLifecycle(socketPath string, preloadImages []string) *corev1.Lifecycle {
	quotedSocket := shellQuote(socketPath)
	lines := make([]string, 0, 11+len(preloadImages))
	lines = append(lines,
		"set -eu",
		"ready=false",
		"for i in $(seq 1 120); do",
		fmt.Sprintf("  if [ -S %s ] && docker info >/dev/null 2>&1; then", quotedSocket),
		fmt.Sprintf("    chmod 0666 %s", quotedSocket),
		"    ready=true",
		"    break",
		"  fi",
		"  sleep 1",
		"done",
		`if [ "$ready" != true ]; then echo "timed out waiting for dockerd readiness" >&2; exit 1; fi`,
	)
	for _, image := range preloadImages {
		lines = append(lines, "docker pull "+shellQuote(image)+" || true")
	}
	return &corev1.Lifecycle{
		PostStart: &corev1.LifecycleHandler{
			Exec: &corev1.ExecAction{Command: []string{"sh", "-c", strings.Join(lines, "\n")}},
		},
	}
}

func dockerVolumes(worker *bbv1.RbeWorker) []corev1.Volume {
	if worker.Spec.Docker.Mode != bbv1.DockerModeDind {
		return nil
	}
	storage := corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
	if worker.Spec.Docker.Dind != nil && worker.Spec.Docker.Dind.StorageVolume != nil {
		storage = *worker.Spec.Docker.Dind.StorageVolume
	}
	return []corev1.Volume{
		{Name: volumeDockerSock, EmptyDir: &corev1.EmptyDirVolumeSource{}},
		{Name: volumeDindStorage, VolumeSource: storage},
	}
}

func (r *RbeWorkerReconciler) applyScaledObject(ctx context.Context, worker *bbv1.RbeWorker, resolved resolvedConfig) (string, error) {
	scaledObject := &unstructured.Unstructured{}
	scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	scaledObject.SetName(worker.Name)
	scaledObject.SetNamespace(worker.Namespace)
	spec, err := scaledObjectSpec(worker)
	if err != nil {
		return "", err
	}
	op, err := controllerutil.CreateOrPatch(ctx, r.Client, scaledObject, func() error {
		if err := r.claimControl(worker, scaledObject, kindScaledObject); err != nil {
			return err
		}
		// Labels merge, as on the Deployment. KEDA owns scaledobject.keda.sh/name
		// and re-adds it with a full typed Update that also writes
		// spec.advanced.scalingModifiers: {}. Stripping it made the operator and
		// KEDA rewrite the object on every reconcile.
		scaledObject.SetLabels(mergeStringMaps(scaledObject.GetLabels(), resourceLabels(worker)))
		// Annotations are replaced: the RbeWorker owns the pause annotations, so
		// removing autoscaling.keda.sh/paused from it must unpause.
		scaledObject.SetAnnotations(scaledObjectAnnotations(worker))
		return unstructured.SetNestedMap(scaledObject.Object, spec, "spec")
	})
	if r.Recorder != nil && nameConflict(err) == nil {
		r.Recorder.RecordApply(ctx, kindScaledObject, err)
	}
	if err != nil {
		return "", err
	}
	logf.FromContext(ctx).Info("Applied ScaledObject", "scaledobject", scaledObject.GetName(), "operation", op, "configMode", resolved.mode)
	return scaledObject.GetName(), nil
}

func (r *RbeWorkerReconciler) deleteScaledObject(ctx context.Context, worker *bbv1.RbeWorker) error {
	scaledObject := &unstructured.Unstructured{}
	scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	scaledObject.SetName(worker.Name)
	scaledObject.SetNamespace(worker.Namespace)
	if err := r.Get(ctx, types.NamespacedName{Name: worker.Name, Namespace: worker.Namespace}, scaledObject); err != nil {
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}
	if !metav1.IsControlledBy(scaledObject, worker) {
		logf.FromContext(ctx).Info("Skipped deleting unmanaged ScaledObject", "scaledobject", scaledObject.GetName())
		return nil
	}
	if err := r.Delete(ctx, scaledObject); err != nil && !apierrors.IsNotFound(err) && !meta.IsNoMatchError(err) {
		return err
	}
	return nil
}

func scaledObjectSpec(worker *bbv1.RbeWorker) (map[string]any, error) {
	autoscaling := worker.Spec.Autoscaling
	if autoscaling == nil {
		return nil, fmt.Errorf("autoscaling spec is required")
	}
	prom := autoscaling.Prometheus
	query := prom.Query
	if query == "" {
		var platformProperties []bbv1.PlatformProperty
		if worker.Spec.Config.Generated != nil {
			platformProperties = worker.Spec.Config.Generated.PlatformProperties
		}
		if len(platformProperties) == 0 {
			return nil, fmt.Errorf("autoscaling prometheus.query is required when platformProperties are not configured")
		}
		generated, err := buildQueueDepthQuery(worker.Namespace, prom, queueInstanceNamePrefix(worker), queueSizeClass(worker), platformProperties)
		if err != nil {
			return nil, err
		}
		query = generated
	}
	minReplicas := int64(defaultInt32(autoscaling.MinReplicas, 0))
	maxReplicas := int64(defaultInt32(autoscaling.MaxReplicas, 20))
	pollingInterval := int64(defaultInt32(autoscaling.PollingIntervalSeconds, 30))
	cooldownPeriod := int64(defaultInt32(autoscaling.CooldownPeriodSeconds, 600))
	initialCooldownPeriod := int64(defaultInt32(autoscaling.InitialCooldownPeriodSeconds, 0))
	threshold := prom.Threshold
	if threshold == "" {
		threshold = strconv.Itoa(int(generatedConcurrency(worker)))
	}
	metricName := prom.MetricName
	if metricName == "" {
		metricName = metricNameForWorker(worker.Name)
	}
	advanced, err := scaledObjectAdvanced(worker.Name, autoscaling, cooldownPeriod)
	if err != nil {
		return nil, err
	}
	triggers := []any{prometheusTrigger(prom, metricName, threshold, query, prom.Query == "")}
	for _, cron := range autoscaling.Cron {
		triggers = append(triggers, cronTrigger(cron))
	}
	for _, trigger := range autoscaling.AdditionalTriggers {
		triggers = append(triggers, additionalTrigger(trigger))
	}
	if autoscaling.ScaleDownProtection {
		triggers = append(triggers, busyPodsTrigger(worker))
	}
	spec := map[string]any{
		"scaleTargetRef": map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			nameKey:      worker.Name,
		},
		"pollingInterval":       pollingInterval,
		"cooldownPeriod":        cooldownPeriod,
		"initialCooldownPeriod": initialCooldownPeriod,
		"minReplicaCount":       minReplicas,
		"maxReplicaCount":       maxReplicas,
		"advanced":              advanced,
		"triggers":              triggers,
	}
	if autoscaling.IdleReplicas != nil {
		spec["idleReplicaCount"] = int64(*autoscaling.IdleReplicas)
	}
	if autoscaling.Fallback != nil {
		// The behavior default mirrors the KEDA CRD default, so a converged
		// ScaledObject renders exactly what the API server stored and a
		// reconcile sends no patch.
		spec["fallback"] = map[string]any{
			"failureThreshold": int64(autoscaling.Fallback.FailureThreshold),
			"replicas":         int64(autoscaling.Fallback.Replicas),
			"behavior":         defaultString(autoscaling.Fallback.Behavior, "static"),
		}
	}
	return spec, nil
}

func scaledObjectAnnotations(worker *bbv1.RbeWorker) map[string]string {
	if worker.Spec.Autoscaling == nil || len(worker.Spec.Autoscaling.ScaledObjectAnnotations) == 0 {
		return nil
	}
	return maps.Clone(worker.Spec.Autoscaling.ScaledObjectAnnotations)
}

func prometheusTrigger(prom bbv1.PrometheusAutoscalingSpec, metricName, threshold, query string, generatedQuery bool) map[string]any {
	metadata := stringMap(prom.ExtraMetadata)
	// KEDA's default (ignoreNullValues: true) reads an empty result as zero.
	// The generated query is empty only when the scheduler's queue counters are
	// missing, which is a scaler error, not an idle pool. extraMetadata can
	// still set it; a custom query keeps KEDA's default.
	if _, set := metadata["ignoreNullValues"]; generatedQuery && !set {
		metadata["ignoreNullValues"] = "false"
	}
	metadata["serverAddress"] = prom.ServerAddress
	metadata["metricName"] = metricName
	metadata["threshold"] = threshold
	metadata["query"] = query
	if prom.ActivationThreshold != "" {
		metadata["activationThreshold"] = prom.ActivationThreshold
	}
	trigger := map[string]any{
		typeKey:      "prometheus",
		"metricType": "AverageValue",
		metadataKey:  metadata,
	}
	if prom.TriggerName != "" {
		trigger[nameKey] = prom.TriggerName
	}
	if prom.AuthenticationRef != nil {
		authRef := map[string]any{nameKey: prom.AuthenticationRef.Name}
		if prom.AuthenticationRef.Kind != "" {
			authRef["kind"] = prom.AuthenticationRef.Kind
		}
		trigger["authenticationRef"] = authRef
	}
	if prom.UseCachedMetrics != nil {
		trigger["useCachedMetrics"] = *prom.UseCachedMetrics
	}
	return trigger
}

func cronTrigger(cron bbv1.KEDACronTriggerSpec) map[string]any {
	return map[string]any{
		nameKey: cron.Name,
		typeKey: "cron",
		metadataKey: map[string]any{
			"timezone":        cron.Timezone,
			"start":           cron.Start,
			"end":             cron.End,
			"desiredReplicas": strconv.Itoa(int(cron.DesiredReplicas)),
		},
	}
}

func additionalTrigger(trigger bbv1.KEDATriggerSpec) map[string]any {
	result := map[string]any{
		typeKey:     trigger.Type,
		metadataKey: stringMap(trigger.Metadata),
	}
	if trigger.Name != "" {
		result[nameKey] = trigger.Name
	}
	if trigger.MetricType != "" {
		result["metricType"] = trigger.MetricType
	}
	if trigger.AuthenticationRef != nil {
		authRef := map[string]any{nameKey: trigger.AuthenticationRef.Name}
		if trigger.AuthenticationRef.Kind != "" {
			authRef["kind"] = trigger.AuthenticationRef.Kind
		}
		result["authenticationRef"] = authRef
	}
	if trigger.UseCachedMetrics != nil {
		result["useCachedMetrics"] = *trigger.UseCachedMetrics
	}
	return result
}

func stringMap(values map[string]string) map[string]any {
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = value
	}
	return result
}

func scaledObjectAdvanced(workerName string, autoscaling *bbv1.AutoscalingSpec, cooldownPeriod int64) (map[string]any, error) {
	advanced := map[string]any{
		"restoreToOriginalReplicaCount": true,
		"horizontalPodAutoscalerConfig": map[string]any{
			nameKey:    workerName + "-keda",
			"behavior": defaultHorizontalPodAutoscalerBehavior(cooldownPeriod),
		},
	}
	if autoscaling.Advanced == nil {
		return advanced, nil
	}
	if autoscaling.Advanced.RestoreToOriginalReplicaCount != nil {
		advanced["restoreToOriginalReplicaCount"] = *autoscaling.Advanced.RestoreToOriginalReplicaCount
	}
	if autoscaling.Advanced.HorizontalPodAutoscalerConfig != nil {
		hpaConfig := advanced["horizontalPodAutoscalerConfig"].(map[string]any)
		if autoscaling.Advanced.HorizontalPodAutoscalerConfig.Name != "" {
			hpaConfig[nameKey] = autoscaling.Advanced.HorizontalPodAutoscalerConfig.Name
		}
		if autoscaling.Advanced.HorizontalPodAutoscalerConfig.Behavior != nil {
			behavior, err := runtime.DefaultUnstructuredConverter.ToUnstructured(autoscaling.Advanced.HorizontalPodAutoscalerConfig.Behavior)
			if err != nil {
				return nil, fmt.Errorf("convert horizontalPodAutoscalerConfig.behavior: %w", err)
			}
			hpaConfig["behavior"] = behavior
		}
	}
	if autoscaling.Advanced.ScalingModifiers != nil {
		advanced["scalingModifiers"] = scalingModifiers(autoscaling.Advanced.ScalingModifiers)
	}
	return advanced, nil
}

// defaultHorizontalPodAutoscalerBehavior is deliberately ASYMMETRIC: scale up
// immediately, scale down slowly. Queued RBE tasks are work the client is already
// blocked on, so the cost of reacting late is measured in build wall time, while
// the cost of reacting early is a few extra pods that the slow scale-down side
// reclaims. That asymmetry is also what makes an aggressive scale-up safe from
// flapping — nothing can oscillate when coming back down takes cooldownPeriod.
//
// A long scale-up window can hold the pool at its previous size throughout a
// short build. For expensive workers or node pools that cannot absorb bursts,
// raise scaleUp.stabilizationWindowSeconds and lower the policy limits via
// autoscaling.advanced.horizontalPodAutoscalerConfig.behavior.
func defaultHorizontalPodAutoscalerBehavior(cooldownPeriod int64) map[string]any {
	return map[string]any{
		"scaleUp": map[string]any{
			// 0 is Kubernetes' own default: act on the current recommendation.
			"stabilizationWindowSeconds": int64(0),
			"policies": []any{
				map[string]any{typeKey: "Pods", valueKey: int64(8), periodSecondsKey: int64(15)},
				map[string]any{typeKey: "Percent", valueKey: int64(100), periodSecondsKey: int64(15)},
			},
			"selectPolicy": "Max",
		},
		"scaleDown": map[string]any{
			"stabilizationWindowSeconds": cooldownPeriod,
			"policies": []any{
				map[string]any{typeKey: "Percent", valueKey: int64(50), periodSecondsKey: int64(60)},
				map[string]any{typeKey: "Pods", valueKey: int64(2), periodSecondsKey: int64(60)},
			},
			"selectPolicy": "Min",
		},
	}
}

func scalingModifiers(modifiers *bbv1.KEDAScalingModifiersSpec) map[string]any {
	result := map[string]any{
		"target":  modifiers.Target,
		"formula": modifiers.Formula,
	}
	if modifiers.ActivationTarget != "" {
		result["activationTarget"] = modifiers.ActivationTarget
	}
	if modifiers.MetricType != "" {
		result["metricType"] = modifiers.MetricType
	}
	return result
}

// queueSizeClass returns the size_class label of the queue a generated pool
// serves. bb_worker registers in the queue for its runner's sizeClass, so the
// query follows spec.config.generated.sizeClass. The CRD defaults
// prometheus.sizeClass to "0", which makes "0" indistinguishable from unset;
// only a nonzero prometheus.sizeClass overrides the generated value.
func queueSizeClass(worker *bbv1.RbeWorker) string {
	if sizeClass := worker.Spec.Autoscaling.Prometheus.SizeClass; sizeClass != "" && sizeClass != "0" {
		return sizeClass
	}
	if generated := worker.Spec.Config.Generated; generated != nil {
		return strconv.Itoa(int(defaultInt32(generated.SizeClass, 0)))
	}
	return "0"
}

// queueInstanceNamePrefix returns the instance_name_prefix label of the queue
// a generated pool serves. bb_worker registers under its runner's
// instanceNamePrefix, so the query follows spec.config.generated unless
// prometheus.instanceNamePrefix names a queue explicitly.
func queueInstanceNamePrefix(worker *bbv1.RbeWorker) string {
	if prefix := worker.Spec.Autoscaling.Prometheus.InstanceNamePrefix; prefix != "" {
		return prefix
	}
	if generated := worker.Spec.Config.Generated; generated != nil {
		return generated.InstanceNamePrefix
	}
	return ""
}

func buildQueueDepthQuery(namespace string, prom bbv1.PrometheusAutoscalingSpec, instanceNamePrefix, sizeClass string, platformProperties []bbv1.PlatformProperty) (string, error) {
	// bb_scheduler labels queue metrics with the sorted platform, the only
	// order it accepts from workers.
	platform, err := json.Marshal(map[string][]bbv1.PlatformProperty{"properties": sortedPlatformProperties(platformProperties)})
	if err != nil {
		return "", fmt.Errorf("marshal platform properties: %w", err)
	}
	// Defaults mirror the kubebuilder defaults on PrometheusAutoscalingSpec, for
	// objects created before those fields existed or through a client that does
	// not apply CRD defaulting.
	window := defaultString(prom.QueryWindow, "1m")
	resolution := defaultString(prom.QueryResolution, "15s")
	platformLabel := strconv.Quote(string(platform))
	// No "or vector(0)": missing series must yield no data, not zero demand.
	// bb_scheduler creates both counters at zero when it creates the size
	// class queue (at startup for a predeclared queue, otherwise when the first
	// worker registers) and never deletes them. Missing series therefore mean
	// the metrics store is not receiving the scheduler's metrics, or the queue
	// does not exist yet. prometheusTrigger sets ignoreNullValues=false so KEDA
	// reports that as a scaler error and applies the fallback, instead of
	// scaling every pool to its minimum on an empty queue it cannot see.
	return fmt.Sprintf(`avg_over_time((
  clamp_min(
    sum(
      buildbarn_builder_in_memory_build_queue_tasks_scheduled_total{
        namespace=%[1]q,
        instance_name_prefix=%[2]q,
        platform=%[3]s,
        size_class=%[4]q
      }
    )
    -
    sum(
      buildbarn_builder_in_memory_build_queue_tasks_executing_duration_seconds_count{
        namespace=%[1]q,
        instance_name_prefix=%[2]q,
        platform=%[3]s,
        size_class=%[4]q
      }
    ),
    0
  )
)[%[5]s:%[6]s])`, namespace, instanceNamePrefix, platformLabel, sizeClass, window, resolution), nil
}

// seedStatus returns the mutable working copy of a worker's status for a
// reconcile. It MUST deep-copy: setCondition mutates the Conditions slice in
// place, so if the working copy aliased worker.Status, that mutation would also
// change worker.Status — and patchStatus's client.MergeFrom(worker.DeepCopy())
// base, captured afterward, would already contain the new conditions. The diff
// would then omit conditions and condition updates would never be persisted
// (e.g. Ready stuck False after the pod becomes available).
func seedStatus(worker *bbv1.RbeWorker) bbv1.RbeWorkerStatus {
	return *worker.Status.DeepCopy()
}

// claimControl runs first in each CreateOrPatch mutate func. CreateOrPatch has
// already read the live object into obj, so a resourceVersion means the object
// exists. One that exists and is not controlled by worker belongs to someone
// else: return a NameConflict before any field changes, so CreateOrPatch sends
// no patch. Objects created by any released operator version carry this
// controller reference already, so they still reconcile.
func (r *RbeWorkerReconciler) claimControl(worker *bbv1.RbeWorker, obj client.Object, kind string) error {
	if obj.GetResourceVersion() != "" && !metav1.IsControlledBy(obj, worker) {
		return &configNotReadyError{
			reason:  reasonNameConflict,
			message: fmt.Sprintf("%s %q already exists and is not controlled by this RbeWorker; rename the RbeWorker or remove the %s", kind, obj.GetName(), kind),
			requeue: true,
		}
	}
	return controllerutil.SetControllerReference(worker, obj, r.Scheme)
}

// nameConflict returns the NameConflict error wrapped in err, or nil.
func nameConflict(err error) *configNotReadyError {
	notReady := &configNotReadyError{}
	if errors.As(err, &notReady) && notReady.reason == reasonNameConflict {
		return notReady
	}
	return nil
}

// blockOnNameConflict reports a NameConflict as Ready=False on the worker and
// stops this reconcile without error, retrying after nameConflictRequeueAfter.
func (r *RbeWorkerReconciler) blockOnNameConflict(ctx context.Context, worker *bbv1.RbeWorker, status bbv1.RbeWorkerStatus, conditionType string, conflict *configNotReadyError) (ctrl.Result, error) {
	if r.Recorder != nil {
		r.Recorder.RecordError(ctx, conflict.reason)
	}
	setCondition(&status, conditionType, metav1.ConditionFalse, conflict.reason, conflict.message, worker.Generation)
	setCondition(&status, conditionReady, metav1.ConditionFalse, conflict.reason, conflict.message, worker.Generation)
	setCondition(&status, conditionReconciling, metav1.ConditionFalse, "Blocked", conflict.message, worker.Generation)
	return ctrl.Result{RequeueAfter: nameConflictRequeueAfter}, r.patchStatus(ctx, worker, status)
}

func (r *RbeWorkerReconciler) patchStatus(ctx context.Context, worker *bbv1.RbeWorker, status bbv1.RbeWorkerStatus) error {
	reconciled := meta.FindStatusCondition(status.Conditions, conditionReconciling)
	if r.WorkerReplacement && worker.Spec.Config.Generated != nil && reconciled != nil &&
		reconciled.Reason == "Reconciled" && reconciled.ObservedGeneration == worker.Generation {
		setCondition(&status, conditionReplacementAvailable, metav1.ConditionTrue, "SchedulerConfigured",
			"The operator can drain and replace individual worker pods", worker.Generation)
	} else {
		meta.RemoveStatusCondition(&status.Conditions, conditionReplacementAvailable)
	}
	if reflect.DeepEqual(worker.Status, status) {
		return nil
	}
	patch := client.MergeFrom(worker.DeepCopy())
	worker.Status = status
	if err := r.Status().Patch(ctx, worker, patch); err != nil {
		return fmt.Errorf("patch worker status: %w", err)
	}
	return nil
}

func setCondition(status *bbv1.RbeWorkerStatus, conditionType string, conditionStatus metav1.ConditionStatus, reason, message string, generation int64) {
	meta.SetStatusCondition(&status.Conditions, metav1.Condition{
		Type:               conditionType,
		Status:             conditionStatus,
		ObservedGeneration: generation,
		Reason:             reason,
		Message:            message,
	})
}

func renderGeneratedConfig(worker *bbv1.RbeWorker, workerKey, runnerKey string, embedWorkerCommon bool) (map[string]string, error) {
	workerConfig, err := generatedWorkerConfigJSON(worker)
	if err != nil {
		return nil, err
	}
	// Keep the workerConfig(config) interface usable by custom worker-common
	// libraries while sourcing the endpoint exclusively from the pod environment.
	workerConfig += fmt.Sprintf(" + { completedActionLoggerAddress: std.extVar('%s') }", bbcalAddressEnvName)
	runnerConfig, err := generatedRunnerConfigJSON(worker)
	if err != nil {
		return nil, err
	}
	data := map[string]string{
		workerKey: fmt.Sprintf("local wc = import '%s';\n\nwc.workerConfig(\n  config=%s,\n)\n", generatedWorkerCommonKey, workerConfig),
		runnerKey: fmt.Sprintf("local wc = import '%s';\n\nwc.runnerConfig(\n  runner=%s,\n)\n", generatedWorkerCommonKey, runnerConfig),
	}
	// Emit the built-in buildbarn-worker-v1 worker-common.libsonnet only when the
	// user hasn't supplied their own; the worker/runner Jsonnet imports it either way.
	if embedWorkerCommon {
		data[generatedWorkerCommonKey] = generatedWorkerCommonLibsonnet
	}
	return data, nil
}

func generatedWorkerConfigJSON(worker *bbv1.RbeWorker) (string, error) {
	generated := worker.Spec.Config.Generated
	env := make(map[string]string, len(generated.EnvironmentVariables)+3)
	maps.Copy(env, generated.EnvironmentVariables)
	if worker.Spec.Docker.Mode == bbv1.DockerModeDind || worker.Spec.Docker.Mode == bbv1.DockerModeSysbox {
		socketPath := dockerSocketPath(worker)
		setDefaultString(env, "DOCKER_HOST", "unix://"+socketPath)
		setDefaultString(env, "TESTCONTAINERS_HOST_OVERRIDE", "localhost")
		setDefaultString(env, "TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE", socketPath)
	}
	config := map[string]any{
		"concurrency":              generatedConcurrency(worker),
		"sizeClass":                defaultInt32(generated.SizeClass, 0),
		"platformProperties":       sortedPlatformProperties(generated.PlatformProperties),
		"environmentVariables":     env,
		"inputDownloadConcurrency": defaultInt32(generated.InputDownloadConcurrency, 9),
		"outputUploadConcurrency":  defaultInt32(generated.OutputUploadConcurrency, 11),
		"virtualBuildDirectory":    generatedVirtualBuildDirectory(generated.VirtualBuildDirectory),
		"prefetching":              generatedPrefetching(generated.Prefetching),
	}
	if native := generatedNativeBuildDirectory(generated); native != nil {
		config["nativeBuildDirectory"] = native
	}
	if casCache := generatedCASCache(generated.CASCache); casCache != nil {
		config["casCache"] = casCache
	}
	if generated.InstanceNamePrefix != "" {
		config["instanceNamePrefix"] = generated.InstanceNamePrefix
	}
	if persistentWorkers := generatedPersistentWorkers(worker); persistentWorkers != nil {
		config["persistentWorkers"] = persistentWorkers
	}
	if generated.SchedulerAddress != "" {
		config["schedulerAddress"] = generated.SchedulerAddress
	}
	if generated.DefaultExecutionTimeout != "" {
		config["defaultExecutionTimeout"] = generated.DefaultExecutionTimeout
	}
	if generated.MaximumExecutionTimeout != "" {
		config["maximumExecutionTimeout"] = generated.MaximumExecutionTimeout
	}
	if workerMountPath := workerStorageMountPath(worker); workerMountPath != "/worker" {
		config["workerMountPath"] = workerMountPath
	}
	if casMountPath := casStorageMountPath(worker); casMountPath != "/storage-worker-cas" {
		config["casMountPath"] = casMountPath
	}
	data, err := json.MarshalIndent(config, "  ", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal generated worker config: %w", err)
	}
	return string(data), nil
}

// sortedPlatformProperties returns a copy sorted by name and then value, the
// order REv2 requires. bb_scheduler rejects a worker whose platform is in any
// other order, while the CRD's map-typed list lets users write any order.
func sortedPlatformProperties(properties []bbv1.PlatformProperty) []bbv1.PlatformProperty {
	sorted := slices.Clone(properties)
	slices.SortFunc(sorted, func(a, b bbv1.PlatformProperty) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Value, b.Value))
	})
	return sorted
}

// generatedPrefetching renders the FSAC prefetching block, or null when the pool
// does not opt in. The key is always emitted so the embedded worker-common can
// read config.prefetching without a std.objectHas guard.
func generatedPrefetching(pf *bbv1.PrefetchingSpec) any {
	if pf == nil {
		return nil
	}
	return map[string]any{
		"enabled":                     true,
		"bloomFilterBitsPerPath":      defaultInt32(pf.BloomFilterBitsPerPath, 14),
		"bloomFilterMaximumSizeBytes": defaultInt64(pf.BloomFilterMaximumSizeBytes, 65536),
	}
}

// persistentWorkersMaximumCount returns how many persistent workers a pod of
// the pool keeps. One per action is not enough for builds that use several
// tools: these would keep replacing each other.
func persistentWorkersMaximumCount(worker *bbv1.RbeWorker) int32 {
	return defaultInt32(worker.Spec.Config.Generated.PersistentWorkers.MaximumCount, 2*generatedConcurrency(worker))
}

// generatedPersistentWorkers renders the bb_worker side of the persistent
// worker settings, and nil for a pool without them, whose config JSON then
// carries no persistentWorkers key.
func generatedPersistentWorkers(worker *bbv1.RbeWorker) any {
	pw := worker.Spec.Config.Generated.PersistentWorkers
	if pw == nil {
		return nil
	}
	config := map[string]any{"maximumCount": persistentWorkersMaximumCount(worker)}
	// Left out unless set: releases of the fork from before this limit existed
	// reject the field.
	if pw.MaximumMemorySizeBytes != nil {
		config["maximumMemorySizeBytes"] = *pw.MaximumMemorySizeBytes
	}
	return config
}

func generatedRunnerConfigJSON(worker *bbv1.RbeWorker) (string, error) {
	generated := worker.Spec.Config.Generated
	runner := map[string]any{
		"setTmpdirEnvironmentVariable": boolValue(generated.Runner.SetTmpdirEnvironmentVariable, false),
		"runCommandsAs":                generated.Runner.RunCommandsAs,
	}
	if pw := generated.PersistentWorkers; pw != nil {
		runner["persistentWorkers"] = map[string]any{
			"sessionLeaseDuration": defaultString(pw.SessionLeaseDuration, "60s"),
		}
	}
	if isolatesActionNetwork(worker) {
		// The launcher only filters this UID. Without runCommandsAs, actions
		// would run as the runner's own UID 0 and bypass the policy.
		credentials := actionCredentials(worker)
		runner["runCommandsAs"] = &credentials
	}
	if workerMountPath := workerStorageMountPath(worker); workerMountPath != "/worker" {
		runner["workerMountPath"] = workerMountPath
	}
	data, err := json.MarshalIndent(runner, "  ", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal generated runner config: %w", err)
	}
	return string(data), nil
}

// Default limits of the worker-local read-caching CAS (/storage-worker-cas).
// A 1 GiB key_location_map (~16M entries) keeps occupancy comfortably below
// the probe limit across a 16 GiB blocks store even when workloads are
// dominated by small (<5 KB) chunks and directory blobs.
const (
	defaultCASKeyLocationMapSizeBytes          = 1024 * 1024 * 1024
	defaultCASKeyLocationMapMaximumGetAttempts = 16
	defaultCASKeyLocationMapMaximumPutAttempts = 64
	defaultCASBlocksSizeBytes                  = 16 * 1024 * 1024 * 1024
)

// generatedCASCache renders the worker-local CAS sizing overrides when the pool
// sets spec.config.generated.casCache, and nil otherwise so pools that leave it
// unset emit no casCache key in their config JSON.
func generatedCASCache(cc *bbv1.CASCacheSpec) any {
	if cc == nil {
		return nil
	}
	return map[string]any{
		"keyLocationMapSizeBytes":          defaultInt64(cc.KeyLocationMapSizeBytes, defaultCASKeyLocationMapSizeBytes),
		"keyLocationMapMaximumGetAttempts": defaultInt32(cc.KeyLocationMapMaximumGetAttempts, defaultCASKeyLocationMapMaximumGetAttempts),
		"keyLocationMapMaximumPutAttempts": defaultInt32(cc.KeyLocationMapMaximumPutAttempts, defaultCASKeyLocationMapMaximumPutAttempts),
		"blocksSizeBytes":                  defaultInt64(cc.BlocksSizeBytes, defaultCASBlocksSizeBytes),
	}
}

// Default limits of the hardlinking cache behind a native build directory.
// These are the values the template hardcoded before nativeBuildDirectory
// existed, so native pools that don't set the block render as before.
const (
	defaultNativeMaximumCacheFileCount = 100000
	defaultNativeMaximumCacheSizeBytes = 5 * 1024 * 1024 * 1024
)

// generatedNativeBuildDirectory renders the native cache limits for a pool
// without a virtual build directory, and nil for a virtual pool, whose config
// JSON then carries no nativeBuildDirectory key. The template reads the key
// only when it renders a native build directory.
func generatedNativeBuildDirectory(generated *bbv1.GeneratedConfigSpec) any {
	if generated.VirtualBuildDirectory != nil {
		return nil
	}
	nbd := generated.NativeBuildDirectory
	if nbd == nil {
		nbd = &bbv1.NativeBuildDirectorySpec{}
	}
	return map[string]any{
		"maximumCacheFileCount": defaultInt64(nbd.MaximumCacheFileCount, defaultNativeMaximumCacheFileCount),
		"maximumCacheSizeBytes": defaultInt64(nbd.MaximumCacheSizeBytes, defaultNativeMaximumCacheSizeBytes),
	}
}

func generatedVirtualBuildDirectory(vbd *bbv1.VirtualBuildDirectorySpec) any {
	if vbd == nil {
		return nil
	}
	fuse := map[string]any{
		"directoryEntryValidity": defaultString(vbd.FUSE.DirectoryEntryValidity, "300s"),
		"inodeAttributeValidity": defaultString(vbd.FUSE.InodeAttributeValidity, "300s"),
		"allowOther":             boolValue(vbd.FUSE.AllowOther, true),
		"mountMethod":            defaultString(vbd.FUSE.MountMethod, "DIRECT"),
	}
	// The kernel tunables are opt-in: leaving the keys out keeps the config of
	// pools that don't set them identical to what earlier operators rendered.
	if vbd.FUSE.MaximumBackgroundTasks != nil {
		fuse["maximumBackgroundTasks"] = *vbd.FUSE.MaximumBackgroundTasks
	}
	if len(vbd.FUSE.LinuxBackingDevInfoTunables) > 0 {
		fuse["linuxBackingDevInfoTunables"] = vbd.FUSE.LinuxBackingDevInfoTunables
	}
	return map[string]any{
		"enabled":                             true,
		"filePoolPath":                        vbd.FilePoolPath,
		"filePoolSizeBytes":                   vbd.FilePoolSizeBytes,
		"maximumFilePoolFileCount":            vbd.MaximumFilePoolFileCount,
		"maximumFilePoolSizeBytes":            vbd.MaximumFilePoolSizeBytes,
		"maximumExecutionTimeoutCompensation": defaultString(vbd.MaximumExecutionTimeoutCompensation, "3600s"),
		"maximumWritableFileUploadDelay":      defaultString(vbd.MaximumWritableFileUploadDelay, "60s"),
		"shuffleDirectoryListings":            boolValue(vbd.ShuffleDirectoryListings, false),
		"fuse":                                fuse,
	}
}

func dataForItems(configMap *corev1.ConfigMap, items []corev1.KeyToPath) (map[string]string, error) {
	data := make(map[string]string, len(configMap.Data))
	if len(items) == 0 {
		maps.Copy(data, configMap.Data)
		return data, nil
	}
	for _, item := range items {
		value, ok := configMap.Data[item.Key]
		if !ok {
			return nil, fmt.Errorf("ConfigMap %q is missing key %q", configMap.Name, item.Key)
		}
		path := item.Path
		if path == "" {
			path = item.Key
		}
		data[path] = value
	}
	return data, nil
}

func normalizedItems(items []corev1.KeyToPath, defaults []corev1.KeyToPath) []corev1.KeyToPath {
	if len(items) == 0 {
		items = defaults
	}
	if len(items) == 0 {
		return nil
	}
	out := make([]corev1.KeyToPath, 0, len(items))
	for _, item := range items {
		if item.Path == "" {
			item.Path = item.Key
		}
		out = append(out, item)
	}
	return out
}

func applyContainerDefaults(containers []corev1.Container) {
	for i := range containers {
		if containers[i].TerminationMessagePath == "" {
			containers[i].TerminationMessagePath = corev1.TerminationMessagePathDefault
		}
		if containers[i].TerminationMessagePolicy == "" {
			containers[i].TerminationMessagePolicy = corev1.TerminationMessageReadFile
		}
		applyProbeDefaults(containers[i].LivenessProbe)
		applyProbeDefaults(containers[i].ReadinessProbe)
		applyProbeDefaults(containers[i].StartupProbe)
	}
}

func applyProbeDefaults(probe *corev1.Probe) {
	if probe == nil {
		return
	}
	if probe.TimeoutSeconds == 0 {
		probe.TimeoutSeconds = defaultProbeTimeoutSeconds
	}
	if probe.PeriodSeconds == 0 {
		probe.PeriodSeconds = defaultProbePeriodSeconds
	}
	if probe.SuccessThreshold == 0 {
		probe.SuccessThreshold = defaultProbeSuccessThreshold
	}
	if probe.FailureThreshold == 0 {
		probe.FailureThreshold = defaultProbeFailureThreshold
	}
}

func int32Ptr(value int32) *int32 {
	return &value
}

func int64Ptr(value int64) *int64 {
	return &value
}

func hashConfigData(parts ...map[string]string) string {
	hash := sha256.New()
	for _, part := range parts {
		keys := make([]string, 0, len(part))
		for key := range part {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		for _, key := range keys {
			hash.Write([]byte(key))
			hash.Write([]byte{0})
			hash.Write([]byte(part[key]))
			hash.Write([]byte{0})
		}
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func configArgPath(path string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	return configMountPath + "/" + path
}

func configItemPath(path string) string {
	return strings.TrimPrefix(configArgPath(path), configMountPath+"/")
}

func resourceLabels(worker *bbv1.RbeWorker) map[string]string {
	return map[string]string{
		labelName:      "bb-worker",
		labelComponent: workerName,
		labelManagedBy: "bb-worker-operator",
		labelPartOf:    "buildbarn",
		labelWorker:    worker.Name,
	}
}

func selectorLabels(worker *bbv1.RbeWorker) map[string]string {
	return map[string]string{
		labelName:   "bb-worker",
		labelWorker: worker.Name,
	}
}

func deploymentAnnotations() map[string]string {
	return map[string]string{
		"prometheus.io/port":   "9980",
		"prometheus.io/scrape": trueString,
	}
}

func mergeStringMaps(inputs ...map[string]string) map[string]string {
	out := make(map[string]string)
	for _, input := range inputs {
		maps.Copy(out, input)
	}
	return out
}

func fieldEnv(name, fieldPath string) corev1.EnvVar {
	return corev1.EnvVar{
		Name: name,
		ValueFrom: &corev1.EnvVarSource{
			FieldRef: &corev1.ObjectFieldSelector{
				APIVersion: "v1",
				FieldPath:  fieldPath,
			},
		},
	}
}

func defaultVolume(source *corev1.VolumeSource) corev1.VolumeSource {
	if source == nil || reflect.DeepEqual(*source, corev1.VolumeSource{}) {
		return corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
	}
	return *source
}

func runnerInstallerEnabled(worker *bbv1.RbeWorker) bool {
	if worker.Spec.Runner.InstallerEnabled != nil {
		return *worker.Spec.Runner.InstallerEnabled
	}
	return worker.Spec.Docker.Mode != bbv1.DockerModeSysbox
}

func defaultPullPolicy(policy corev1.PullPolicy) corev1.PullPolicy {
	if policy == "" {
		return corev1.PullIfNotPresent
	}
	return policy
}

// setDeploymentConditions sets the conditions derived from the Deployment and
// returns the Ready state they imply: capacity first, then action network
// isolation for pools that request it.
func setDeploymentConditions(status *bbv1.RbeWorkerStatus, worker *bbv1.RbeWorker, deployment *appsv1.Deployment) conditionState {
	ready := conditionState{metav1.ConditionTrue, "Ready", "RbeWorker resources are ready"}
	hasCapacity := deploymentHasCapacity(deployment)
	if hasCapacity {
		setCondition(status, conditionDeploymentAvailable, metav1.ConditionTrue, "Available", "Deployment is available", worker.Generation)
	} else {
		ready = conditionState{metav1.ConditionFalse, "WaitingForReplicas", "Deployment has no available replicas"}
		setCondition(status, conditionDeploymentAvailable, ready.status, ready.reason, ready.message, worker.Generation)
	}
	if !isolatesActionNetwork(worker) {
		meta.RemoveStatusCondition(&status.Conditions, conditionActionNetworkIsolated)
		return ready
	}
	isolation := actionNetworkIsolation(deployment)
	setCondition(status, conditionActionNetworkIsolated, isolation.status, isolation.reason, isolation.message, worker.Generation)
	if hasCapacity && isolation.status != metav1.ConditionTrue {
		return conditionState{metav1.ConditionFalse, isolation.reason, isolation.message}
	}
	return ready
}

// deploymentHasCapacity reports whether the Deployment wants no replicas or has
// at least one available. It reads the target from the Deployment rather than
// spec.replicas, which KEDA (autoscaling) or an external scaler
// (manageReplicas=false) overrides.
func deploymentHasCapacity(deployment *appsv1.Deployment) bool {
	// The API server defaults an unset Deployment.spec.replicas to 1.
	return defaultInt32(deployment.Spec.Replicas, 1) == 0 || deployment.Status.AvailableReplicas > 0
}

func desiredReplicas(worker *bbv1.RbeWorker) int32 {
	if worker.Spec.Replicas == nil {
		return 0
	}
	return *worker.Spec.Replicas
}

func isAutoscalingEnabled(worker *bbv1.RbeWorker) bool {
	return worker.Spec.Autoscaling != nil && worker.Spec.Autoscaling.Enabled
}

func managesReplicas(worker *bbv1.RbeWorker) bool {
	return worker.Spec.ManageReplicas == nil || *worker.Spec.ManageReplicas
}

func configMode(worker *bbv1.RbeWorker) string {
	if worker.Spec.Config.Generated != nil {
		return "generated"
	}
	if worker.Spec.Config.Files != nil {
		return "files"
	}
	return "unknown"
}

func rolloutOnChange(worker *bbv1.RbeWorker) bool {
	return boolValue(worker.Spec.Config.RolloutOnChange, true)
}

func instanceName(worker *bbv1.RbeWorker) string {
	return strings.TrimPrefix(worker.Name, "worker-")
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func defaultInt32(value *int32, fallback int32) int32 {
	if value == nil {
		return fallback
	}
	return *value
}

func defaultInt64(value *int64, fallback int64) int64 {
	if value == nil {
		return fallback
	}
	return *value
}

func boolValue(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}

func generatedConcurrency(worker *bbv1.RbeWorker) int32 {
	if worker.Spec.Config.Generated == nil {
		return 1
	}
	return defaultInt32(worker.Spec.Config.Generated.Concurrency, 1)
}

func metricNameForWorker(name string) string {
	return strings.ReplaceAll(name, "-", "_") + "_active_or_queued_tasks"
}

func setDefaultString(values map[string]string, key, value string) {
	if _, ok := values[key]; !ok {
		values[key] = value
	}
}

func workerStorageMountPath(worker *bbv1.RbeWorker) string {
	return pathpkg.Clean(defaultString(worker.Spec.Storage.WorkerMountPath, "/worker"))
}

func casStorageMountPath(worker *bbv1.RbeWorker) string {
	return pathpkg.Clean(defaultString(worker.Spec.Storage.CASMountPath, "/storage-worker-cas"))
}

func dockerSocketPath(worker *bbv1.RbeWorker) string {
	return pathpkg.Clean(defaultString(worker.Spec.Docker.SocketPath, "/var/run/docker.sock"))
}

func cloneHostAliases(aliases []corev1.HostAlias) []corev1.HostAlias {
	if len(aliases) == 0 {
		return nil
	}
	out := make([]corev1.HostAlias, len(aliases))
	for i := range aliases {
		out[i] = *aliases[i].DeepCopy()
	}
	return out
}

func cloneContainers(containers []corev1.Container) []corev1.Container {
	if len(containers) == 0 {
		return nil
	}
	out := make([]corev1.Container, len(containers))
	for i := range containers {
		out[i] = *containers[i].DeepCopy()
	}
	return out
}

func cloneProbe(probe *corev1.Probe) *corev1.Probe {
	if probe == nil {
		return nil
	}
	return probe.DeepCopy()
}

func cloneLifecycle(lifecycle *corev1.Lifecycle) *corev1.Lifecycle {
	if lifecycle == nil {
		return nil
	}
	return lifecycle.DeepCopy()
}

// initResources bounds the operator-owned init containers. They copy one binary
// or create a few directories, then exit, and the pod's scheduling request is
// the larger of its init and app requests, so these never size the pod.
func initResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    apiresource.MustParse("10m"),
			corev1.ResourceMemory: apiresource.MustParse("32Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    apiresource.MustParse("500m"),
			corev1.ResourceMemory: apiresource.MustParse("128Mi"),
		},
	}
}

// sidecarResources bounds the FUSE cleanup sidecar. A native sidecar runs for
// the pod's lifetime and its requests add to the worker and runner, so keep
// them minimal: it sleeps until SIGTERM unmounts the build directory.
func sidecarResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    apiresource.MustParse("5m"),
			corev1.ResourceMemory: apiresource.MustParse("8Mi"),
		},
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    apiresource.MustParse("100m"),
			corev1.ResourceMemory: apiresource.MustParse("32Mi"),
		},
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

const generatedWorkerCommonLibsonnet = `local common = import 'common.libsonnet';

{
  workerConfig(config):: (
    local workerMountPath = if std.objectHas(config, 'workerMountPath') && config.workerMountPath != '' then config.workerMountPath else '/worker';
    local casMountPath = if std.objectHas(config, 'casMountPath') && config.casMountPath != '' then config.casMountPath else '/storage-worker-cas';
    local schedulerConfig =
      if std.objectHas(config, 'schedulerAddress') && config.schedulerAddress != '' then
        { address: config.schedulerAddress }
      else if std.objectHas(common, 'scheduler') then
        common.scheduler
      else
        { address: 'scheduler:8983' };
    local useVirtual = config.virtualBuildDirectory != null && config.virtualBuildDirectory.enabled;
    local nativeBuildDirectory = {
      native: {
        buildDirectoryPath: workerMountPath + '/build',
        cacheDirectoryPath: workerMountPath + '/cache',
        maximumCacheFileCount: config.nativeBuildDirectory.maximumCacheFileCount,
        maximumCacheSizeBytes: config.nativeBuildDirectory.maximumCacheSizeBytes,
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
    };
    local virtualBuildDirectoryConfig = {
      virtual: {
        mount: {
          mountPath: workerMountPath + '/build',
          fuse: {
            directoryEntryValidity: config.virtualBuildDirectory.fuse.directoryEntryValidity,
            inodeAttributeValidity: config.virtualBuildDirectory.fuse.inodeAttributeValidity,
            allowOther: config.virtualBuildDirectory.fuse.allowOther,
            mountMethod: config.virtualBuildDirectory.fuse.mountMethod,
            // Kernel tunables are omitted unless the pool sets them, so the
            // rendered mount config is unchanged for pools that don't.
            [if std.objectHas(config.virtualBuildDirectory.fuse, 'maximumBackgroundTasks') then 'maximumBackgroundTasks']: config.virtualBuildDirectory.fuse.maximumBackgroundTasks,
            [if std.objectHas(config.virtualBuildDirectory.fuse, 'linuxBackingDevInfoTunables') then 'linuxBackingDevInfoTunables']: config.virtualBuildDirectory.fuse.linuxBackingDevInfoTunables,
          },
        },
        maximumExecutionTimeoutCompensation: config.virtualBuildDirectory.maximumExecutionTimeoutCompensation,
        maximumWritableFileUploadDelay: config.virtualBuildDirectory.maximumWritableFileUploadDelay,
        shuffleDirectoryListings: config.virtualBuildDirectory.shuffleDirectoryListings,
      },
    };
    local filePoolConfig = if !useVirtual then {} else {
      filePool: {
        blockDevice: {
          file: {
            path: config.virtualBuildDirectory.filePoolPath,
            sizeBytes: config.virtualBuildDirectory.filePoolSizeBytes,
          },
        },
      },
    };
    local virtualRunnerExtras = if !useVirtual then {} else {
      maximumFilePoolFileCount: config.virtualBuildDirectory.maximumFilePoolFileCount,
      maximumFilePoolSizeBytes: config.virtualBuildDirectory.maximumFilePoolSizeBytes,
    };
    // Only pools that ask for persistent workers get these fields, because
    // upstream's bb_worker rejects them.
    local persistentWorkerExtras = if !std.objectHas(config, 'persistentWorkers') then {} else {
      enablePersistentWorkers: true,
      maximumPersistentWorkers: config.persistentWorkers.maximumCount,
      [if std.objectHas(config.persistentWorkers, 'maximumMemorySizeBytes') then 'maximumPersistentWorkersMemorySizeBytes']: config.persistentWorkers.maximumMemorySizeBytes,
    };
    local completedActionLoggers = if config.completedActionLoggerAddress == '' then {} else {
      completedActionLoggers: [{
        client: {
          address: config.completedActionLoggerAddress,
        },
        maximumSendQueueSize: 1000,
      }],
    };
    // FSAC-driven input prefetching. Only meaningful with the virtual build
    // directory (a native one materializes the whole input root anyway), so it
    // is gated on useVirtual as well as on the pool opting in — the controller
    // rejects that combination up front, this is belt-and-braces.
    //
    // fileSystemAccessCache must exist in the imported common.libsonnet, which
    // the buildbarn chart only emits when storage.persistence.fsac.enabled=true.
    // std.objectHas keeps a pool that opts in against a chart without the store
    // from failing to evaluate; it silently runs without prefetching instead of
    // crash-looping the worker.
    local prefetchingConfig = (
      if !useVirtual
         || config.prefetching == null
         || !config.prefetching.enabled
         || !std.objectHas(common, 'fileSystemAccessCache') then {} else {
        prefetching: {
          fileSystemAccessCache: common.fileSystemAccessCache,
          bloomFilterBitsPerPath: config.prefetching.bloomFilterBitsPerPath,
          bloomFilterMaximumSizeBytes: config.prefetching.bloomFilterMaximumSizeBytes,
        },
      }
    );
    local commonCAS = common.blobstore.contentAddressableStorage;
    local casCache = if std.objectHas(config, 'casCache') && config.casCache != null then config.casCache else {};
    local casKeyLocationMapSizeBytes = if std.objectHas(casCache, 'keyLocationMapSizeBytes') then casCache.keyLocationMapSizeBytes else 1024 * 1024 * 1024;
    local casKeyLocationMapMaximumGetAttempts = if std.objectHas(casCache, 'keyLocationMapMaximumGetAttempts') then casCache.keyLocationMapMaximumGetAttempts else 16;
    local casKeyLocationMapMaximumPutAttempts = if std.objectHas(casCache, 'keyLocationMapMaximumPutAttempts') then casCache.keyLocationMapMaximumPutAttempts else 64;
    local casBlocksSizeBytes = if std.objectHas(casCache, 'blocksSizeBytes') then casCache.blocksSizeBytes else 16 * 1024 * 1024 * 1024;
    local casConfig = {
      chunkStorage: {
        readCaching: {
          slow: commonCAS.chunkStorage,
          fast: {
            'local': {
              keyLocationMap: {
                onBlockDevice: {
                  file: {
                    path: casMountPath + '/key_location_map',
                    sizeBytes: casKeyLocationMapSizeBytes,
                  },
                },
                maximumGetAttempts: casKeyLocationMapMaximumGetAttempts,
                maximumPutAttempts: casKeyLocationMapMaximumPutAttempts,
              },
              oldBlocks: 2,
              currentBlocks: 12,
              newBlocks: 1,
              blocksOnBlockDevice: {
                source: {
                  file: {
                    path: casMountPath + '/blocks',
                    sizeBytes: casBlocksSizeBytes,
                  },
                },
                spareBlocks: 1,
              },
              persistent: {
                stateDirectoryPath: casMountPath + '/persistent_state',
                minimumEpochInterval: '300s',
              },
            },
          },
          replicator: { deduplicating: { 'local': {} } },
        },
      },
      chunkMappingStorage: commonCAS.chunkMappingStorage,
      cdcParameterCache: if std.objectHas(commonCAS, 'cdcParameterCache') then
        commonCAS.cdcParameterCache
      else {
        cacheSize: 1000,
        cacheDuration: '60s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
      chunkMappingCache: if std.objectHas(commonCAS, 'chunkMappingCache') then
        commonCAS.chunkMappingCache
      else {
        cacheSize: 1000,
        cacheDuration: '3600s',
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
      [if std.objectHas(commonCAS, 'chunkCache') then 'chunkCache']: commonCAS.chunkCache,
    };
    // Buildbarn's content-defined chunking (CDC) schema is the only one this
    // operator generates. Fail with the reason instead of a missing-field
    // trace when the imported common.libsonnet is still pre-CDC.
    assert std.objectHas(commonCAS, 'chunkStorage') && std.objectHas(commonCAS, 'chunkMappingStorage') :
           'common.libsonnet is not a CDC Buildbarn configuration: blobstore.contentAddressableStorage needs chunkStorage and chunkMappingStorage. This operator generates CDC worker configuration only; upgrade the Buildbarn chart to 1.0.0 or later.';
    assert std.objectHas(common, 'portalUrl') :
           'common.libsonnet has no portalUrl, which CDC Buildbarn workers require. Upgrade the Buildbarn chart to 1.0.0 or later, or add portalUrl to a custom common.libsonnet.';
    {
      blobstore: {
        actionCache: common.blobstore.actionCache,
        contentAddressableStorage: casConfig,
      },
      portalUrl: common.portalUrl,
      maximumMessageSizeBytes: common.maximumMessageSizeBytes,
      scheduler: schedulerConfig,
    } + filePoolConfig + {
      global: common.global {
        setUmask: { umask: 0 },
      },
      buildDirectories: [(
        if useVirtual then virtualBuildDirectoryConfig else nativeBuildDirectory
      ) + {
        runners: [{
          endpoint: { address: 'unix://' + workerMountPath + '/runner' },
          concurrency: config.concurrency,
          platform: {
            properties: config.platformProperties,
          },
          environmentVariables: config.environmentVariables,
          workerId: {
            pod: std.extVar('POD_NAME'),
            node: std.extVar('NODE_NAME'),
          },
          // size_class (bb_worker.RunnerConfiguration field 12). Omitted when 0
          // so single-size pools render exactly as before; a value >0 makes this
          // pool one class of a multi-size-class queue for the ISCC to route on.
          [if std.objectHas(config, 'sizeClass') && config.sizeClass != 0 then 'sizeClass']: config.sizeClass,
          // instance_name_prefix (bb_worker.RunnerConfiguration field 13).
          // Omitted when empty so shared pools render exactly as before; a
          // prefix restricts this pool to operations under that instance name.
          [if std.objectHas(config, 'instanceNamePrefix') && config.instanceNamePrefix != '' then 'instanceNamePrefix']: config.instanceNamePrefix,
          [if std.objectHas(config, 'defaultExecutionTimeout') && config.defaultExecutionTimeout != '' then 'defaultExecutionTimeout']: config.defaultExecutionTimeout,
          [if std.objectHas(config, 'maximumExecutionTimeout') && config.maximumExecutionTimeout != '' then 'maximumExecutionTimeout']: config.maximumExecutionTimeout,
        } + virtualRunnerExtras + persistentWorkerExtras],
      }],
      inputDownloadConcurrency: config.inputDownloadConcurrency,
      outputUploadConcurrency: config.outputUploadConcurrency,
      directoryCache: {
        maximumCount: 5000,
        maximumSizeBytes: 10000 * 1024,
        cacheReplacementPolicy: 'LEAST_RECENTLY_USED',
      },
    } + completedActionLoggers + prefetchingConfig
  ),

  runnerConfig(runner):: (
    local workerMountPath = if std.objectHas(runner, 'workerMountPath') && runner.workerMountPath != '' then runner.workerMountPath else '/worker';
    {
      buildDirectoryPath: workerMountPath + '/build',
      global: common.global {
        diagnosticsHttpServer:: null,
      },
      grpcServers: [{
        listenPaths: [workerMountPath + '/runner'],
        authenticationPolicy: { allow: {} },
        // Kubernetes signals bb_worker and bb_runner together. bb_worker
        // finishes its in-flight action, so the runner must too rather than
        // abort it; bb-storage documents this pod layout as needing it.
        stopGracefully: true,
      }],
      set_tmpdir_environment_variable: runner.setTmpdirEnvironmentVariable,
    } + (
      if runner.runCommandsAs == null then {} else {
        runCommandsAs: {
          userId: runner.runCommandsAs.userID,
          groupId: runner.runCommandsAs.groupID,
        },
      }
    ) + (
      if !std.objectHas(runner, 'persistentWorkers') then {} else {
        persistentWorkers: {
          maximumWorkResponseSizeBytes: 64 * 1024 * 1024,
          sessionLeaseDuration: runner.persistentWorkers.sessionLeaseDuration,
        },
      }
    )
  ),
}
`
