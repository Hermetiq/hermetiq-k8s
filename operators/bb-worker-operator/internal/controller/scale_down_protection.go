package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	"github.com/prometheus/client_golang/prometheus"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/metrics"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	busyPodsMetric = "bb_worker_operator_busy_pods"
	managedCost    = "bb.hermetiq.com/managed-deletion-cost"
	idleCost       = "-100"
	busyCost       = "100"
	activityPoll   = 15 * time.Second
	idleDelay      = 30 * time.Second
)

func validateScaleDownProtection(worker *bbv1.RbeWorker, policy SpecPolicy) error {
	a := worker.Spec.Autoscaling
	if a == nil || !a.ScaleDownProtection {
		return nil
	}
	switch {
	case !policy.ScaleDownProtection:
		return policyError("spec.autoscaling.scaleDownProtection requires scaleDownProtection.enabled on the operator")
	case !a.Enabled || worker.Spec.Config.Generated == nil:
		return policyError("spec.autoscaling.scaleDownProtection requires autoscaling.enabled and spec.config.generated")
	case a.Advanced != nil && a.Advanced.ScalingModifiers != nil:
		return policyError("spec.autoscaling.scaleDownProtection cannot be combined with scalingModifiers, which replace the independent replica floor")
	case a.Fallback != nil && a.Fallback.Behavior != "currentReplicas" && a.Fallback.Behavior != "currentReplicasIfHigher":
		return policyError("spec.autoscaling.scaleDownProtection requires fallback behavior currentReplicas or currentReplicasIfHigher when fallback is configured")
	}
	for _, key := range []string{corev1.PodDeletionCost, managedCost} {
		if _, set := worker.Spec.Pod.Annotations[key]; set {
			return policyError("spec.autoscaling.scaleDownProtection manages pod annotation %s", key)
		}
	}
	return nil
}

func busyPodsTrigger(worker *bbv1.RbeWorker) map[string]any {
	// Use the same backend, tenant and credentials, but never inherit
	// the queue trigger's activation threshold, name or null handling.
	prom := worker.Spec.Autoscaling.Prometheus
	prom.TriggerName = ""
	prom.ActivationThreshold = "0"
	prom.UseCachedMetrics = nil
	// Bound the age of samples even on backends without staleness markers.
	// A pool recreated under the same name must not inherit the old floor.
	query := fmt.Sprintf(`max(last_over_time(%s{pool_uid=%q}[90s]))`, busyPodsMetric, worker.UID)
	trigger := prometheusTrigger(prom, busyPodsMetric, "1", query, true)
	trigger[metadataKey].(map[string]any)["ignoreNullValues"] = "false"
	return trigger
}

// Each pool has one writer (controller-runtime serializes a key) and
// concurrent Prometheus readers. Replace snapshots instead of mutating them.
type activitySnapshot struct {
	uid       types.UID
	at        time.Time
	idleSince map[types.UID]time.Time
	protected int
}

type protectionReconciler struct {
	client.Client
	reader    client.Reader
	scheduler bqs.BuildQueueStateClient
	now       func() time.Time

	mu    sync.Mutex
	pools map[types.NamespacedName]activitySnapshot
}

var busyPodsDesc = prometheus.NewDesc(busyPodsMetric,
	"Worker pods protected from scale-down, including unknown and recently idle pods.",
	[]string{"pool_namespace", "pool", "pool_uid"}, nil)

func (r *protectionReconciler) Describe(ch chan<- *prometheus.Desc) {
	ch <- busyPodsDesc
}

func (r *protectionReconciler) Collect(ch chan<- prometheus.Metric) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, state := range r.pools {
		if r.now().Sub(state.at) <= 3*activityPoll {
			ch <- prometheus.MustNewConstMetric(busyPodsDesc, prometheus.GaugeValue, float64(state.protected), key.Namespace, key.Name, string(state.uid))
		}
	}
}

