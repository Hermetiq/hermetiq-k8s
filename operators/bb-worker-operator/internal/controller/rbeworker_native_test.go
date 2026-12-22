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
	"strings"
	"testing"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

// nativeWorker is a generated-config pool without a virtual build directory,
// which the template renders as a native build directory.
func nativeWorker(nbd *bbv1.NativeBuildDirectorySpec) *bbv1.RbeWorker {
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.VirtualBuildDirectory = nil
	worker.Spec.Config.Generated.NativeBuildDirectory = nbd
	return worker
}

// evalNativeCache evaluates the worker Jsonnet and returns
// buildDirectories[0].native, failing if the pool did not render natively.
func evalNativeCache(t *testing.T, worker *bbv1.RbeWorker) map[string]any {
	t.Helper()
	cfg := evalWorkerJsonnet(t, worker, false)
	buildDirs, ok := cfg["buildDirectories"].([]any)
	if !ok || len(buildDirs) != 1 {
		t.Fatalf("buildDirectories = %#v", cfg["buildDirectories"])
	}
	native, ok := buildDirs[0].(map[string]any)["native"].(map[string]any)
	if !ok {
		t.Fatalf("buildDirectories[0] has no native block: %#v", buildDirs[0])
	}
	return native
}

func TestGeneratedNativeBuildDirectoryKeepsDefaultCacheLimits(t *testing.T) {
	// A native pool that doesn't set nativeBuildDirectory must render the limits
	// the template hardcoded before the field existed.
	native := evalNativeCache(t, nativeWorker(nil))
	if got := native["maximumCacheFileCount"]; got != float64(100000) {
		t.Errorf("maximumCacheFileCount = %v, want 100000", got)
	}
	if got := native["maximumCacheSizeBytes"]; got != float64(5*1024*1024*1024) {
		t.Errorf("maximumCacheSizeBytes = %v, want %d", got, 5*1024*1024*1024)
	}
	if got := native["cacheReplacementPolicy"]; got != "LEAST_RECENTLY_USED" {
		t.Errorf("cacheReplacementPolicy = %v, want LEAST_RECENTLY_USED", got)
	}
}

func TestGeneratedNativeBuildDirectoryRendersCacheLimits(t *testing.T) {
	files := int64(1500000)
	sizeBytes := int64(60) << 30
	native := evalNativeCache(t, nativeWorker(&bbv1.NativeBuildDirectorySpec{
		MaximumCacheFileCount: &files,
		MaximumCacheSizeBytes: &sizeBytes,
	}))
	if got := native["maximumCacheFileCount"]; got != float64(files) {
		t.Errorf("maximumCacheFileCount = %v, want %d", got, files)
	}
	if got := native["maximumCacheSizeBytes"]; got != float64(sizeBytes) {
		t.Errorf("maximumCacheSizeBytes = %v, want %d", got, sizeBytes)
	}

	// Setting one limit leaves the other at its default.
	native = evalNativeCache(t, nativeWorker(&bbv1.NativeBuildDirectorySpec{MaximumCacheFileCount: &files}))
	if got := native["maximumCacheSizeBytes"]; got != float64(5*1024*1024*1024) {
		t.Errorf("maximumCacheSizeBytes = %v, want the default %d", got, 5*1024*1024*1024)
	}
}

func TestGeneratedNativeBuildDirectoryKeyAbsentOnVirtualPool(t *testing.T) {
	// A virtual pool's rendered config must not gain the key, so virtual pools
	// render the same config JSON as before the field existed.
	configJSON, err := generatedWorkerConfigJSON(virtualWorkerWithPrefetching(nil))
	if err != nil {
		t.Fatalf("generatedWorkerConfigJSON: %v", err)
	}
	if strings.Contains(configJSON, "nativeBuildDirectory") {
		t.Errorf("virtual pool config JSON carries nativeBuildDirectory:\n%s", configJSON)
	}
	cfg := evalWorkerJsonnet(t, virtualWorkerWithPrefetching(nil), false)
	buildDirs := cfg["buildDirectories"].([]any)
	if _, ok := buildDirs[0].(map[string]any)["virtual"]; !ok {
		t.Errorf("virtual pool did not render a virtual build directory: %#v", buildDirs[0])
	}
}

func TestValidateRejectsNativeBuildDirectoryOnVirtualPool(t *testing.T) {
	files := int64(1500000)
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.NativeBuildDirectory = &bbv1.NativeBuildDirectorySpec{MaximumCacheFileCount: &files}

	err := validateRbeWorkerSpec(worker, SpecPolicy{})
	if err == nil {
		t.Fatal("validateRbeWorkerSpec accepted nativeBuildDirectory alongside virtualBuildDirectory")
	}
	if !strings.Contains(err.Error(), "nativeBuildDirectory") || !strings.Contains(err.Error(), "virtualBuildDirectory") {
		t.Errorf("error should name both fields: %v", err)
	}
	var notReady *configNotReadyError
	if !errors.As(err, &notReady) || notReady.reason != reasonSpecInvalid {
		t.Errorf("want reason %q, got %v", reasonSpecInvalid, err)
	}

	// The same limits on a native pool must validate.
	if err := validateRbeWorkerSpec(nativeWorker(&bbv1.NativeBuildDirectorySpec{MaximumCacheFileCount: &files}), SpecPolicy{}); err != nil {
		t.Fatalf("validateRbeWorkerSpec rejected a valid native pool: %v", err)
	}
}
