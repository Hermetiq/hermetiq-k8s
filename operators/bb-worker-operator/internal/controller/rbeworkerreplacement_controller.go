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
	"errors"
	"slices"
	"time"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	conditionReplacementAvailable = "WorkerReplacementAvailable"
	checking                      = "checking"
	draining                      = "draining"
	replacing                     = "replacing"
	verifying                     = "verifying"
	succeeded                     = "succeeded"
	failed                        = "failed"
	replacementPoll               = 5 * time.Second
	replacementLimit              = 45 * time.Minute
	replacementRetention          = 24 * time.Hour
)

// RbeWorkerReplacementReconciler uses uncached reads for every decision.
// Only the configured operator endpoint can receive scheduler RPCs.
type RbeWorkerReplacementReconciler struct {
	client.Client
	Reader    client.Reader
	Scheduler bqs.BuildQueueStateClient
}

// +kubebuilder:rbac:groups=bb.hermetiq.com,resources=rbeworkerreplacements,verbs=get;list;watch;delete
// +kubebuilder:rbac:groups=bb.hermetiq.com,resources=rbeworkerreplacements/status,verbs=get;update;patch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list
// +kubebuilder:rbac:groups="",resources=pods/eviction,verbs=create
// +kubebuilder:rbac:groups=apps,resources=replicasets,verbs=list

// Reconcile persists intent before either external side effect. A new leader
// rechecks scheduler state and the old pod UID before resuming a request.
func (r *RbeWorkerReplacementReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	job := &bbv1.RbeWorkerReplacement{}
	if err := r.Reader.Get(ctx, req.NamespacedName, job); err != nil || !job.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if done := job.Status.CompletedAt; done != nil {
		if left := time.Until(done.Add(replacementRetention)); left > 0 {
			return ctrl.Result{RequeueAfter: left}, nil
		}
		return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, job, client.Preconditions{UID: &job.UID}))
	}
	age := time.Since(job.CreationTimestamp.Time)
	if age >= replacementLimit {
		return r.record(ctx, job, failed, "Replacement timed out. Check the pod, scheduler and disruption budget before retrying.")
	}
	if job.Status.Phase == "" {
		return r.claim(ctx, job, age)
	}
	return r.advance(ctx, job)
}

// The leader processes one key at a time. Claim a namespace with a
// resource-versioned status write. Reject concurrent requests instead of
// silently queuing another disruption for later.
func (r *RbeWorkerReplacementReconciler) claim(ctx context.Context, job *bbv1.RbeWorkerReplacement, age time.Duration) (ctrl.Result, error) {
	spec := job.Spec
	if age > 2*time.Minute || len(validation.IsDNS1123Subdomain(spec.WorkerName)) != 0 ||
		len(validation.IsDNS1123Subdomain(spec.PodName)) != 0 || spec.PodUID == "" || spec.WorkerUID == "" {
		return r.record(ctx, job, failed, "The request is stale or has an invalid worker or pod identity.")
	}
	var list bbv1.RbeWorkerReplacementList
	if err := r.Reader.List(ctx, &list, client.InNamespace(job.Namespace)); err != nil {
		return ctrl.Result{}, err
	}
	for i := range list.Items {
		other := &list.Items[i]
		if other.UID != job.UID && other.Status.Phase != "" && other.Status.CompletedAt == nil {
			return r.record(ctx, job, failed, "Another worker replacement is in progress in this namespace.")
		}
	}
	return r.record(ctx, job, checking, "Checking the worker, spare capacity and disruption budget.")
}

func (r *RbeWorkerReplacementReconciler) record(ctx context.Context, job *bbv1.RbeWorkerReplacement, phase, message string) (ctrl.Result, error) {
	job.Status.Phase, job.Status.Message = phase, message
	delay := time.Millisecond
	if phase == succeeded || phase == failed {
		now := metav1.Now()
		job.Status.CompletedAt = &now
		job.Status.PreviousPodUIDs = nil
		delay = replacementRetention
	}
	if err := r.Status().Update(ctx, job); err != nil {
		return ctrl.Result{}, err
	}
	ctrl.LoggerFrom(ctx).Info("Worker replacement status", "phase", phase, "pod", job.Spec.PodName, "uid", job.Spec.PodUID)
	return ctrl.Result{RequeueAfter: delay}, nil
}

