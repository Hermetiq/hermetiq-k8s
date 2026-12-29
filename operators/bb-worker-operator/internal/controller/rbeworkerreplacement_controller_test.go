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
	"maps"
	"testing"
	"time"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

type replacementFixture struct {
	bqs.BuildQueueStateClient
	t                                 *testing.T
	client                            client.Client
	job                               *bbv1.RbeWorkerReplacement
	target, peer                      *corev1.Pod
	deployment                        *appsv1.Deployment
	threads                           []*bqs.WorkerState
	drains, preflights, evictions     int
	incomplete, blocked, lostResponse bool
}

func (f *replacementFixture) ListWorkers(_ context.Context, _ *bqs.ListWorkersRequest, _ ...grpc.CallOption) (*bqs.ListWorkersResponse, error) {
	total := uint32(len(f.threads))
	if f.incomplete {
		total++
	}
	return &bqs.ListWorkersResponse{Workers: f.threads, PaginationInfo: &bqs.PaginationInfo{TotalEntries: total}}, nil
}

func (f *replacementFixture) TerminateWorkers(_ context.Context, req *bqs.TerminateWorkersRequest, _ ...grpc.CallOption) (*emptypb.Empty, error) {
	if f.preflights == 0 || !maps.Equal(req.WorkerIdPattern, map[string]string{"pod": f.target.Name, "node": activityNode}) {
		f.t.Fatal("unsafe termination request")
	}
	f.drains++
	for _, thread := range f.threads {
		if thread.Id["pod"] == f.target.Name {
			thread.Drained = true
		}
	}
	return &emptypb.Empty{}, nil
}

func (f *replacementFixture) evict(ctx context.Context, c client.Client, sub string, obj, body client.Object, _ ...client.SubResourceCreateOption) error {
	e := body.(*policyv1.Eviction)
	if sub != "eviction" || obj.GetUID() != f.target.UID || e.Namespace != f.target.Namespace || e.Name != f.target.Name ||
		*e.DeleteOptions.Preconditions.UID != f.target.UID {
		f.t.Fatal("eviction not bound to target")
	}
	dryRun := len(e.DeleteOptions.DryRun) > 0
	if dryRun {
		f.preflights++
	}
	if f.blocked {
		return apierrors.NewTooManyRequests("disruption budget", 1)
	}
	if dryRun {
		return nil
	}
	f.evictions++
	if err := c.Delete(ctx, obj); err != nil {
		return err
	}
	if f.lostResponse {
		return errors.New("lost eviction response")
	}
	return nil
}

func newReplacement(t *testing.T, change func(*replacementFixture)) *replacementFixture {
	w := conflictWorker(false)
	w.Generation = 1
	w.Spec.Config.Generated.Concurrency = int32Ptr(2)
	setCondition(&w.Status, conditionReplacementAvailable, metav1.ConditionTrue, "SchedulerConfigured", "ok", w.Generation)
	d := buildDeployment(w, resolvedConfig{})
	d.UID = "deployment"
	d.Spec.Replicas = int32Ptr(2)
	d.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(w, bbv1.GroupVersion.WithKind("RbeWorker"))}
	rs := &appsv1.ReplicaSet{Name: "rs", Namespace: w.Namespace, UID: "rs-uid", Labels: selectorLabels(w)}
	rs.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(d, appsv1.SchemeGroupVersion.WithKind("Deployment"))}
	pod := func(name string) *corev1.Pod {
		p := &corev1.Pod{Name: name, Namespace: w.Namespace, UID: types.UID(name + "-uid"), Labels: selectorLabels(w),
			Spec: corev1.PodSpec{NodeName: activityNode}, Status: corev1.PodStatus{Phase: corev1.PodRunning,
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}}}
		p.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))}
		return p
	}
	f := &replacementFixture{t: t, target: pod("a"), peer: pod("b"), deployment: d,
		threads: []*bqs.WorkerState{threadState("a", "0", false), threadState("a", "1", true), threadState("b", "0", false), threadState("b", "1", true)}}
	f.job = &bbv1.RbeWorkerReplacement{
		Name: "replace-a", Namespace: w.Namespace, UID: "request", CreationTimestamp: metav1.Now(),
		Spec: bbv1.RbeWorkerReplacementSpec{WorkerName: w.Name, WorkerUID: string(w.UID), PodName: f.target.Name, PodUID: string(f.target.UID)}}
	if change != nil {
		change(f)
	}
	f.client = fake.NewClientBuilder().WithScheme(nameConflictScheme(t)).WithObjects(w, d, rs, f.target, f.peer, f.job).
		WithStatusSubresource(f.job, w).WithInterceptorFuncs(interceptor.Funcs{SubResourceCreate: f.evict}).Build()
	return f
}

