package controller

import (
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

func TestPoolMetricUsesGeneratedQueueIdentity(t *testing.T) {
	worker := conflictWorker(true)
	worker.Spec.Config.Generated.InstanceNamePrefix = "tenant/builds"
	worker.Spec.Config.Generated.SizeClass = int32Ptr(4)
	worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{
		{Name: platformPropertyPool, Value: "a<&b"}, {Name: "environment", Value: "Linux"},
	}
	worker.Spec.Autoscaling.Prometheus.InstanceNamePrefix = "a-different-scaling-queue"
	worker.Spec.Autoscaling.Prometheus.SizeClass = "99"
	worker.Spec.Autoscaling.Prometheus.Query = "vector(0)"
	got := poolMetricConfig(worker)
	if got == nil || got.InstanceNamePrefix != "tenant/builds" || got.SizeClass != "4" || got.MinReplicas != 1 {
		t.Fatalf("pool metric = %#v, want generated queue and configured minimum", got)
	}
	if !strings.HasPrefix(got.Platform, `{"properties":[{"name":"environment","value":"Linux"},{"name":"pool",`) {
		t.Errorf("platform is not scheduler-canonical sorted JSON: %s", got.Platform)
	}
	if got.Namespace != worker.Namespace || got.Name != worker.Name || got.UID != string(worker.UID) {
		t.Errorf("pool identity = %#v", got)
	}
	worker.Spec.Config.Generated.PlatformProperties = nil
	worker.Spec.Config.Generated.SizeClass = nil
	worker.Spec.Config.Generated.InstanceNamePrefix = ""
	worker.Spec.Autoscaling.MinReplicas = nil
	got = poolMetricConfig(worker)
	if got == nil || got.Platform != "{}" || got.SizeClass != "0" || got.InstanceNamePrefix != "" || got.MinReplicas != 0 {
		t.Fatalf("default queue = %#v, want {}, root prefix, size 0 and zero minimum", got)
	}
}

func TestPoolMetricOmitsUnknownAndDisabledPools(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*bbv1.RbeWorker)
	}{
		{name: "disabled autoscaling", change: func(w *bbv1.RbeWorker) { w.Spec.Autoscaling.Enabled = false }},
		{name: "fixed replicas", change: func(w *bbv1.RbeWorker) { w.Spec.Autoscaling = nil }},
		{name: "files mode", change: func(w *bbv1.RbeWorker) { w.Spec.Config.Generated = nil; w.Spec.Config.Files = &bbv1.FilesConfigSpec{} }},
		{name: "deleted", change: func(w *bbv1.RbeWorker) { now := metav1.Now(); w.DeletionTimestamp = &now }},
		{name: "missing UID", change: func(w *bbv1.RbeWorker) { w.UID = "" }},
		{name: "invalid prefix", change: func(w *bbv1.RbeWorker) { w.Spec.Config.Generated.InstanceNamePrefix = "/invalid" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := conflictWorker(true)
			tc.change(worker)
			if got := poolMetricConfig(worker); got != nil {
				t.Fatalf("unverifiable pool exported: %#v", got)
			}
		})
	}
}

func TestReconcileForgetsDeletedAndInvalidPoolMetrics(t *testing.T) {
	scheme := nameConflictScheme(t)
	worker := conflictWorker(true)
	client := fake.NewClientBuilder().WithScheme(scheme).
		WithStatusSubresource(&bbv1.RbeWorker{}).
		WithObjects(worker, conflictCommonConfigMap()).Build()
	recorder := &fakeMetricsRecorder{}
	reconciler := &RbeWorkerReconciler{Client: client, Scheme: scheme, Recorder: recorder}
	request := ctrl.Request{Namespace: worker.Namespace, Name: worker.Name}
	if _, err := reconciler.Reconcile(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if len(recorder.poolConfigs) != 1 || len(recorder.forgottenPools) != 0 {
		t.Fatalf("successful reconcile metrics = %#v", recorder)
	}
	current := &bbv1.RbeWorker{}
	if err := client.Get(t.Context(), request.NamespacedName, current); err != nil {
		t.Fatal(err)
	}
	current.Spec.Config.Generated.CommonConfigMapName = ""
	if err := client.Update(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if len(recorder.forgottenPools) != 1 || recorder.forgottenPools[0] != request.NamespacedName {
		t.Fatalf("invalid pool not removed: %#v", recorder.forgottenPools)
	}
	if err := client.Delete(t.Context(), current); err != nil {
		t.Fatal(err)
	}
	if _, err := reconciler.Reconcile(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if len(recorder.forgottenPools) != 2 || len(recorder.poolConfigs) != 1 {
		t.Fatalf("deleted pool not removed: %#v", recorder)
	}
}
