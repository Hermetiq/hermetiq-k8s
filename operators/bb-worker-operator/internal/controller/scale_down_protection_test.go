package controller

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	bqs "github.com/buildbarn/bb-remote-execution/pkg/proto/buildqueuestate"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

func TestScaleDownProtectionValidation(t *testing.T) {
	policy := SpecPolicy{ScaleDownProtection: true}
	w := conflictWorker(true)
	w.Spec.Autoscaling.ScaleDownProtection = true
	if err := validateRbeWorkerSpec(w, SpecPolicy{}); err == nil {
		t.Fatal("pool opted in without operator support")
	}
	if err := validateRbeWorkerSpec(w, policy); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		set  func(*bbv1.RbeWorker)
	}{
		{"disabled autoscaling", func(w *bbv1.RbeWorker) { w.Spec.Autoscaling.Enabled = false }},
		{"files", func(w *bbv1.RbeWorker) { w.Spec.Config.Generated = nil }},
		{"composite metric", func(w *bbv1.RbeWorker) {
			w.Spec.Autoscaling.Advanced = &bbv1.KEDAAdvancedSpec{ScalingModifiers: &bbv1.KEDAScalingModifiersSpec{}}
		}},
		{"static fallback", func(w *bbv1.RbeWorker) { w.Spec.Autoscaling.Fallback = &bbv1.KEDAFallbackSpec{Replicas: 1} }},
		{"template cost", func(w *bbv1.RbeWorker) { w.Spec.Pod.Annotations = map[string]string{corev1.PodDeletionCost: "7"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := w.DeepCopy()
			tc.set(worker)
			if err := validateAutoscalingSpec(worker, policy); err == nil || !strings.Contains(err.Error(), "scaleDownProtection") {
				t.Fatalf("expected protection validation error, got %v", err)
			}
		})
	}
}

func TestBusyPodsTrigger(t *testing.T) {
	w := conflictWorker(true)
	a := w.Spec.Autoscaling
	a.Prometheus.ExtraMetadata = map[string]string{"ignoreNullValues": trueString, "customHeaders": "X-Tenant=builds", "activationThreshold": "8"}
	a.Prometheus.TriggerName = "queue"
	a.Prometheus.ActivationThreshold = "10"
	a.Prometheus.AuthenticationRef = &bbv1.KEDAAuthenticationRef{Name: "auth"}
	a.AdditionalTriggers = []bbv1.KEDATriggerSpec{{Type: "memory", Metadata: map[string]string{valueKey: "75"}}}
	before, err := scaledObjectSpec(w)
	if err != nil {
		t.Fatal(err)
	}
	a.ScaleDownProtection = true
	after, err := scaledObjectSpec(w)
	if err != nil {
		t.Fatal(err)
	}
	triggers := after["triggers"].([]any)
	if len(triggers) != 3 || !reflect.DeepEqual(before["triggers"], triggers[:2]) {
		t.Fatalf("other triggers changed: %v", triggers)
	}
	floor := triggers[2].(map[string]any)
	m := floor[metadataKey].(map[string]any)
	if floor["metricType"] != "AverageValue" || floor[nameKey] != nil || m["threshold"] != "1" ||
		m["ignoreNullValues"] != "false" || m["activationThreshold"] != "0" ||
		m["serverAddress"] != a.Prometheus.ServerAddress || m["customHeaders"] != "X-Tenant=builds" ||
		floor["authenticationRef"].(map[string]any)[nameKey] != "auth" ||
		m["query"] != `max(last_over_time(bb_worker_operator_busy_pods{pool_uid="rbeworker-uid"}[90s]))` {
		t.Fatalf("incorrect floor trigger: %#v", floor)
	}
}

type schedulerStub struct {
	bqs.BuildQueueStateClient
	list func(*bqs.ListWorkersRequest) (*bqs.ListWorkersResponse, error)
}

func (s *schedulerStub) ListWorkers(_ context.Context, req *bqs.ListWorkersRequest, _ ...grpc.CallOption) (*bqs.ListWorkersResponse, error) {
	return s.list(req)
}

const activityNode = "node-a"

func threadState(pod, thread string, busy bool) *bqs.WorkerState {
	state := &bqs.WorkerState{Id: map[string]string{"pod": pod, "node": activityNode}}
	if thread != "" {
		state.Id["thread"] = thread
	}
	if busy {
		state.CurrentOperation = &bqs.OperationState{}
	}
	return state
}