func (r *protectionReconciler) forget(key types.NamespacedName) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.pools, key)
}

// SetupScaleDownProtection runs independently of Deployment reconciliation.
// A scheduler outage must not delay config changes or other controllers.
func SetupScaleDownProtection(mgr ctrl.Manager, scheduler bqs.BuildQueueStateClient) error {
	r := &protectionReconciler{
		Client: mgr.GetClient(), reader: mgr.GetAPIReader(),
		scheduler: scheduler, now: time.Now, pools: make(map[types.NamespacedName]activitySnapshot),
	}
	if err := metrics.Registry.Register(r); err != nil {
		return err
	}
	return ctrl.NewControllerManagedBy(mgr).For(&bbv1.RbeWorker{}).
		Named("worker-scale-down-protection").
		WithOptions(controller.Options{MaxConcurrentReconciles: 4}).Complete(r)
}

func (r *protectionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	key := req.NamespacedName
	worker := &bbv1.RbeWorker{}
	if err := r.Get(ctx, key, worker); err != nil || !worker.DeletionTimestamp.IsZero() {
		r.forget(key)
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	// Wait for the main controller to validate the spec and claim all
	// resources. Its status update also wakes this controller.
	condition := meta.FindStatusCondition(worker.Status.Conditions, conditionReconciling)
	if condition == nil || condition.ObservedGeneration != worker.Generation || condition.Reason != "Reconciled" {
		r.forget(key)
		return ctrl.Result{}, nil
	}
	enabled := isAutoscalingEnabled(worker) && worker.Spec.Autoscaling.ScaleDownProtection && worker.Spec.Config.Generated != nil
	pods, desired, err := r.ownedPods(ctx, worker)
	if err != nil {
		r.forget(key)
		return ctrl.Result{}, err
	}
	if !enabled {
		r.forget(key)
		// Also clean up after a restart during opt-out.
		for _, pod := range pods {
			if err := r.setCost(ctx, pod, ""); err != nil {
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}
	activity, err := workerActivity(ctx, r.scheduler, worker, pods)
	if err != nil {
		// A failed or incomplete poll makes every pod unknown. Revoke
		// previous idle preferences and hold capacity until recovery.
		ctrl.LoggerFrom(ctx).Error(err, "Could not read worker activity")
	}
	if err := r.update(ctx, worker, pods, activity, desired); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: activityPoll}, nil
}

// Read only the pool's objects, without caching every Pod in the cluster.
// Labels narrow the list. The complete owner chain authorizes each patch.
func (r *protectionReconciler) ownedPods(ctx context.Context, worker *bbv1.RbeWorker) ([]*corev1.Pod, int, error) {
	deployment := &appsv1.Deployment{}
	if err := r.reader.Get(ctx, client.ObjectKeyFromObject(worker), deployment); err != nil {
		return nil, 0, err
	}
	if !metav1.IsControlledBy(deployment, worker) {
		return nil, 0, fmt.Errorf("deployment %s is not controlled by this RbeWorker", deployment.Name)
	}
	pods, err := deploymentPods(ctx, r.reader, worker, deployment)
	if err != nil {
		return nil, 0, err
	}
	// Unscheduled pods cannot run actions. Counting them could keep an
	// unschedulable pool alive forever.
	pods = slices.DeleteFunc(pods, func(pod *corev1.Pod) bool {
		return pod.Spec.NodeName == "" || !pod.DeletionTimestamp.IsZero() ||
			pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded
	})
	return pods, int(defaultInt32(deployment.Spec.Replicas, 1)), nil
}

func controllerMatches(obj, parent metav1.Object, version, kind string) bool {
	ref := metav1.GetControllerOf(obj)
	return ref != nil && ref.UID != "" && ref.UID == parent.GetUID() && ref.Name == parent.GetName() && ref.Kind == kind && ref.APIVersion == version
}

// Include pending and terminating pods when recording pre-eviction identities.
func deploymentPods(ctx context.Context, reader client.Reader, worker *bbv1.RbeWorker, deployment *appsv1.Deployment) ([]*corev1.Pod, error) {
	opts := []client.ListOption{client.InNamespace(worker.Namespace), client.MatchingLabels(selectorLabels(worker))}
	sets := &appsv1.ReplicaSetList{}
	if err := reader.List(ctx, sets, opts...); err != nil {
		return nil, err
	}
	owned := make(map[types.UID]string)
	for i := range sets.Items {
		if rs := &sets.Items[i]; controllerMatches(rs, deployment, appsv1.SchemeGroupVersion.String(), kindDeployment) {
			owned[rs.UID] = rs.Name
		}
	}
	list := &corev1.PodList{}
	if err := reader.List(ctx, list, opts...); err != nil {
		return nil, err
	}
	var pods []*corev1.Pod
	for i := range list.Items {
		pod := &list.Items[i]
		owner := metav1.GetControllerOf(pod)
		if owner != nil && owner.APIVersion == appsv1.SchemeGroupVersion.String() && owner.Kind == "ReplicaSet" &&
			owner.Name != "" && owned[owner.UID] == owner.Name {
			pods = append(pods, pod)
		}
	}
	return pods, nil
}

func (r *protectionReconciler) update(ctx context.Context, worker *bbv1.RbeWorker, pods []*corev1.Pod, activity map[string]*podActivity, desired int) error {
	key := client.ObjectKeyFromObject(worker)
	r.mu.Lock()
	prev := r.pools[key]
	r.mu.Unlock()
	next := activitySnapshot{uid: worker.UID, at: r.now(), idleSince: make(map[types.UID]time.Time)}
	var errs []error
	for _, pod := range pods {
		cost := busyCost
		if activity[pod.Name].idle(int(generatedConcurrency(worker))) {
			since, ok := prev.idleSince[pod.UID]
			if !ok || prev.uid != worker.UID || next.at.Sub(prev.at) > 2*activityPoll {
				since = next.at
			}
			next.idleSince[pod.UID] = since
			if next.at.Sub(since) >= idleDelay {
				cost = idleCost
			}
		}
		if err := r.setCost(ctx, pod, cost); err != nil {
			errs = append(errs, err)
			cost = busyCost
		}
		if cost == busyCost {
			next.protected++
		}
	}
	// A failed patch may have left the lowest cost on a busy pod.
	// Hold the whole pool until we can restore the preference.
	if len(errs) != 0 {
		next.protected = desired
	}
	// A rollout may temporarily run more pods than requested. Feeding
	// that surge back into the HPA would grow the pool on every rollout.
	next.protected = min(next.protected, desired)
	r.mu.Lock()
	r.pools[key] = next
	r.mu.Unlock()
	return errors.Join(errs...)
}

// The companion annotation records the last value we wrote. Never replace
// a manually assigned preference or remove one changed by another writer.
func (r *protectionReconciler) setCost(ctx context.Context, pod *corev1.Pod, cost string) error {
	current, exists := pod.Annotations[corev1.PodDeletionCost]
	marker, managed := pod.Annotations[managedCost]
	if !managed && (exists || cost == "") {
		return nil
	}
	if managed && current == marker && current == cost {
		return nil
	}
	base := pod.DeepCopy()
	if cost == "" || (managed && marker != current) {
		delete(pod.Annotations, managedCost)
		if managed && current == marker {
			delete(pod.Annotations, corev1.PodDeletionCost)
		}
	} else {
		if pod.Annotations == nil {
			pod.Annotations = make(map[string]string)
		}
		pod.Annotations[corev1.PodDeletionCost] = cost
		pod.Annotations[managedCost] = cost
	}
	patch := client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
	if err := r.Patch(ctx, pod, patch); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("patch deletion cost on pod %s: %w", pod.Name, err)
	}
	return nil
}