type replacementPool struct {
	worker     *bbv1.RbeWorker
	deployment *appsv1.Deployment
	pods       []*corev1.Pod
	target     *corev1.Pod
	threads    map[string][]*bqs.WorkerState
}

var errChangedPool = errors.New("the worker pool changed or is not reconciled")

func (r *RbeWorkerReplacementReconciler) pool(ctx context.Context, job *bbv1.RbeWorkerReplacement) (*replacementPool, error) {
	key := client.ObjectKey{Namespace: job.Namespace, Name: job.Spec.WorkerName}
	w := &bbv1.RbeWorker{}
	if err := r.Reader.Get(ctx, key, w); err != nil {
		return nil, err
	}
	cond := meta.FindStatusCondition(w.Status.Conditions, conditionReplacementAvailable)
	if string(w.UID) != job.Spec.WorkerUID || !w.DeletionTimestamp.IsZero() || w.Spec.Config.Generated == nil ||
		cond == nil || cond.Status != metav1.ConditionTrue || cond.ObservedGeneration != w.Generation {
		return nil, errChangedPool
	}
	d := &appsv1.Deployment{}
	if err := r.Reader.Get(ctx, key, d); err != nil {
		return nil, err
	}
	if !controllerMatches(d, w, bbv1.GroupVersion.String(), "RbeWorker") || !d.DeletionTimestamp.IsZero() || d.UID == "" ||
		(job.Status.Phase != checking && (string(d.UID) != job.Status.DeploymentUID || w.Generation != job.Status.WorkerGeneration)) {
		return nil, errChangedPool
	}
	pods, err := deploymentPods(ctx, r.Reader, w, d)
	if err != nil {
		return nil, err
	}
	pool := &replacementPool{worker: w, deployment: d, pods: pods}
	for _, pod := range pods {
		if pod.Name == job.Spec.PodName && string(pod.UID) == job.Spec.PodUID {
			pool.target = pod
		}
	}
	return pool, nil
}