func TestWorkerActivityAcrossPages(t *testing.T) {
	w := conflictWorker(true)
	w.Spec.Config.Generated.SizeClass = int32Ptr(7)
	w.Spec.Config.Generated.InstanceNamePrefix = "tenant"
	w.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: "z", Value: "1"}, {Name: "a", Value: "2"}}
	pods := []*corev1.Pod{{Name: "a", Spec: corev1.PodSpec{NodeName: activityNode}}, {Name: "b", Spec: corev1.PodSpec{NodeName: activityNode}}}
	scheduler := &schedulerStub{list: func(req *bqs.ListWorkersRequest) (*bqs.ListWorkersResponse, error) {
		queue := req.Filter.GetAll()
		if queue.SizeClass != 7 || queue.PlatformQueueName.InstanceNamePrefix != "tenant" || queue.PlatformQueueName.Platform.Properties[0].Name != "a" {
			t.Fatalf("wrong worker queue %v", queue)
		}
		if req.StartAfter == nil {
			return &bqs.ListWorkersResponse{PaginationInfo: &bqs.PaginationInfo{TotalEntries: 5},
				Workers: []*bqs.WorkerState{threadState("a", "00", false), threadState("a", "01", false), threadState("b", "00", false)}}, nil
		}
		if req.StartAfter.WorkerId["pod"] != "b" || req.StartAfter.WorkerId["thread"] != "00" {
			t.Fatalf("wrong cursor: %v", req.StartAfter)
		}
		return &bqs.ListWorkersResponse{PaginationInfo: &bqs.PaginationInfo{StartIndex: 3, TotalEntries: 5},
			Workers: []*bqs.WorkerState{threadState("b", "01", true), threadState("unrelated", "", true)}}, nil
	}}
	got, err := workerActivity(t.Context(), scheduler, w, pods)
	if err != nil || len(got) != 2 || !got["a"].idle(2) || got["b"].idle(2) {
		t.Fatalf("worker activity: %v, %v", got, err)
	}
	original := scheduler.list
	scheduler.list = func(req *bqs.ListWorkersRequest) (*bqs.ListWorkersResponse, error) {
		if req.StartAfter != nil {
			return nil, errors.New("interrupted page")
		}
		return original(req)
	}
	if got, err := workerActivity(t.Context(), scheduler, w, pods); err == nil || got != nil {
		t.Fatal("partial scheduler result used for scale-down")
	}
}

func TestOnlyCompleteIdleWorkerIDsQualify(t *testing.T) {
	for _, tc := range []struct {
		name        string
		concurrency int
		ids         []string
		want        bool
	}{
		{"missing worker", 1, nil, false},
		{"single thread", 1, []string{""}, true},
		{"missing thread", 2, []string{"0"}, false},
		{"duplicate", 2, []string{"0", "0"}, false},
		{"bad ID", 2, []string{"0", "n/a"}, false},
		{"out of range", 2, []string{"0", "2"}, false},
		{"wrong node", 1, []string{""}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &podActivity{node: activityNode, threads: map[int]bool{}}
			if tc.name == "wrong node" {
				a.node = "node-b"
			}
			for _, id := range tc.ids {
				a.observe(threadState("p", id, false), tc.concurrency)
			}
			if a.idle(tc.concurrency) != tc.want {
				t.Fatalf("unexpected idle classification: %+v", a)
			}
		})
	}
}

