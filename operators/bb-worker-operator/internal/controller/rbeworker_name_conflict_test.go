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
	"reflect"
	"slices"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	bbv1 "hermetiq.com/bb-worker/api/v1"
	"hermetiq.com/bb-worker/internal/telemetry"
)

// The operator derives object names from the RbeWorker name and applies them
// with CreateOrPatch. It must not take over an object with such a name that it
// does not control: an RbeWorker author could otherwise overwrite another
// workload's ConfigMap, ScaledObject or Deployment through the operator's own
// RBAC.

const (
	conflictNamespace     = "tenant"
	conflictWorkerName    = "worker-conflict"
	conflictConfigMapName = conflictWorkerName + "-config"
)

// foreignLabels marks objects that belong to another workload.
func foreignLabels() map[string]string {
	return map[string]string{"example.com/owner": "someone-else"}
}

func nameConflictScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := bbv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	return scheme
}

func conflictWorker(autoscaling bool) *bbv1.RbeWorker {
	worker := generatedWorker(conflictWorkerName, conflictNamespace)
	worker.UID = types.UID("rbeworker-uid")
	worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
	if autoscaling {
		minReplicas, maxReplicas := int32(1), int32(5)
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:     true,
			MinReplicas: &minReplicas,
			MaxReplicas: &maxReplicas,
			Prometheus: bbv1.PrometheusAutoscalingSpec{
				ServerAddress:      "http://victoriametrics:8428",
				InstanceNamePrefix: "remote-execution",
			},
		}
	}
	return worker
}

func conflictCommonConfigMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		Name: testCommonConfigMapName, Namespace: conflictNamespace,
		Data: map[string]string{commonLibsonnetKey: "{}"},
	}
}

func foreignConfigMap() *corev1.ConfigMap {
	return &corev1.ConfigMap{
		Name: conflictConfigMapName, Namespace: conflictNamespace,
		Labels: foreignLabels(),
		Data:   map[string]string{"stream.json": `{"keep":"me"}`},
	}
}

func foreignDeployment(selector map[string]string) *appsv1.Deployment {
	return &appsv1.Deployment{
		Name: conflictWorkerName, Namespace: conflictNamespace, Labels: selector,
		Spec: appsv1.DeploymentSpec{
			Selector: &metav1.LabelSelector{MatchLabels: selector},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: selector},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{
					Name: "main", Image: "example.com/someone-else:1",
				}}},
			},
		},
	}
}

func foreignScaledObject() *unstructured.Unstructured {
	scaledObject := &unstructured.Unstructured{}
	scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	scaledObject.SetName(conflictWorkerName)
	scaledObject.SetNamespace(conflictNamespace)
	scaledObject.SetAnnotations(foreignLabels())
	scaledObject.Object["spec"] = map[string]any{
		"scaleTargetRef":  map[string]any{"name": "someone-else"},
		"minReplicaCount": int64(3),
		"triggers": []any{map[string]any{
			"type": "cron",
			"metadata": map[string]any{
				"timezone": "UTC", "start": "0 6 * * *", "end": "0 9 * * *", "desiredReplicas": "3",
			},
		}},
	}
	return scaledObject
}

// controlledBy gives obj the controller reference an operator version that
// created it for worker would have set.
func controlledBy(t *testing.T, scheme *runtime.Scheme, worker *bbv1.RbeWorker, obj client.Object) client.Object {
	t.Helper()
	if err := controllerutil.SetControllerReference(worker, obj, scheme); err != nil {
		t.Fatal(err)
	}
	return obj
}

func reconcileConflictWorker(t *testing.T, c client.Client, scheme *runtime.Scheme, worker *bbv1.RbeWorker) reconcile.Result {
	t.Helper()
	reconciler := &RbeWorkerReconciler{Client: c, Scheme: scheme}
	result, err := reconciler.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(worker)})
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	return result
}