func (r *RbeWorkerReplacementReconciler) advance(ctx context.Context, job *bbv1.RbeWorkerReplacement) (ctrl.Result, error) {
	pool, err := r.pool(ctx, job)
	if errors.Is(err, errChangedPool) || apierrors.IsNotFound(err) {
		return r.record(ctx, job, failed, "The pool changed or is unavailable. Check for a drained pod before retrying.")
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if job.Status.Phase == verifying || job.Status.Phase == replacing && (pool.target == nil || !pool.target.DeletionTimestamp.IsZero()) {
		return r.verify(ctx, job, pool)
	}
	pod := pool.target
	if !readyWorkerPod(pod) || (job.Status.NodeName != "" && job.Status.NodeName != pod.Spec.NodeName) {
		return r.record(ctx, job, failed, "Check that the original pod is Ready on the expected node.")
	}
	if err := pool.observe(ctx, r.Scheduler); err != nil {
		if job.Status.Phase == checking {
			ctrl.LoggerFrom(ctx).Error(err, "Cannot verify scheduler registrations")
			return r.record(ctx, job, failed, "Could not read a complete scheduler queue. Check connectivity and the 1,024-thread limit.")
		}
		return ctrl.Result{}, err
	}
	if job.Status.Phase == checking {
		return r.prepare(ctx, job, pool)
	}
	return r.drainOrEvict(ctx, job, pool)
}

func (r *RbeWorkerReplacementReconciler) prepare(ctx context.Context, job *bbv1.RbeWorkerReplacement, pool *replacementPool) (ctrl.Result, error) {
	threads := pool.registeredThreads(pool.target)
	if threads == nil {
		return r.record(ctx, job, failed, "Check that all threads of the selected pod are registered on the expected node.")
	}
	// A fully drained pod no longer serves work. A partially drained pod still
	// has capacity to lose, even on a retry after a previous request timed out.
	if needsDrain(threads) && !pool.canStartDrain() {
		return r.record(ctx, job, failed, "Starting a drain requires two desired replicas and a free scheduler slot on another Ready pod.")
	}
	job.Status.WorkerGeneration = pool.worker.Generation
	job.Status.DeploymentUID = string(pool.deployment.UID)
	job.Status.NodeName = pool.target.Spec.NodeName
	return r.record(ctx, job, draining, "Waiting for assigned actions to finish.")
}

func (r *RbeWorkerReplacementReconciler) drainOrEvict(ctx context.Context, job *bbv1.RbeWorkerReplacement, pool *replacementPool) (ctrl.Result, error) {
	wait := ctrl.Result{RequeueAfter: replacementPoll}
	pod := pool.target
	threads := pool.registeredThreads(pod)
	if threads == nil {
		return wait, nil
	}
	if job.Status.Phase != draining && job.Status.Phase != replacing {
		return r.record(ctx, job, failed, "Unknown replacement phase.")
	}
	if needsDrain(threads) {
		// A thread may expire and register again, even after the eviction
		// snapshot. Return to draining so we take a fresh snapshot afterwards.
		if job.Status.Phase == replacing {
			job.Status.PreviousPodUIDs = nil
			return r.record(ctx, job, draining, "A worker thread reconnected. Rechecking capacity before draining it.")
		}
		if !pool.canStartDrain() {
			return wait, nil
		}
		// A scheduler may mark the threads drained before the RPC returns.
		// Poll again on timeout, including after a leader change.
		if err := r.evict(ctx, pod, true); err != nil {
			return r.record(ctx, job, failed, "Eviction preflight failed. Check operator permissions and the disruption budget.")
		}
		call, cancel := context.WithTimeout(ctx, replacementPoll)
		defer cancel()
		_, err := r.Scheduler.TerminateWorkers(call, &bqs.TerminateWorkersRequest{
			WorkerIdPattern: map[string]string{"pod": pod.Name, "node": pod.Spec.NodeName},
		})
		if err != nil && call.Err() == nil {
			return ctrl.Result{}, err
		}
		return wait, nil
	}
	if slices.ContainsFunc(threads, func(t *bqs.WorkerState) bool {
		return t.CurrentOperation != nil
	}) {
		return wait, nil
	}
	if job.Status.Phase == draining {
		job.Status.PreviousPodUIDs = make([]string, 0, len(pool.pods))
		for _, existing := range pool.pods {
			job.Status.PreviousPodUIDs = append(job.Status.PreviousPodUIDs, string(existing.UID))
		}
		return r.record(ctx, job, replacing, "Confirming all threads are drained and idle before eviction.")
	}
	// A budget may have changed during the drain. Never force deletion.
	if err := r.evict(ctx, pod, false); err != nil {
		return ctrl.Result{}, err
	}
	return r.record(ctx, job, verifying, "Waiting for a new Ready worker to register.")
}

func (r *RbeWorkerReplacementReconciler) evict(ctx context.Context, pod *corev1.Pod, dryRun bool) error {
	opts := &metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &pod.UID}}
	if dryRun {
		opts.DryRun = []string{metav1.DryRunAll}
	}
	eviction := &policyv1.Eviction{Name: pod.Name, Namespace: pod.Namespace, DeleteOptions: opts}
	return r.SubResource("eviction").Create(ctx, pod, eviction)
}