func TestProtectionLifecycle(t *testing.T) {
	ctx := t.Context()
	w := conflictWorker(true)
	w.Spec.Autoscaling.ScaleDownProtection = true
	setCondition(&w.Status, conditionReconciling, metav1.ConditionFalse, "Reconciled", "ok", w.Generation)
	deploy := buildDeployment(w, resolvedConfig{})
	deploy.UID = "deployment"
	deploy.Spec.Replicas = int32Ptr(3)
	deploy.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(w, bbv1.GroupVersion.WithKind("RbeWorker"))}
	rs := &appsv1.ReplicaSet{Name: "rs", Namespace: w.Namespace, UID: "replicaset", Labels: selectorLabels(w)}
	rs.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(deploy, appsv1.SchemeGroupVersion.WithKind("Deployment"))}
	pod := func(name string) *corev1.Pod {
		p := &corev1.Pod{Name: name, Namespace: w.Namespace, UID: types.UID(name), Labels: selectorLabels(w),
			Spec: corev1.PodSpec{NodeName: activityNode}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}
		p.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))}
		return p
	}
	foreign, terminating, failed := pod("foreign"), pod("terminating"), pod("failed")
	foreign.OwnerReferences[0].UID = "foreign-replicaset"
	deleted := metav1.Now()
	terminating.DeletionTimestamp = &deleted
	terminating.Finalizers = []string{"test.example.com/hold"}
	failed.Status.Phase = corev1.PodFailed
	pending := pod("pending")
	pending.Status.Phase = corev1.PodPending
	pending.Spec.NodeName = ""
	c := fake.NewClientBuilder().WithScheme(nameConflictScheme(t)).
		WithObjects(w, deploy, rs, pod("a"), pod("b"), pod("unknown"), foreign, terminating, failed, pending).Build()
	now := time.Now()
	busy, unavailable := true, false
	scheduler := &schedulerStub{list: func(_ *bqs.ListWorkersRequest) (*bqs.ListWorkersResponse, error) {
		if unavailable {
			return nil, errors.New("scheduler unavailable")
		}
		return &bqs.ListWorkersResponse{PaginationInfo: &bqs.PaginationInfo{TotalEntries: 4},
			Workers: []*bqs.WorkerState{threadState("a", "0", false), threadState("a", "1", busy), threadState("b", "0", false), threadState("b", "1", false)}}, nil
	}}
	r := &protectionReconciler{Client: c, reader: c, now: func() time.Time { return now }, scheduler: scheduler, pools: make(map[types.NamespacedName]activitySnapshot)}
	registry := prometheus.NewPedanticRegistry()
	registry.MustRegister(r)
	checkFloor := func(want int) {
		t.Helper()
		got, err := registry.Gather()
		if err != nil {
			t.Fatal(err)
		}
		if want < 0 && len(got) == 0 {
			return
		}
		if len(got) != 1 || got[0].GetName() != busyPodsMetric || len(got[0].Metric) != 1 || got[0].Metric[0].Gauge.GetValue() != float64(want) {
			t.Fatalf("want floor %d (-1 means missing), got %v", want, got)
		}
	}
	read := func(name string) *corev1.Pod {
		t.Helper()
		p := &corev1.Pod{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: w.Namespace, Name: name}, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	poll := func(wantFloor int, wantA, wantB string) {
		t.Helper()
		_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(w)})
		if err != nil {
			t.Fatal(err)
		}
		checkFloor(wantFloor)
		for name, want := range map[string]string{"a": wantA, "b": wantB, "foreign": "", "terminating": "", "failed": "", "pending": ""} {
			if got := read(name).Annotations[corev1.PodDeletionCost]; got != want {
				t.Fatalf("pod %s cost %q, want %q", name, got, want)
			}
		}
		now = now.Add(activityPoll)
	}
	poll(3, busyCost, busyCost)
	poll(3, busyCost, busyCost)
	poll(2, busyCost, idleCost)
	rv := read("b").ResourceVersion
	poll(2, busyCost, idleCost)
	if rv != read("b").ResourceVersion {
		t.Fatal("unchanged idle pod patched again")
	}
	busy = false
	poll(2, busyCost, idleCost)
	poll(2, busyCost, idleCost)
	poll(1, idleCost, idleCost)
	busy = true
	poll(2, busyCost, idleCost)
	unavailable = true
	poll(3, busyCost, busyCost)
	deploy.Spec.Replicas = int32Ptr(2)
	if err := c.Update(ctx, deploy); err != nil {
		t.Fatal(err)
	}
	poll(2, busyCost, busyCost) // A surge pod cannot raise the target.
	now = now.Add(time.Minute)
	checkFloor(-1)
	manual := read("b")
	manual.Annotations[corev1.PodDeletionCost] = "77"
	if err := c.Update(ctx, manual); err != nil {
		t.Fatal(err)
	}
	w.Spec.Autoscaling.ScaleDownProtection = false
	if err := c.Update(ctx, w); err != nil {
		t.Fatal(err)
	}
	poll(-1, "", "77")
	if _, managed := read("b").Annotations[managedCost]; managed {
		t.Fatal("marker left on manually edited pod")
	}
}

func TestNoWorkersIsAnExplicitZero(t *testing.T) {
	w := conflictWorker(true)
	activity, err := workerActivity(t.Context(), nil, w, nil)
	if err != nil || len(activity) != 0 {
		t.Fatalf("empty pool: %v", err)
	}
	r := &protectionReconciler{now: time.Now, pools: map[types.NamespacedName]activitySnapshot{}}
	if err := r.update(t.Context(), w, nil, activity, 0); err != nil {
		t.Fatal(err)
	}
	state, exists := r.pools[client.ObjectKeyFromObject(w)]
	if !exists || state.protected != 0 {
		t.Fatalf("missing explicit zero, got %v", state)
	}
}