// Build a new controller each iteration to exercise the restart path.
func (f *replacementFixture) step(want string, wantErr bool) {
	f.t.Helper()
	r := &RbeWorkerReplacementReconciler{Client: f.client, Reader: f.client, Scheduler: f}
	key := client.ObjectKeyFromObject(f.job)
	_, err := r.Reconcile(f.t.Context(), ctrl.Request{NamespacedName: key})
	if (err != nil) != wantErr {
		f.t.Fatalf("reconcile: %v", err)
	}
	f.job = &bbv1.RbeWorkerReplacement{}
	if err := f.client.Get(f.t.Context(), key, f.job); err != nil {
		f.t.Fatal(err)
	}
	if f.job.Status.Phase != want {
		f.t.Fatalf("want %s, got %+v", want, f.job.Status)
	}
}

func TestReplacementRecovery(t *testing.T) {
	for _, lost := range []bool{true, false} {
		f := newReplacement(t, nil)
		f.step(checking, false)
		f.step(draining, false)
		f.step(draining, false)
		f.step(draining, false) // Drained but one thread is still executing.
		f.threads[1].CurrentOperation = nil
		f.threads[2].CurrentOperation = &bqs.OperationState{}
		f.step(replacing, false) // The peer is now fully busy, but the target is already drained.
		if f.drains != 1 || f.evictions != 0 {
			t.Fatal("duplicate drain or early eviction")
		}
		f.lostResponse = lost
		phase := verifying
		if lost {
			phase = replacing
		}
		f.step(phase, lost)
		f.step(phase, false) // Existing peer must not count as the replacement.
		f.verifyReplacement(phase)
		if f.drains != 1 {
			t.Fatal("unexpected extra drain")
		}
	}
}

func (f *replacementFixture) verifyReplacement(phase string) {
	t := f.t
	t.Helper()
	next := f.peer.DeepCopy()
	next.Name = "new-pod"
	next.UID = "new-uid"
	next.ResourceVersion = ""
	if err := f.client.Create(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	f.threads = append(f.threads, threadState(next.Name, "0", true))
	f.step(phase, false)
	f.threads = append(f.threads, threadState(next.Name, "1", false))
	f.step(succeeded, false)
	f.step(succeeded, false)
	if f.job.Status.ReplacementPod != next.Name || f.evictions != 1 || f.job.Status.CompletedAt == nil {
		t.Fatalf("unexpected result %+v", f.job.Status)
	}
}

func TestReplacementThreadReconnect(t *testing.T) {
	for _, phase := range []string{checking, draining, replacing} {
		t.Run(phase, func(t *testing.T) {
			f := newReplacement(t, nil)
			f.step(checking, false)
			if phase != checking {
				f.step(draining, false)
				f.step(draining, false)
				if phase == replacing {
					f.threads[1].CurrentOperation = nil
					f.step(replacing, false)
				}
			}
			// One worker registration expired and came back accepting work.
			// A new request can also encounter this state on its first read.
			f.threads[0] = threadState("a", "0", true)
			f.threads[1].Drained = true
			before := f.drains
			if phase != draining {
				f.step(draining, false)
			}
			f.step(draining, false)
			if f.drains != before+1 || f.preflights != f.drains || !f.threads[0].Drained {
				t.Fatal("did not preflight and drain the reconnected thread")
			}
			f.step(draining, false)
			if f.evictions != 0 {
				t.Fatal("evicted a busy thread")
			}
			f.threads[0].CurrentOperation, f.threads[1].CurrentOperation = nil, nil
			f.step(replacing, false)
			f.step(verifying, false)
			f.verifyReplacement(verifying)
			if f.drains != before+1 {
				t.Fatal("drained a fully drained target again")
			}
		})
	}
}

func TestReplacementReconnectSafety(t *testing.T) {
	f := newReplacement(t, nil)
	f.step(checking, false)
	f.step(draining, false)
	f.step(draining, false)
	f.threads[0] = threadState("a", "0", false)
	f.threads[0].Id["node"] = "another-node"
	f.step(draining, false)
	f.threads[0].Id["node"] = activityNode
	f.threads[2].CurrentOperation = &bqs.OperationState{}
	f.step(draining, false)
	if f.drains != 1 || f.preflights != 1 || f.evictions != 0 {
		t.Fatal("drained with invalid identity or no spare slot")
	}
	f.threads[2].CurrentOperation = nil
	f.blocked = true
	f.step(failed, false)
	if f.drains != 1 || f.preflights != 2 || f.evictions != 0 {
		t.Fatal("ignored a changed disruption budget")
	}
}

func (f *replacementFixture) setOneReplica() {
	f.t.Helper()
	ctx := f.t.Context()
	d := &appsv1.Deployment{}
	if err := f.client.Get(ctx, client.ObjectKeyFromObject(f.deployment), d); err != nil {
		f.t.Fatal(err)
	}
	d.Spec.Replicas = int32Ptr(1)
	if err := f.client.Update(ctx, d); err != nil {
		f.t.Fatal(err)
	}
}

func (f *replacementFixture) scaleDown() {
	f.t.Helper()
	f.setOneReplica()
	if err := f.client.Delete(f.t.Context(), f.peer); err != nil {
		f.t.Fatal(err)
	}
	f.threads = f.threads[:2]
}

func TestReplacementCapacityBeforeDrain(t *testing.T) {
	for name, change := range map[string]func(*replacementFixture){
		"scale down": (*replacementFixture).setOneReplica, // Peer still present during scale-down.
		"busy peer":  func(f *replacementFixture) { f.threads[2].CurrentOperation = &bqs.OperationState{} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newReplacement(t, nil)
			f.step(checking, false)
			f.step(draining, false)
			change(f) // Capacity changed between preparation and the scheduler RPC.
			f.step(draining, false)
			if f.preflights+f.drains+f.evictions != 0 {
				t.Fatal("started a drain without spare capacity")
			}
		})
	}
}