func storedJSON(t *testing.T, c client.Client, obj client.Object) string {
	t.Helper()
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(obj), obj); err != nil {
		t.Fatalf("get %s: %v", obj.GetName(), err)
	}
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// freshCopy returns an empty object of obj's type and key, to read into.
func freshCopy(obj client.Object) client.Object {
	out := reflect.New(reflect.TypeOf(obj).Elem()).Interface().(client.Object)
	if u, ok := obj.(*unstructured.Unstructured); ok {
		out.(*unstructured.Unstructured).SetGroupVersionKind(u.GroupVersionKind())
	}
	out.SetName(obj.GetName())
	out.SetNamespace(obj.GetNamespace())
	return out
}

func TestReconcileLeavesUnownedSameNameObjectsUntouched(t *testing.T) {
	otherWorker := conflictWorker(false)
	otherWorker.UID = types.UID("previous-rbeworker-uid")

	tests := []struct {
		name          string
		autoscaling   bool
		existing      func(*runtime.Scheme) client.Object
		conditionType string
		// createsDeployment says whether reconcile reaches the Deployment
		// before it stops.
		createsDeployment bool
	}{
		{
			name:          "ConfigMap <name>-config",
			existing:      func(*runtime.Scheme) client.Object { return foreignConfigMap() },
			conditionType: conditionConfigReady,
		},
		{
			name: "ConfigMap controlled by another RbeWorker with the same name",
			existing: func(s *runtime.Scheme) client.Object {
				return controlledBy(t, s, otherWorker, foreignConfigMap())
			},
			conditionType: conditionConfigReady,
		},
		{
			name: "Deployment <name>",
			existing: func(*runtime.Scheme) client.Object {
				return foreignDeployment(foreignLabels())
			},
			conditionType: conditionDeploymentAvailable,
		},
		{
			name:              "ScaledObject <name>",
			autoscaling:       true,
			existing:          func(*runtime.Scheme) client.Object { return foreignScaledObject() },
			conditionType:     conditionAutoscalerReady,
			createsDeployment: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := nameConflictScheme(t)
			worker := conflictWorker(tt.autoscaling)
			existing := tt.existing(scheme)
			c := fake.NewClientBuilder().
				WithScheme(scheme).
				WithStatusSubresource(&bbv1.RbeWorker{}).
				WithObjects(worker, conflictCommonConfigMap(), existing).
				Build()
			before := storedJSON(t, c, freshCopy(existing))

			result := reconcileConflictWorker(t, c, scheme, worker)

			if after := storedJSON(t, c, freshCopy(existing)); after != before {
				t.Fatalf("unowned %s was modified\nbefore: %s\nafter:  %s", existing.GetName(), before, after)
			}
			if result.RequeueAfter != nameConflictRequeueAfter {
				t.Errorf("RequeueAfter = %v, want %v", result.RequeueAfter, nameConflictRequeueAfter)
			}
			stored := &bbv1.RbeWorker{}
			if err := c.Get(context.Background(), client.ObjectKeyFromObject(worker), stored); err != nil {
				t.Fatal(err)
			}
			for _, conditionType := range []string{conditionReady, tt.conditionType} {
				condition := meta.FindStatusCondition(stored.Status.Conditions, conditionType)
				if condition == nil || condition.Status != metav1.ConditionFalse || condition.Reason != reasonNameConflict {
					t.Errorf("%s condition = %+v, want False/%s", conditionType, condition, reasonNameConflict)
				}
			}
			switch tt.conditionType {
			case conditionConfigReady:
				if stored.Status.ConfigMapName != "" || stored.Status.DeploymentName != "" {
					t.Errorf("status names = (%q, %q), want empty before ConfigMap/Deployment ownership", stored.Status.ConfigMapName, stored.Status.DeploymentName)
				}
			case conditionDeploymentAvailable:
				if stored.Status.DeploymentName != "" || stored.Status.ConfigMapName != conflictConfigMapName {
					t.Errorf("status names = (deploy=%q, cm=%q), want (\"\", %q)", stored.Status.DeploymentName, stored.Status.ConfigMapName, conflictConfigMapName)
				}
			case conditionAutoscalerReady:
				if stored.Status.DeploymentName != conflictWorkerName || stored.Status.ScaledObjectName != "" {
					t.Errorf("status names = (deploy=%q, so=%q), want (%q, \"\")", stored.Status.DeploymentName, stored.Status.ScaledObjectName, conflictWorkerName)
				}
				if depAvail := meta.FindStatusCondition(stored.Status.Conditions, conditionDeploymentAvailable); depAvail == nil {
					t.Error("DeploymentAvailable condition should be recorded when Deployment succeeded before ScaledObject conflict")
				}
			}
			if _, isDeployment := existing.(*appsv1.Deployment); !isDeployment {
				deployment := &appsv1.Deployment{}
				err := c.Get(context.Background(), types.NamespacedName{Name: worker.Name, Namespace: conflictNamespace}, deployment)
				switch {
				case tt.createsDeployment && err != nil:
					t.Errorf("owned Deployment should still be applied: %v", err)
				case tt.createsDeployment && !metav1.IsControlledBy(deployment, worker):
					t.Errorf("Deployment is not controlled by the RbeWorker: %+v", deployment.OwnerReferences)
				case !tt.createsDeployment && !apierrors.IsNotFound(err):
					t.Errorf("reconcile should stop before the Deployment, got err=%v", err)
				}
			}
		})
	}
}

