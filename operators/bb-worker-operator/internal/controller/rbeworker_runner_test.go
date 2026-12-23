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

import "testing"

// Kubernetes sends SIGTERM to bb_worker and bb_runner at the same time. bb_worker
// keeps executing its in-flight action, but bb_runner without stopGracefully
// stops its gRPC server at once and the action dies mid-run. bb-storage's
// stop_gracefully documentation names this two-container pod layout as the case
// that needs it.
func TestGeneratedRunnerStopsGracefully(t *testing.T) {
	worker := generatedWorker("w", "ns")
	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
	if err != nil {
		t.Fatalf("renderGeneratedConfig: %v", err)
	}
	data[commonLibsonnetKey] = stubCommonLibsonnet(false)

	config := evalRenderedJsonnet(t, data, nil, runnerJSONNet)
	servers, ok := config["grpcServers"].([]any)
	if !ok || len(servers) != 1 {
		t.Fatalf("runner grpcServers = %v, want one server", config["grpcServers"])
	}
	if got := servers[0].(map[string]any)["stopGracefully"]; got != true {
		t.Errorf("runner grpcServers[0].stopGracefully = %v, want true", got)
	}
}

// A draining action only survives until kubelet's SIGKILL, so the default grace
// period bounds how long an action can still finish after SIGTERM.
func TestWorkerPodsDefaultToSixtySecondGracePeriod(t *testing.T) {
	worker := generatedWorker("w", "ns")
	if got := buildPodSpec(worker, resolvedConfig{}).TerminationGracePeriodSeconds; got == nil || *got != 60 {
		t.Errorf("default terminationGracePeriodSeconds = %v, want 60", got)
	}

	worker.Spec.Pod.TerminationGracePeriodSeconds = int64Ptr(30)
	if got := buildPodSpec(worker, resolvedConfig{}).TerminationGracePeriodSeconds; got == nil || *got != 30 {
		t.Errorf("explicit terminationGracePeriodSeconds = %v, want 30", got)
	}
}