func TestReplacementScaleDownDuringDrain(t *testing.T) {
	f := newReplacement(t, nil)
	f.step(checking, false)
	f.step(draining, false)
	f.step(draining, false)
	f.scaleDown()
	f.step(draining, false) // Still running an action on the last replica.
	f.threads[1].CurrentOperation = nil
	f.step(replacing, false)
	f.step(verifying, false)
	if f.drains != 1 || f.evictions != 1 {
		t.Fatal("did not finish evicting the drained singleton")
	}
}

func TestReplacementResumeBusyDrain(t *testing.T) {
	f := newReplacement(t, func(f *replacementFixture) {
		f.threads[0].Drained, f.threads[1].Drained = true, true
		f.deployment.Spec.Replicas = int32Ptr(1)
	})
	f.step(checking, false)
	f.step(draining, false)
	f.step(draining, false)
	f.threads[1].CurrentOperation = nil
	f.step(replacing, false)
	f.step(verifying, false)
	if f.drains != 0 || f.evictions != 1 {
		t.Fatal("expected only an eviction after the active thread finished")
	}
}

func TestReplacementRetryAfterBlockedEviction(t *testing.T) {
	f := newReplacement(t, nil)
	f.step(checking, false)
	f.step(draining, false)
	f.step(draining, false)
	f.threads[1].CurrentOperation = nil
	f.step(replacing, false)
	f.blocked = true
	f.step(replacing, true)
	if f.evictions != 0 {
		t.Fatal("ignored the disruption budget after draining")
	}
	f.job.CreationTimestamp = metav1.NewTime(time.Now().Add(-replacementLimit))
	if err := f.client.Update(t.Context(), f.job); err != nil {
		t.Fatal(err)
	}
	f.step(failed, false)

	f.scaleDown()
	f.job = &bbv1.RbeWorkerReplacement{
		Name: "retry", Namespace: f.job.Namespace, UID: "retry-uid", CreationTimestamp: metav1.Now(), Spec: f.job.Spec}
	if err := f.client.Create(t.Context(), f.job); err != nil {
		t.Fatal(err)
	}
	f.step(checking, false)
	f.step(draining, false)
	f.step(replacing, false)
	f.step(replacing, true) // The retry must still respect the budget.
	f.blocked = false
	f.step(verifying, false)
	if f.drains != 1 || f.preflights != 1 || f.evictions != 1 {
		t.Fatal("retry should only resume eviction")
	}
}