// Objects created by any released operator version carry the RbeWorker's
// controller reference, so an upgrade keeps reconciling them.
func TestReconcileUpdatesObjectsControlledByWorker(t *testing.T) {
	scheme := nameConflictScheme(t)
	worker := conflictWorker(true)
	configMap := controlledBy(t, scheme, worker, foreignConfigMap())
	// An operator-created Deployment carries the worker's immutable selector.
	deployment := controlledBy(t, scheme, worker, foreignDeployment(selectorLabels(worker)))
	scaledObject := controlledBy(t, scheme, worker, foreignScaledObject())
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&bbv1.RbeWorker{}).
		WithObjects(worker, conflictCommonConfigMap(), configMap, deployment, scaledObject).
		Build()

	result := reconcileConflictWorker(t, c, scheme, worker)
	if result.RequeueAfter != 0 {
		t.Errorf("RequeueAfter = %v, want 0", result.RequeueAfter)
	}

	gotConfigMap := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(configMap), gotConfigMap); err != nil {
		t.Fatal(err)
	}
	if _, stale := gotConfigMap.Data["stream.json"]; stale {
		t.Errorf("owned ConfigMap kept stale data: %v", gotConfigMap.Data)
	}
	if _, ok := gotConfigMap.Data[generatedWorkerCommonKey]; !ok {
		t.Errorf("owned ConfigMap was not regenerated: %v", gotConfigMap.Data)
	}

	gotDeployment := &appsv1.Deployment{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(deployment), gotDeployment); err != nil {
		t.Fatal(err)
	}
	if !hasContainerImage(gotDeployment, worker.Spec.Images.Worker) {
		t.Errorf("owned Deployment was not reconciled: %+v", gotDeployment.Spec.Template.Spec.Containers)
	}

	gotScaledObject := &unstructured.Unstructured{}
	gotScaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(scaledObject), gotScaledObject); err != nil {
		t.Fatal(err)
	}
	target, _, _ := unstructured.NestedString(gotScaledObject.Object, "spec", "scaleTargetRef", "name")
	if target != worker.Name {
		t.Errorf("owned ScaledObject scaleTargetRef.name = %q, want %q", target, worker.Name)
	}
	for _, obj := range []client.Object{gotConfigMap, gotDeployment, gotScaledObject} {
		if !metav1.IsControlledBy(obj, worker) {
			t.Errorf("%s lost its controller reference: %+v", obj.GetName(), obj.GetOwnerReferences())
		}
	}

	stored := &bbv1.RbeWorker{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(worker), stored); err != nil {
		t.Fatal(err)
	}
	for _, condition := range stored.Status.Conditions {
		if condition.Reason == reasonNameConflict {
			t.Errorf("unexpected NameConflict condition: %+v", condition)
		}
	}
}

