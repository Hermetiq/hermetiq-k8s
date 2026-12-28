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
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// bb_scheduler rejects a worker whose platform properties are not sorted by
// name and then value ("Platform properties are not lexicographically
// sorted"), and labels its queue metrics with the sorted form. The CRD marks
// the list as a map keyed by name, which tells users order does not matter, so
// the operator must sort both the runner platform and the KEDA query label.
func TestGeneratedPlatformPropertiesAreSorted(t *testing.T) {
	unsorted := []bbv1.PlatformProperty{
		{Name: "pool", Value: "ubuntu-22.04"},
		{Name: "container-image", Value: "docker://example.com/image"},
		{Name: "OSFamily", Value: "linux"},
	}
	// Byte order, as REv2 and bb_scheduler compare: 'O' < 'c' < 'p'.
	sorted := []bbv1.PlatformProperty{unsorted[2], unsorted[1], unsorted[0]}

	worker := generatedWorker("w", "ns")
	worker.Spec.Config.Generated.PlatformProperties = slices.Clone(unsorted)

	raw, err := generatedWorkerConfigJSON(worker)
	if err != nil {
		t.Fatalf("generatedWorkerConfigJSON: %v", err)
	}
	var config struct {
		PlatformProperties []bbv1.PlatformProperty `json:"platformProperties"`
	}
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatalf("unmarshal generated worker config: %v\n%s", err, raw)
	}
	if !slices.Equal(config.PlatformProperties, sorted) {
		t.Errorf("runner platform properties = %v, want %v", config.PlatformProperties, sorted)
	}
	if !slices.Equal(worker.Spec.Config.Generated.PlatformProperties, unsorted) {
		t.Errorf("rendering reordered the RbeWorker spec: %v", worker.Spec.Config.Generated.PlatformProperties)
	}

	query, err := buildQueueDepthQuery("ns", bbv1.PrometheusAutoscalingSpec{}, "", "0", unsorted)
	if err != nil {
		t.Fatalf("buildQueueDepthQuery: %v", err)
	}
	label, err := json.Marshal(map[string][]bbv1.PlatformProperty{"properties": sorted})
	if err != nil {
		t.Fatalf("marshal expected label: %v", err)
	}
	if got := strings.Count(query, "platform="+strconv.Quote(string(label))); got != 2 {
		t.Errorf("query should match the sorted platform label twice, found %d:\n%s", got, query)
	}
}

// bb_worker registers in the queue for its runner's sizeClass, and the
// scheduler labels that queue's metrics size_class="<n>". The generated query
// must therefore watch the generated pool's own size class. The CRD defaults
// prometheus.sizeClass to "0", so "0" cannot be told apart from unset.
func TestQueueDepthQueryFollowsGeneratedSizeClass(t *testing.T) {
	for _, tc := range []struct {
		name       string
		generated  *int32
		prometheus string
		want       string
	}{
		{name: "no size class anywhere", want: "0"},
		{name: "CRD-defaulted prometheus value follows generated", generated: int32Ptr(8), prometheus: "0", want: "8"},
		{name: "unset prometheus value follows generated", generated: int32Ptr(8), want: "8"},
		{name: "matching explicit values", generated: int32Ptr(2), prometheus: "2", want: "2"},
		{name: "explicit nonzero prometheus value wins", generated: int32Ptr(8), prometheus: "4", want: "4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := generatedWorker("w", "ns")
			worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
			worker.Spec.Config.Generated.SizeClass = tc.generated
			worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
				Enabled: true,
				Prometheus: bbv1.PrometheusAutoscalingSpec{
					ServerAddress: victoriaMetricsAddress,
					SizeClass:     tc.prometheus,
				},
			}

			spec, err := scaledObjectSpec(worker)
			if err != nil {
				t.Fatalf("scaledObjectSpec: %v", err)
			}
			query := spec["triggers"].([]any)[0].(map[string]any)[metadataKey].(map[string]any)["query"].(string)
			if got := strings.Count(query, fmt.Sprintf("size_class=%q", tc.want)); got != 2 {
				t.Errorf("query should filter size_class=%q twice, found %d:\n%s", tc.want, got, query)
			}
		})
	}
}