func (r *RbeWorkerReplacementReconciler) verify(ctx context.Context, job *bbv1.RbeWorkerReplacement, pool *replacementPool) (ctrl.Result, error) {
	// The old pod can disappear from label or owner selections before deletion.
	var old corev1.Pod
	err := r.Reader.Get(ctx, client.ObjectKey{Namespace: job.Namespace, Name: job.Spec.PodName}, &old)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	if err == nil && string(old.UID) == job.Spec.PodUID {
		return ctrl.Result{RequeueAfter: replacementPoll}, nil
	}
	if err := pool.observe(ctx, r.Scheduler); err != nil {
		return ctrl.Result{}, err
	}
	for _, pod := range pool.pods {
		if readyWorkerPod(pod) && pod.Name != job.Spec.PodName && !slices.Contains(job.Status.PreviousPodUIDs, string(pod.UID)) && pool.serving(pod) {
			job.Status.ReplacementPod = pod.Name
			return r.record(ctx, job, succeeded, "The replacement is Ready and registered with the scheduler.")
		}
	}
	return ctrl.Result{RequeueAfter: replacementPoll}, nil
}

func readyWorkerPod(pod *corev1.Pod) bool {
	if pod == nil || pod.UID == "" || pod.Spec.NodeName == "" || !pod.DeletionTimestamp.IsZero() || pod.Status.Phase != corev1.PodRunning {
		return false
	}
	return slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool {
		return c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue
	})
}

// Read a single complete page. Paging a changing queue could miss a busy thread.
func (p *replacementPool) observe(ctx context.Context, scheduler bqs.BuildQueueStateClient) error {
	call, cancel := context.WithTimeout(ctx, replacementPoll)
	defer cancel()
	const limit = 1024
	page, err := scheduler.ListWorkers(call, queueWorkersRequest(p.worker, limit))
	if err != nil {
		return err
	}
	info := page.GetPaginationInfo()
	if info == nil || info.StartIndex != 0 || info.TotalEntries > limit || int(info.TotalEntries) != len(page.Workers) {
		return errors.New("incomplete scheduler worker list")
	}
	p.threads = make(map[string][]*bqs.WorkerState)
	for _, thread := range page.Workers {
		name := thread.GetId()["pod"]
		if name == "" || thread.Id["node"] == "" {
			return errors.New("missing scheduler worker identity")
		}
		p.threads[name] = append(p.threads[name], thread)
	}
	return nil
}

// Validate identity independently of drain state. One thread may reconnect
// while the others are still drained. Never act on an incomplete registration.
func (p *replacementPool) registeredThreads(pod *corev1.Pod) []*bqs.WorkerState {
	count := int(generatedConcurrency(p.worker))
	threads := p.threads[pod.Name]
	if count <= 0 || len(threads) != count {
		return nil
	}
	seen := make(map[int]bool, count)
	for _, thread := range threads {
		index, ok := workerThreadIndex(thread.Id, count)
		if !ok || seen[index] || thread.Id["node"] != pod.Spec.NodeName {
			return nil
		}
		seen[index] = true
	}
	return threads
}

func needsDrain(threads []*bqs.WorkerState) bool {
	return slices.ContainsFunc(threads, func(t *bqs.WorkerState) bool { return !t.Drained })
}

// Neither a spare nor a replacement may have any drained threads.
func (p *replacementPool) serving(pod *corev1.Pod) bool {
	threads := p.registeredThreads(pod)
	return threads != nil && !slices.ContainsFunc(threads, (*bqs.WorkerState).GetDrained)
}

func (p *replacementPool) canStartDrain() bool {
	if defaultInt32(p.deployment.Spec.Replicas, 1) < 2 {
		return false
	}
	for _, peer := range p.pods {
		if peer.UID == p.target.UID || !readyWorkerPod(peer) || !p.serving(peer) {
			continue
		}
		for _, thread := range p.threads[peer.Name] {
			// Disconnected threads may also have no current operation.
			if thread.CurrentOperation == nil && thread.Timeout == nil {
				return true
			}
		}
	}
	return false
}

func (r *RbeWorkerReplacementReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).For(&bbv1.RbeWorkerReplacement{}).
		WithOptions(controller.Options{MaxConcurrentReconciles: 1}).Complete(r)
}
