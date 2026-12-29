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
	"strings"
	"testing"

	autoscalingv2 "k8s.io/api/autoscaling/v2"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// testPrometheusServer is the metrics store address the autoscaling tests render.
const testPrometheusServer = "http://vm:8481"

// envoyPool gives a generated worker the platform its generated query selects.
var envoyPool = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: "envoy"}}

// --- autoscaling responsiveness -------------------------------------------
//
// The previous defaults combined into a pool that never grew mid-build: a 5m
// averaging window understated a 196-task backlog as 118, and even that was
// blocked by a 120s scale-up stabilization window taking the minimum
// recommendation. These lock in the responsive shape.

func TestQueueDepthQueryUsesConfigurableWindowAndResolution(t *testing.T) {
	props := envoyPool

	// Defaults must be responsive, and must be tunable without replacing the
	// whole PromQL expression.
	got, err := buildQueueDepthQuery("buildbarn", bbv1.PrometheusAutoscalingSpec{}, "", "0", props)
	if err != nil {
		t.Fatalf("buildQueueDepthQuery: %v", err)
	}
	if !strings.HasSuffix(got, "[1m:15s])") {
		t.Errorf("default subquery should be [1m:15s], got suffix %q", got[max(0, len(got)-16):])
	}
	if strings.Contains(got, "[5m:30s]") {
		t.Error("query still carries the old 5m/30s smoothing")
	}

	got, err = buildQueueDepthQuery("buildbarn", bbv1.PrometheusAutoscalingSpec{
		QueryWindow: "3m", QueryResolution: "30s",
	}, "", "0", props)
	if err != nil {
		t.Fatalf("buildQueueDepthQuery: %v", err)
	}
	if !strings.HasSuffix(got, "[3m:30s])") {
		t.Errorf("window/resolution not honored: %q", got[max(0, len(got)-16):])
	}
}

// A metrics store that stops ingesting (full or read-only) must not read as an
// empty queue. KEDA would then scale every pool to its minimum and never apply
// the fallback, because the query still succeeded. bb_scheduler creates both
// counters at zero with the queue, so a missing series is missing data.
func TestQueueDepthQueryDoesNotFillMissingSeries(t *testing.T) {
	got, err := buildQueueDepthQuery("buildbarn", bbv1.PrometheusAutoscalingSpec{}, "", "0", envoyPool)
	if err != nil {
		t.Fatalf("buildQueueDepthQuery: %v", err)
	}
	if strings.Contains(got, "vector(") {
		t.Errorf("query substitutes a value for missing scheduler series:\n%s", got)
	}
	for _, metric := range []string{
		"buildbarn_builder_in_memory_build_queue_tasks_scheduled_total{",
		"buildbarn_builder_in_memory_build_queue_tasks_executing_duration_seconds_count{",
	} {
		if strings.Count(got, metric) != 1 {
			t.Errorf("query should read %s exactly once:\n%s", metric, got)
		}
	}
}

func TestGeneratedTriggerReportsEmptyResultAsError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		query   string
		extra   map[string]string
		want    string
		wantSet bool
	}{
		{name: "generated query", want: "false", wantSet: true},
		{name: "extraMetadata overrides", extra: map[string]string{"ignoreNullValues": trueString}, want: trueString, wantSet: true},
		{name: "custom query keeps the KEDA default", query: "up"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := virtualWorkerWithPrefetching(nil)
			worker.Spec.Config.Generated.PlatformProperties = envoyPool
			worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
				Enabled: true,
				Prometheus: bbv1.PrometheusAutoscalingSpec{
					ServerAddress: testPrometheusServer,
					Query:         tc.query,
					ExtraMetadata: tc.extra,
				},
			}
			spec, err := scaledObjectSpec(worker)
			if err != nil {
				t.Fatalf("scaledObjectSpec: %v", err)
			}
			triggers, ok := spec["triggers"].([]any)
			if !ok || len(triggers) == 0 {
				t.Fatalf("no triggers: %#v", spec["triggers"])
			}
			metadata, ok := triggers[0].(map[string]any)[metadataKey].(map[string]any)
			if !ok {
				t.Fatalf("no trigger metadata: %#v", triggers[0])
			}
			got, set := metadata["ignoreNullValues"]
			if set != tc.wantSet || (set && got != tc.want) {
				t.Errorf("ignoreNullValues = %#v (set %t), want %q (set %t)", got, set, tc.want, tc.wantSet)
			}
		})
	}
}

