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
	"errors"
	"strings"
	"testing"

	"github.com/google/go-jsonnet"
	corev1 "k8s.io/api/core/v1"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// stubCommonLibsonnet is a minimal stand-in for the buildbarn chart's
// common.libsonnet: just the keys the embedded worker-common actually reads.
// withFSAC toggles fileSystemAccessCache, which the chart only emits when
// storage.persistence.fsac.enabled=true — the case the prefetching block must
// tolerate rather than fail evaluation on.
func stubCommonLibsonnet(withFSAC bool) string {
	fsac := ""
	if withFSAC {
		fsac = "  fileSystemAccessCache: { sharding: { shards: { '0': { backend: { grpc: { client: { address: 'storage-0:8981' } } }, weight: 1 } } } },\n"
	}
	return "{\n" +
		"  blobstore: {\n" +
		"    contentAddressableStorage: {\n" +
		"      chunkStorage: { sharding: { shards: { '0': { backend: { grpc: { client: { address: 'storage-0:8981' } } }, weight: 1 } } } },\n" +
		"      chunkMappingStorage: { sharding: { shards: { '0': { backend: { grpc: { client: { address: 'storage-0:8981' } } }, weight: 1 } } } },\n" +
		"    },\n" +
		"    actionCache: { completenessChecking: { backend: { sharding: { shards: { '0': { backend: { grpc: { client: { address: 'storage-0:8981' } } }, weight: 1 } } } }, maximumTotalTreeSizeBytes: 268435456 } },\n" +
		"  },\n" +
		fsac +
		"  portalUrl: 'https://portal.example.com',\n" +
		"  maximumMessageSizeBytes: 10485760,\n" +
		"  global: { diagnosticsHttpServer: { httpServers: [{ listenAddresses: [':9980'], authenticationPolicy: { allow: {} } }], enablePrometheus: true } },\n" +
		"}\n"
}

func virtualWorkerWithPrefetching(pf *bbv1.PrefetchingSpec) *bbv1.RbeWorker {
	concurrency := int32(4)
	return &bbv1.RbeWorker{
		Name: "w", Namespace: "bbdev",
		Spec: bbv1.RbeWorkerSpec{
			Images: bbv1.WorkerImagesSpec{Worker: "w:1", Runner: "r:1", RunnerInstaller: "ri:1"},
			Config: bbv1.WorkerConfigSpec{Generated: &bbv1.GeneratedConfigSpec{
				CommonConfigMapName: "buildbarn-worker-config",
				Concurrency:         &concurrency,
				VirtualBuildDirectory: &bbv1.VirtualBuildDirectorySpec{
					FilePoolPath:             "/storage-worker-cas/file_pool",
					FilePoolSizeBytes:        1 << 35,
					MaximumFilePoolFileCount: 200000,
					MaximumFilePoolSizeBytes: 1 << 34,
				},
				Prefetching: pf,
			}},
		},
	}
}

// evalWorkerJsonnet renders the generated config and evaluates it together with
// a stub common.libsonnet. String assertions cannot catch the failure modes that
// matter here — an unresolved common.fileSystemAccessCache, or a null-deref on
// config.prefetching — because those only surface at evaluation time.
func evalWorkerJsonnet(t *testing.T, worker *bbv1.RbeWorker, withFSAC bool) map[string]any {
	t.Helper()
	data, err := renderGeneratedConfig(worker, workerJSONNet, runnerJSONNet, true)
	if err != nil {
		t.Fatalf("renderGeneratedConfig: %v", err)
	}
	data[commonLibsonnetKey] = stubCommonLibsonnet(withFSAC)
	extVars := map[string]string{"POD_NAME": "pod-1", "NODE_NAME": "node-1"}
	for _, env := range workerContainer(worker, resolvedConfig{}, "/worker", "/storage-worker-cas").Env {
		if env.ValueFrom == nil {
			extVars[env.Name] = env.Value
		}
	}
	return evalRenderedWorkerJsonnet(t, data, extVars)
}

func evalRenderedWorkerJsonnet(t *testing.T, data map[string]string, extVars map[string]string) map[string]any {
	t.Helper()
	return evalRenderedJsonnet(t, data, extVars, workerJSONNet)
}

