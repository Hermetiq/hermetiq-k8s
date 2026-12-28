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

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// renderGeneratedConfig embeds the built-in buildbarn-worker-v1
// worker-common.libsonnet only when the caller asks it to. When a user overrides
// it (supplying their own via commonItems), the built-in must be omitted so the
// two do not collide in the pod's projected volume — while the generated
// worker/runner Jsonnet still imports worker-common.libsonnet from the user's copy.
func TestRenderGeneratedConfigWorkerCommonOverride(t *testing.T) {
	worker := &bbv1.RbeWorker{
		Spec: bbv1.RbeWorkerSpec{
			Config: bbv1.WorkerConfigSpec{Generated: &bbv1.GeneratedConfigSpec{}},
		},
	}
	const workerKey, runnerKey = "worker-x.jsonnet", "runner-x.jsonnet"
	wantImport := "import '" + generatedWorkerCommonKey + "'"

	t.Run("embed built-in default", func(t *testing.T) {
		data, err := renderGeneratedConfig(worker, workerKey, runnerKey, true)
		if err != nil {
			t.Fatalf("renderGeneratedConfig: %v", err)
		}
		if _, ok := data[generatedWorkerCommonKey]; !ok {
			t.Errorf("expected built-in %q to be embedded", generatedWorkerCommonKey)
		}
		if !strings.Contains(data[workerKey], wantImport) {
			t.Errorf("worker Jsonnet should import %q", generatedWorkerCommonKey)
		}
		if !strings.Contains(data[runnerKey], wantImport) {
			t.Errorf("runner Jsonnet should import %q", generatedWorkerCommonKey)
		}
	})

	t.Run("omit when user overrides", func(t *testing.T) {
		data, err := renderGeneratedConfig(worker, workerKey, runnerKey, false)
		if err != nil {
			t.Fatalf("renderGeneratedConfig: %v", err)
		}
		if _, ok := data[generatedWorkerCommonKey]; ok {
			t.Errorf("built-in %q must be omitted so the user's copy wins", generatedWorkerCommonKey)
		}
		// The worker/runner Jsonnet is still emitted and still imports the file
		// (now resolved to the user's copy from the common ConfigMap).
		if _, ok := data[workerKey]; !ok {
			t.Errorf("worker Jsonnet %q missing", workerKey)
		}
		if !strings.Contains(data[workerKey], wantImport) {
			t.Errorf("worker Jsonnet should still import %q", generatedWorkerCommonKey)
		}
	})
}