func TestDefaultHPABehaviorScalesUpImmediately(t *testing.T) {
	b := defaultHorizontalPodAutoscalerBehavior(900)
	up, ok := b["scaleUp"].(map[string]any)
	if !ok {
		t.Fatal("no scaleUp block")
	}
	// A nonzero window makes the HPA take the MINIMUM recommendation across it,
	// which pins replicas at their pre-build value for the whole window.
	if got := up["stabilizationWindowSeconds"]; got != int64(0) {
		t.Errorf("scaleUp.stabilizationWindowSeconds = %v, want 0", got)
	}
	// Min takes the SMALLER of the two policies, halving the ramp.
	if got := up["selectPolicy"]; got != "Max" {
		t.Errorf("scaleUp.selectPolicy = %v, want Max (Kubernetes' own default)", got)
	}
	if n := len(up["policies"].([]any)); n != 2 {
		t.Fatalf("expected 2 scaleUp policies, got %d", n)
	}

	// Scale-down must stay slow and conservative: that asymmetry is what keeps an
	// aggressive scale-up from flapping.
	down, ok := b["scaleDown"].(map[string]any)
	if !ok {
		t.Fatal("no scaleDown block")
	}
	if got := down["stabilizationWindowSeconds"]; got != int64(900) {
		t.Errorf("scaleDown.stabilizationWindowSeconds = %v, want the cooldownPeriod (900)", got)
	}
	if got := down["selectPolicy"]; got != "Min" {
		t.Errorf("scaleDown.selectPolicy = %v, want Min", got)
	}
}

// KEDA's CRD defaults fallback.behavior to static. Rendering an omitted behavior
// as anything else makes every reconcile of a converged ScaledObject send a patch.
func TestScaledObjectSpecDefaultsFallbackBehavior(t *testing.T) {
	for _, tc := range []struct {
		name     string
		behavior string
		want     string
	}{
		{name: "unset renders the KEDA CRD default", behavior: "", want: "static"},
		{name: "explicit value is kept", behavior: fallbackIfHigher, want: fallbackIfHigher},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := virtualWorkerWithPrefetching(nil)
			worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
				Enabled:    true,
				Prometheus: bbv1.PrometheusAutoscalingSpec{ServerAddress: testPrometheusServer, Query: "up"},
				Fallback:   &bbv1.KEDAFallbackSpec{FailureThreshold: 3, Replicas: 1, Behavior: tc.behavior},
			}
			spec, err := scaledObjectSpec(worker)
			if err != nil {
				t.Fatalf("scaledObjectSpec: %v", err)
			}
			fallback, ok := spec["fallback"].(map[string]any)
			if !ok {
				t.Fatalf("no fallback block: %#v", spec["fallback"])
			}
			if got := fallback["behavior"]; got != tc.want {
				t.Errorf("fallback.behavior = %#v, want %q", got, tc.want)
			}
		})
	}
}

func TestExplicitHPABehaviorStillOverridesDefaults(t *testing.T) {
	// The whole behavior block must remain replaceable.
	window := int32(120)
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
		Enabled:    true,
		Prometheus: bbv1.PrometheusAutoscalingSpec{ServerAddress: testPrometheusServer},
		Advanced: &bbv1.KEDAAdvancedSpec{
			HorizontalPodAutoscalerConfig: &bbv1.KEDAHorizontalPodAutoscalerConfig{
				Behavior: &autoscalingv2.HorizontalPodAutoscalerBehavior{
					ScaleUp: &autoscalingv2.HPAScalingRules{StabilizationWindowSeconds: &window},
				},
			},
		},
	}
	adv, err := scaledObjectAdvanced(worker.Name, worker.Spec.Autoscaling, 900)
	if err != nil {
		t.Fatalf("scaledObjectAdvanced: %v", err)
	}
	hpa := adv["horizontalPodAutoscalerConfig"].(map[string]any)
	beh := hpa["behavior"].(map[string]any)
	up := beh["scaleUp"].(map[string]any)
	if up["stabilizationWindowSeconds"] != int64(120) {
		t.Errorf("explicit override lost: %#v", up["stabilizationWindowSeconds"])
	}
}