// A fresh RbeWorker still creates its objects with the controller reference.
func TestReconcileCreatesControlledObjects(t *testing.T) {
	scheme := nameConflictScheme(t)
	worker := conflictWorker(true)
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&bbv1.RbeWorker{}).
		WithObjects(worker, conflictCommonConfigMap()).
		Build()

	reconcileConflictWorker(t, c, scheme, worker)

	scaledObject := &unstructured.Unstructured{}
	scaledObject.SetGroupVersionKind(kedaScaledObjectGVK)
	for _, obj := range []client.Object{
		&corev1.ConfigMap{Name: conflictConfigMapName, Namespace: conflictNamespace},
		&appsv1.Deployment{Name: conflictWorkerName, Namespace: conflictNamespace},
		scaledObject,
	} {
		if obj.GetName() == "" {
			obj.SetName(worker.Name)
			obj.SetNamespace(conflictNamespace)
		}
		if err := c.Get(context.Background(), client.ObjectKeyFromObject(obj), obj); err != nil {
			t.Fatalf("get %s: %v", obj.GetName(), err)
		}
		if !metav1.IsControlledBy(obj, worker) {
			t.Errorf("%s is not controlled by the RbeWorker: %+v", obj.GetName(), obj.GetOwnerReferences())
		}
	}
}

func TestReconcileRejectsCommonConfigMapNamedLikeGeneratedConfigMap(t *testing.T) {
	scheme := nameConflictScheme(t)
	worker := conflictWorker(false)
	worker.Spec.Config.Generated.CommonConfigMapName = conflictConfigMapName
	common := conflictCommonConfigMap()
	common.Name = conflictConfigMapName
	c := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&bbv1.RbeWorker{}).
		WithObjects(worker, common).
		Build()
	before := storedJSON(t, c, freshCopy(common))

	result := reconcileConflictWorker(t, c, scheme, worker)
	if result.RequeueAfter != 0 {
		t.Errorf("RequeueAfter = %v, want 0 for static spec collision", result.RequeueAfter)
	}

	if after := storedJSON(t, c, freshCopy(common)); after != before {
		t.Fatalf("common ConfigMap was modified\nbefore: %s\nafter:  %s", before, after)
	}
	stored := &bbv1.RbeWorker{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(worker), stored); err != nil {
		t.Fatal(err)
	}
	ready := meta.FindStatusCondition(stored.Status.Conditions, conditionReady)
	if ready == nil || ready.Status != metav1.ConditionFalse || ready.Reason != reasonNameConflict {
		t.Errorf("Ready = %+v, want False/%s", ready, reasonNameConflict)
	}
}

func TestReconcileRecoversWhenConflictingObjectIsDeleted(t *testing.T) {
	tests := []struct {
		name        string
		autoscaling bool
		existing    client.Object
	}{
		{
			name:     "ConfigMap <name>-config",
			existing: foreignConfigMap(),
		},
		{
			name:     "Deployment <name>",
			existing: foreignDeployment(foreignLabels()),
		},
		{
			name:        "ScaledObject <name>",
			autoscaling: true,
			existing:    foreignScaledObject(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			scheme := nameConflictScheme(t)
			worker := conflictWorker(tt.autoscaling)
			c := fake.NewClientBuilder().
				WithScheme(scheme).
				WithStatusSubresource(&bbv1.RbeWorker{}).
				WithObjects(worker, conflictCommonConfigMap(), tt.existing.DeepCopyObject().(client.Object)).
				Build()

			first := reconcileConflictWorker(t, c, scheme, worker)
			if first.RequeueAfter != nameConflictRequeueAfter {
				t.Fatalf("first RequeueAfter = %v, want %v", first.RequeueAfter, nameConflictRequeueAfter)
			}

			if err := c.Delete(ctx, freshCopy(tt.existing)); err != nil {
				t.Fatalf("delete conflicting object: %v", err)
			}

			second := reconcileConflictWorker(t, c, scheme, worker)
			if second.RequeueAfter != 0 {
				t.Errorf("second RequeueAfter = %v, want 0", second.RequeueAfter)
			}

			stored := &bbv1.RbeWorker{}
			if err := c.Get(ctx, client.ObjectKeyFromObject(worker), stored); err != nil {
				t.Fatal(err)
			}
			for _, cond := range stored.Status.Conditions {
				if cond.Reason == reasonNameConflict {
					t.Errorf("stale NameConflict condition after recovery: %+v", cond)
				}
			}
			if stored.Status.DeploymentName != conflictWorkerName || stored.Status.ConfigMapName != conflictConfigMapName {
				t.Errorf("status names = (%q, %q), want (%q, %q)", stored.Status.DeploymentName, stored.Status.ConfigMapName, conflictWorkerName, conflictConfigMapName)
			}
			if tt.autoscaling && stored.Status.ScaledObjectName != conflictWorkerName {
				t.Errorf("ScaledObjectName = %q, want %q", stored.Status.ScaledObjectName, conflictWorkerName)
			}
		})
	}
}