// evalRenderedJsonnet evaluates data[entry] with every key of data importable by
// name, as in the pod's config volume. It runs go-jsonnet in-process, the
// evaluator Buildbarn binaries use, so the tests run without a jsonnet binary.
func evalRenderedJsonnet(t *testing.T, data map[string]string, extVars map[string]string, entry string) map[string]any {
	t.Helper()
	files := make(map[string]jsonnet.Contents, len(data))
	for name, body := range data {
		files[name] = jsonnet.MakeContents(body)
	}
	vm := jsonnet.MakeVM()
	vm.Importer(&jsonnet.MemoryImporter{Data: files})
	for name, value := range extVars {
		vm.ExtVar(name, value)
	}
	out, err := vm.EvaluateAnonymousSnippet(entry, data[entry])
	if err != nil {
		t.Fatalf("jsonnet eval failed: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("unmarshal jsonnet output: %v\n%s", err, out)
	}
	return cfg
}

func TestGeneratedPrefetchingRendersFSACBlock(t *testing.T) {
	bits := int32(20)
	size := int64(131072)
	cfg := evalWorkerJsonnet(t, virtualWorkerWithPrefetching(&bbv1.PrefetchingSpec{
		BloomFilterBitsPerPath:      &bits,
		BloomFilterMaximumSizeBytes: &size,
	}), true)

	pf, ok := cfg["prefetching"].(map[string]any)
	if !ok {
		t.Fatalf("no prefetching block in evaluated worker config; got keys %v", mapKeys(cfg))
	}
	if got := pf["bloomFilterBitsPerPath"]; got != float64(20) {
		t.Errorf("bloomFilterBitsPerPath = %v, want 20", got)
	}
	if got := pf["bloomFilterMaximumSizeBytes"]; got != float64(131072) {
		t.Errorf("bloomFilterMaximumSizeBytes = %v, want 131072", got)
	}
	// The store must actually resolve out of common.libsonnet, not be an
	// unexpanded reference.
	if _, ok := pf["fileSystemAccessCache"].(map[string]any); !ok {
		t.Errorf("fileSystemAccessCache did not resolve: %#v", pf["fileSystemAccessCache"])
	}
}

func TestGeneratedPrefetchingDefaultsApply(t *testing.T) {
	// An empty block means "on, with the documented defaults" — the CRD defaults
	// are applied by the API server, so the controller must supply them too for
	// objects created before the field existed or via a raw client.
	cfg := evalWorkerJsonnet(t, virtualWorkerWithPrefetching(&bbv1.PrefetchingSpec{}), true)
	pf, ok := cfg["prefetching"].(map[string]any)
	if !ok {
		t.Fatalf("no prefetching block; got keys %v", mapKeys(cfg))
	}
	if got := pf["bloomFilterBitsPerPath"]; got != float64(14) {
		t.Errorf("bloomFilterBitsPerPath = %v, want default 14", got)
	}
	if got := pf["bloomFilterMaximumSizeBytes"]; got != float64(65536) {
		t.Errorf("bloomFilterMaximumSizeBytes = %v, want default 65536", got)
	}
}

func TestGeneratedPrefetchingOmittedWhenNotRequested(t *testing.T) {
	// The config key is always emitted (as null) so worker-common can read
	// config.prefetching without a std.objectHas guard; the rendered Buildbarn
	// config must still carry no prefetching block.
	cfg := evalWorkerJsonnet(t, virtualWorkerWithPrefetching(nil), true)
	if _, ok := cfg["prefetching"]; ok {
		t.Errorf("prefetching block rendered for a pool that did not opt in: %#v", cfg["prefetching"])
	}
}

func TestGeneratedPrefetchingDegradesWithoutFSACInCommon(t *testing.T) {
	// storage.persistence.fsac.enabled=false in the buildbarn chart means no
	// fileSystemAccessCache key. Evaluation must still succeed — a worker that
	// silently runs without prefetching beats one that crash-loops on a config
	// it cannot evaluate.
	cfg := evalWorkerJsonnet(t, virtualWorkerWithPrefetching(&bbv1.PrefetchingSpec{}), false)
	if _, ok := cfg["prefetching"]; ok {
		t.Errorf("prefetching rendered without fileSystemAccessCache in common.libsonnet: %#v", cfg["prefetching"])
	}
}

func TestValidateRejectsPrefetchingOnNativePool(t *testing.T) {
	worker := virtualWorkerWithPrefetching(&bbv1.PrefetchingSpec{})
	worker.Spec.Config.Generated.VirtualBuildDirectory = nil

	err := validateRbeWorkerSpec(worker, SpecPolicy{})
	if err == nil {
		t.Fatal("validateRbeWorkerSpec accepted prefetching on a native build directory")
	}
	if !strings.Contains(err.Error(), "virtualBuildDirectory") {
		t.Errorf("error should name the missing requirement: %v", err)
	}
	var notReady *configNotReadyError
	if !errors.As(err, &notReady) || notReady.reason != reasonSpecInvalid {
		t.Errorf("want reason %q, got %v", reasonSpecInvalid, err)
	}

	// The same pool WITH a virtual build directory must validate.
	worker = virtualWorkerWithPrefetching(&bbv1.PrefetchingSpec{})
	if err := validateRbeWorkerSpec(worker, SpecPolicy{}); err != nil {
		t.Fatalf("validateRbeWorkerSpec rejected a valid virtual+prefetching pool: %v", err)
	}
}

// TestGeneratedPrefetchingHonorsUserWorkerCommon guards the seam that made FSAC
// unreachable before this change: a pool may project the buildbarn chart's own
// worker-common.libsonnet instead of the embedded one, and the config JSON has to
// carry the prefetching key for that file to read.
func TestGeneratedPrefetchingKeyPresentInConfigJSON(t *testing.T) {
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.CommonItems = []corev1.KeyToPath{
		{Key: "common.libsonnet", Path: "common.libsonnet"},
		{Key: "worker-common.libsonnet", Path: "worker-common.libsonnet"},
	}
	got, err := generatedWorkerConfigJSON(worker)
	if err != nil {
		t.Fatalf("generatedWorkerConfigJSON: %v", err)
	}
	if !strings.Contains(got, `"prefetching"`) {
		t.Errorf("config JSON omits the prefetching key, so a chart-supplied worker-common cannot read it:\n%s", got)
	}
}

func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
