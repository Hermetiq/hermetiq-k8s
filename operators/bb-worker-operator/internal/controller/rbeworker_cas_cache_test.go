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

// evalLocalCAS evaluates the worker Jsonnet and returns
// blobstore.contentAddressableStorage.chunkStorage.readCaching.fast.local.
func evalLocalCAS(t *testing.T, worker *bbv1.RbeWorker) map[string]any {
	t.Helper()
	cfg := evalWorkerJsonnet(t, worker, false)
	blobstore, _ := cfg["blobstore"].(map[string]any)
	cas, _ := blobstore["contentAddressableStorage"].(map[string]any)
	chunkStorage, _ := cas["chunkStorage"].(map[string]any)
	readCaching, _ := chunkStorage["readCaching"].(map[string]any)
	fast, _ := readCaching["fast"].(map[string]any)
	local, ok := fast["local"].(map[string]any)
	if !ok {
		t.Fatalf("chunkStorage.readCaching.fast has no local block: %#v", cfg["blobstore"])
	}
	return local
}

func TestGeneratedCASCacheDefaultsAndOmitsConfigKey(t *testing.T) {
	worker := nativeWorker(nil)
	configJSON, err := generatedWorkerConfigJSON(worker)
	if err != nil {
		t.Fatalf("generatedWorkerConfigJSON: %v", err)
	}
	if strings.Contains(configJSON, "casCache") {
		t.Errorf("default pool config JSON carries casCache:\n%s", configJSON)
	}

	local := evalLocalCAS(t, worker)
	klm, _ := local["keyLocationMap"].(map[string]any)
	onBlockDevice, _ := klm["onBlockDevice"].(map[string]any)
	klmFile, _ := onBlockDevice["file"].(map[string]any)
	if got := klmFile["sizeBytes"]; got != float64(1024*1024*1024) {
		t.Errorf("keyLocationMap sizeBytes = %v, want %d", got, 1024*1024*1024)
	}
	if got := klm["maximumGetAttempts"]; got != float64(16) {
		t.Errorf("maximumGetAttempts = %v, want 16", got)
	}
	if got := klm["maximumPutAttempts"]; got != float64(64) {
		t.Errorf("maximumPutAttempts = %v, want 64", got)
	}

	blocksOnBlockDevice, _ := local["blocksOnBlockDevice"].(map[string]any)
	source, _ := blocksOnBlockDevice["source"].(map[string]any)
	blocksFile, _ := source["file"].(map[string]any)
	if got := blocksFile["sizeBytes"]; got != float64(16*1024*1024*1024) {
		t.Errorf("blocks sizeBytes = %v, want %d", got, 16*1024*1024*1024)
	}
}

func TestGeneratedCASCacheRendersCustomLimits(t *testing.T) {
	klmBytes := int64(2 * 1024 * 1024 * 1024)
	getAttempts := int32(24)
	putAttempts := int32(96)
	blocksBytes := int64(32 * 1024 * 1024 * 1024)

	worker := nativeWorker(nil)
	worker.Spec.Config.Generated.CASCache = &bbv1.CASCacheSpec{
		KeyLocationMapSizeBytes:          &klmBytes,
		KeyLocationMapMaximumGetAttempts: &getAttempts,
		KeyLocationMapMaximumPutAttempts: &putAttempts,
		BlocksSizeBytes:                  &blocksBytes,
	}

	local := evalLocalCAS(t, worker)
	klm, _ := local["keyLocationMap"].(map[string]any)
	onBlockDevice, _ := klm["onBlockDevice"].(map[string]any)
	klmFile, _ := onBlockDevice["file"].(map[string]any)
	if got := klmFile["sizeBytes"]; got != float64(klmBytes) {
		t.Errorf("keyLocationMap sizeBytes = %v, want %d", got, klmBytes)
	}
	if got := klm["maximumGetAttempts"]; got != float64(getAttempts) {
		t.Errorf("maximumGetAttempts = %v, want %d", got, getAttempts)
	}
	if got := klm["maximumPutAttempts"]; got != float64(putAttempts) {
		t.Errorf("maximumPutAttempts = %v, want %d", got, putAttempts)
	}

	blocksOnBlockDevice, _ := local["blocksOnBlockDevice"].(map[string]any)
	source, _ := blocksOnBlockDevice["source"].(map[string]any)
	blocksFile, _ := source["file"].(map[string]any)
	if got := blocksFile["sizeBytes"]; got != float64(blocksBytes) {
		t.Errorf("blocks sizeBytes = %v, want %d", got, blocksBytes)
	}

	// Setting one field leaves the others at their defaults.
	worker = nativeWorker(nil)
	worker.Spec.Config.Generated.CASCache = &bbv1.CASCacheSpec{
		KeyLocationMapSizeBytes: &klmBytes,
	}
	local = evalLocalCAS(t, worker)
	klm, _ = local["keyLocationMap"].(map[string]any)
	onBlockDevice, _ = klm["onBlockDevice"].(map[string]any)
	klmFile, _ = onBlockDevice["file"].(map[string]any)
	if got := klmFile["sizeBytes"]; got != float64(klmBytes) {
		t.Errorf("keyLocationMap sizeBytes = %v, want %d", got, klmBytes)
	}
	if got := klm["maximumGetAttempts"]; got != float64(16) {
		t.Errorf("maximumGetAttempts = %v, want default 16", got)
	}
	if got := klm["maximumPutAttempts"]; got != float64(64) {
		t.Errorf("maximumPutAttempts = %v, want default 64", got)
	}
	blocksOnBlockDevice, _ = local["blocksOnBlockDevice"].(map[string]any)
	source, _ = blocksOnBlockDevice["source"].(map[string]any)
	blocksFile, _ = source["file"].(map[string]any)
	if got := blocksFile["sizeBytes"]; got != float64(16*1024*1024*1024) {
		t.Errorf("blocks sizeBytes = %v, want default %d", got, 16*1024*1024*1024)
	}
}