type fakeMetricsRecorder struct {
	reconcileResults []string
	errorReasons     []string
	applySuccesses   []string
	applyErrors      []string
	poolConfigs      []telemetry.PoolConfig
	forgottenPools   []types.NamespacedName
}

func (f *fakeMetricsRecorder) RecordPoolConfig(pool telemetry.PoolConfig) {
	f.poolConfigs = append(f.poolConfigs, pool)
}

func (f *fakeMetricsRecorder) ForgetPoolConfig(namespace, name string) {
	f.forgottenPools = append(f.forgottenPools, types.NamespacedName{Namespace: namespace, Name: name})
}

func (f *fakeMetricsRecorder) RecordReconcile(_ context.Context, _ string, _ bool, result string, _ time.Duration) {
	f.reconcileResults = append(f.reconcileResults, result)
}

func (f *fakeMetricsRecorder) RecordError(_ context.Context, reason string) {
	f.errorReasons = append(f.errorReasons, reason)
}

func (f *fakeMetricsRecorder) RecordRender(_ context.Context, _ string, _ error) {}

func (f *fakeMetricsRecorder) RecordApply(_ context.Context, resource string, err error) {
	if err != nil {
		f.applyErrors = append(f.applyErrors, resource)
		return
	}
	f.applySuccesses = append(f.applySuccesses, resource)
}

func TestReconcileNameConflictDoesNotRecordApplyError(t *testing.T) {
	tests := []struct {
		name               string
		autoscaling        bool
		existing           client.Object
		wantApplySuccesses []string
	}{
		{
			name:     "ConfigMap conflict",
			existing: foreignConfigMap(),
		},
		{
			name:               "Deployment conflict",
			existing:           foreignDeployment(foreignLabels()),
			wantApplySuccesses: []string{kindConfigMap},
		},
		{
			name:               "ScaledObject conflict",
			autoscaling:        true,
			existing:           foreignScaledObject(),
			wantApplySuccesses: []string{kindConfigMap, kindDeployment},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := nameConflictScheme(t)
			worker := conflictWorker(tt.autoscaling)
			c := fake.NewClientBuilder().
				WithScheme(scheme).
				WithStatusSubresource(&bbv1.RbeWorker{}).
				WithObjects(worker, conflictCommonConfigMap(), tt.existing).
				Build()
			rec := &fakeMetricsRecorder{}
			reconciler := &RbeWorkerReconciler{Client: c, Scheme: scheme, Recorder: rec}
			if _, err := reconciler.Reconcile(context.Background(), reconcile.Request{NamespacedName: client.ObjectKeyFromObject(worker)}); err != nil {
				t.Fatalf("Reconcile: %v", err)
			}
			if !slices.Equal(rec.reconcileResults, []string{reconcileResultNameConflict}) {
				t.Errorf("reconcileResults = %v, want [%s]", rec.reconcileResults, reconcileResultNameConflict)
			}
			if !slices.Equal(rec.errorReasons, []string{reasonNameConflict}) {
				t.Errorf("errorReasons = %v, want [%s]", rec.errorReasons, reasonNameConflict)
			}
			if len(rec.applyErrors) > 0 {
				t.Errorf("applyErrors = %v, want none on unowned resource conflict", rec.applyErrors)
			}
			if !slices.Equal(rec.applySuccesses, tt.wantApplySuccesses) {
				t.Errorf("applySuccesses = %v, want %v", rec.applySuccesses, tt.wantApplySuccesses)
			}
		})
	}
}

func hasContainerImage(deployment *appsv1.Deployment, image string) bool {
	for _, container := range deployment.Spec.Template.Spec.Containers {
		if container.Image == image {
			return true
		}
	}
	return false
}
