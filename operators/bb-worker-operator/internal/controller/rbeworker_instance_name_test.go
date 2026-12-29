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
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const tenantInstanceName = "3f6c1d2e-8b4a-4c7e-9a1d-5e2f7b9c0a14"

// evalRunner evaluates the worker Jsonnet and returns the whole config and
// buildDirectories[0].runners[0].
func evalRunner(t *testing.T, worker *bbv1.RbeWorker) (map[string]any, map[string]any) {
	t.Helper()
	cfg := evalWorkerJsonnet(t, worker, false)
	buildDirs, ok := cfg["buildDirectories"].([]any)
	if !ok || len(buildDirs) != 1 {
		t.Fatalf("buildDirectories = %#v", cfg["buildDirectories"])
	}
	runners, ok := buildDirs[0].(map[string]any)["runners"].([]any)
	if !ok || len(runners) != 1 {
		t.Fatalf("buildDirectories[0].runners = %#v", buildDirs[0])
	}
	return cfg, runners[0].(map[string]any)
}

func TestGeneratedInstanceNamePrefixRendersOnRunner(t *testing.T) {
	for _, tc := range []struct {
		name   string
		worker *bbv1.RbeWorker
	}{
		{name: "native pool", worker: nativeWorker(nil)},
		{name: "virtual pool", worker: virtualWorkerWithPrefetching(nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.worker.Spec.Config.Generated.InstanceNamePrefix = tenantInstanceName
			_, runner := evalRunner(t, tc.worker)
			if got := runner["instanceNamePrefix"]; got != tenantInstanceName {
				t.Errorf("runner instanceNamePrefix = %#v, want %q", got, tenantInstanceName)
			}
		})
	}
}

// Existing pools leave the field empty. They must keep rendering the config
// they rendered before it existed: no key in the config JSON the operator
// passes to worker-common, and no key on the runner bb_worker reads.
func TestGeneratedInstanceNamePrefixEmptyRendersAsBefore(t *testing.T) {
	worker := nativeWorker(nil)
	configJSON, err := generatedWorkerConfigJSON(worker)
	if err != nil {
		t.Fatalf("generatedWorkerConfigJSON: %v", err)
	}
	if strings.Contains(configJSON, "instanceNamePrefix") {
		t.Errorf("config JSON for an empty prefix carries instanceNamePrefix:\n%s", configJSON)
	}
	unprefixed, runner := evalRunner(t, worker)
	if _, ok := runner["instanceNamePrefix"]; ok {
		t.Errorf("runner for an empty prefix carries instanceNamePrefix: %#v", runner)
	}

	// The prefix changes the runner's instanceNamePrefix and nothing else.
	prefixedWorker := nativeWorker(nil)
	prefixedWorker.Spec.Config.Generated.InstanceNamePrefix = tenantInstanceName
	prefixed, prefixedRunner := evalRunner(t, prefixedWorker)
	delete(prefixedRunner, "instanceNamePrefix")
	if !reflect.DeepEqual(prefixed, unprefixed) {
		t.Errorf("prefix changed more than the runner's instanceNamePrefix:\nwith prefix: %#v\nwithout:     %#v", prefixed, unprefixed)
	}
}

func TestQueueDepthQueryFollowsGeneratedInstanceNamePrefix(t *testing.T) {
	for _, tc := range []struct {
		name       string
		generated  string
		prometheus string
		want       string
	}{
		{name: "no prefix anywhere", want: ""},
		{name: "generated prefix only", generated: tenantInstanceName, want: tenantInstanceName},
		{name: "prometheus prefix only", prometheus: remoteExecutionPrefix, want: remoteExecutionPrefix},
		{name: "explicit prometheus prefix wins", generated: tenantInstanceName, prometheus: remoteExecutionPrefix, want: remoteExecutionPrefix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := generatedWorker("w", "ns")
			worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
			worker.Spec.Config.Generated.InstanceNamePrefix = tc.generated
			worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
				Enabled: true,
				Prometheus: bbv1.PrometheusAutoscalingSpec{
					ServerAddress:      victoriaMetricsAddress,
					InstanceNamePrefix: tc.prometheus,
				},
			}

			spec, err := scaledObjectSpec(worker)
			if err != nil {
				t.Fatalf("scaledObjectSpec: %v", err)
			}
			query := spec["triggers"].([]any)[0].(map[string]any)[metadataKey].(map[string]any)["query"].(string)
			if got := strings.Count(query, fmt.Sprintf("instance_name_prefix=%q", tc.want)); got != 2 {
				t.Errorf("query should filter instance_name_prefix=%q twice, found %d:\n%s", tc.want, got, query)
			}
		})
	}
}

func TestValidateInstanceNamePrefix(t *testing.T) {
	fields := []struct {
		name string
		set  func(*bbv1.RbeWorker, string)
	}{
		{
			name: "spec.config.generated.instanceNamePrefix",
			set: func(w *bbv1.RbeWorker, prefix string) {
				w.Spec.Config.Generated.InstanceNamePrefix = prefix
			},
		},
		{
			name: "spec.autoscaling.prometheus.instanceNamePrefix",
			set: func(w *bbv1.RbeWorker, prefix string) {
				w.Spec.Autoscaling.Prometheus.InstanceNamePrefix = prefix
			},
		},
	}
	newWorker := func() *bbv1.RbeWorker {
		worker := generatedWorker("w", "ns")
		worker.Spec.Config.Generated.PlatformProperties = []bbv1.PlatformProperty{{Name: platformPropertyPool, Value: ubuntu2204Platform}}
		worker.Spec.Autoscaling = &bbv1.AutoscalingSpec{
			Enabled:    true,
			Prometheus: bbv1.PrometheusAutoscalingSpec{ServerAddress: victoriaMetricsAddress},
		}
		return worker
	}

	for _, field := range fields {
		for _, prefix := range []string{
			"a//b",
			"/a",
			"a/",
			"/",
			"a/blobs/b",
			"blobs",
			"uploads",
			"actions",
			"actionResults",
			"operations",
			"capabilities",
			"compressed-blobs",
			tenantInstanceName + "/operations",
		} {
			t.Run(field.name+"/rejects "+prefix, func(t *testing.T) {
				worker := newWorker()
				field.set(worker, prefix)
				err := validateRbeWorkerSpec(worker, SpecPolicy{})
				if err == nil {
					t.Fatalf("validateRbeWorkerSpec accepted %s %q", field.name, prefix)
				}
				if !strings.Contains(err.Error(), field.name) {
					t.Errorf("error should name %s: %v", field.name, err)
				}
				var notReady *configNotReadyError
				if !errors.As(err, &notReady) || notReady.reason != reasonSpecInvalid {
					t.Errorf("want reason %q, got %v", reasonSpecInvalid, err)
				}
			})
		}
		for _, prefix := range []string{
			"",
			tenantInstanceName,
			remoteExecutionPrefix,
			"tenant/" + tenantInstanceName,
			// Reserved words only matter as whole components.
			"blobs-cache",
			"my-actions/main",
		} {
			t.Run(field.name+"/accepts "+prefix, func(t *testing.T) {
				worker := newWorker()
				field.set(worker, prefix)
				if err := validateRbeWorkerSpec(worker, SpecPolicy{}); err != nil {
					t.Errorf("validateRbeWorkerSpec rejected %s %q: %v", field.name, prefix, err)
				}
			})
		}
	}
}