func TestReplacementSafety(t *testing.T) {
	t.Run("disruption budget", func(t *testing.T) {
		f := newReplacement(t, func(f *replacementFixture) { f.blocked = true })
		f.step(checking, false)
		f.step(draining, false)
		f.step(failed, false)
		if f.drains+f.evictions != 0 || f.preflights != 1 {
			t.Fatal("did not respect the disruption budget")
		}
	})
	for name, change := range map[string]func(*replacementFixture){
		"singleton":               func(f *replacementFixture) { f.deployment.Spec.Replicas = int32Ptr(1) },
		"wrong worker":            func(f *replacementFixture) { f.job.Spec.WorkerUID = "recreated" },
		"spoofed controller":      func(f *replacementFixture) { f.target.OwnerReferences[0].Kind = "Job" },
		"foreign pod":             func(f *replacementFixture) { f.target.OwnerReferences[0].UID = "foreign" },
		"wrong uid":               func(f *replacementFixture) { f.job.Spec.PodUID = "recreated" },
		"scheduler node mismatch": func(f *replacementFixture) { f.threads[1].Id["node"] = "elsewhere" },
		"duplicate thread":        func(f *replacementFixture) { f.threads[1].Id["thread"] = "00" },
		"busy peer":               func(f *replacementFixture) { f.threads[2].CurrentOperation = &bqs.OperationState{} },
		"unready peer":            func(f *replacementFixture) { f.peer.Status.Conditions = nil },
		"missing thread":          func(f *replacementFixture) { f.threads = f.threads[1:] },
		"partially drained singleton": func(f *replacementFixture) {
			f.threads[0].Drained = true
			f.deployment.Spec.Replicas = int32Ptr(1)
		},
		"partially drained with busy peer": func(f *replacementFixture) {
			f.threads[0].Drained = true
			f.threads[2].CurrentOperation = &bqs.OperationState{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newReplacement(t, change)
			f.step(checking, false)
			f.step(failed, false)
			if f.drains+f.evictions != 0 {
				t.Fatal("mutated unsafe target")
			}
		})
	}
}

func TestReplacementConcurrencyAndExpiry(t *testing.T) {
	f := newReplacement(t, nil)
	second := f.job.DeepCopy()
	second.ResourceVersion = ""
	second.Name, second.UID = "another-request", "other-uid"
	if err := f.client.Create(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	f.step(checking, false)
	active := f.job
	f.job = second
	f.step(failed, false)
	f.job = active
	f.incomplete = true
	f.step(failed, false)
	if f.drains+f.evictions != 0 {
		t.Fatal("mutated on incomplete inventory")
	}
	f = newReplacement(t, func(f *replacementFixture) {
		f.job.CreationTimestamp = metav1.NewTime(time.Now().Add(-3 * time.Minute))
	})
	f.step(failed, false)
	expired := metav1.NewTime(time.Now().Add(-25 * time.Hour))
	f.job.Status.CompletedAt = &expired
	if err := f.client.Status().Update(t.Context(), f.job); err != nil {
		t.Fatal(err)
	}
	r := &RbeWorkerReplacementReconciler{Client: f.client, Reader: f.client, Scheduler: f}
	key := client.ObjectKeyFromObject(f.job)
	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: key}); err != nil {
		t.Fatal(err)
	}
	if err := f.client.Get(t.Context(), key, f.job); !apierrors.IsNotFound(err) {
		t.Fatal("expired request not cleaned up")
	}
}

func TestReplacementCapability(t *testing.T) {
	w := conflictWorker(false)
	w.Generation = 3
	setCondition(&w.Status, conditionReconciling, metav1.ConditionFalse, "Reconciled", "ok", w.Generation)
	c := fake.NewClientBuilder().WithScheme(nameConflictScheme(t)).WithObjects(w).WithStatusSubresource(w).Build()
	r := &RbeWorkerReconciler{Client: c}
	for _, configured := range []bool{false, true, true, false} {
		if err := c.Get(t.Context(), client.ObjectKeyFromObject(w), w); err != nil {
			t.Fatal(err)
		}
		r.WorkerReplacement = configured
		if err := r.patchStatus(t.Context(), w, seedStatus(w)); err != nil {
			t.Fatal(err)
		}
		if meta.IsStatusConditionTrue(w.Status.Conditions, conditionReplacementAvailable) != configured {
			t.Fatalf("capability did not follow scheduler configuration: %+v", w.Status)
		}
	}
}

var _ = Describe("Replacement API", func() {
	It("protects the target and status and preserves a pod on eviction preflight", func() {
		pod := &corev1.Pod{Namespace: "default", GenerateName: "eviction-test-", Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "worker", Image: "example.invalid/worker"}}}}
		Expect(k8sClient.Create(ctx, pod)).To(Succeed())
		job := &bbv1.RbeWorkerReplacement{Namespace: pod.Namespace, GenerateName: "request-",
			Spec:   bbv1.RbeWorkerReplacementSpec{WorkerName: "sample-pool", WorkerUID: "pool", PodName: pod.Name, PodUID: string(pod.UID)},
			Status: bbv1.RbeWorkerReplacementStatus{Phase: replacing}}
		Expect(k8sClient.Create(ctx, job)).To(Succeed())
		Expect(job.Status.Phase).To(BeEmpty())
		job.Spec.PodName = "another"
		Expect(apierrors.IsInvalid(k8sClient.Update(ctx, job))).To(BeTrue())
		r := &RbeWorkerReplacementReconciler{Client: k8sClient}
		Expect(r.evict(ctx, pod, true)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod)).To(Succeed())
		Expect(pod.DeletionTimestamp).To(BeNil())
		Expect(r.evict(ctx, pod, false)).To(Succeed())
	})
})
