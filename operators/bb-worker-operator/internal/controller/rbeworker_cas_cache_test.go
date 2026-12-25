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
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/yaml"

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

func localCASFileSize(t *testing.T, local map[string]any, fields ...string) int64 {
	t.Helper()
	n, found, err := unstructured.NestedFloat64(local, fields...)
	if err != nil || !found || n <= 0 {
		t.Fatalf("invalid rendered %s: %v (found %t, error %v)", strings.Join(fields, "."), n, found, err)
	}
	return int64(n)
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
	if got := localCASFileSize(t, local, "keyLocationMap", "onBlockDevice", "file", "sizeBytes"); got != 1024*1024*1024 {
		t.Errorf("keyLocationMap sizeBytes = %v, want %d", got, 1024*1024*1024)
	}
	if got := klm["maximumGetAttempts"]; got != float64(16) {
		t.Errorf("maximumGetAttempts = %v, want 16", got)
	}
	if got := klm["maximumPutAttempts"]; got != float64(64) {
		t.Errorf("maximumPutAttempts = %v, want 64", got)
	}

	if got := localCASFileSize(t, local, "blocksOnBlockDevice", "source", "file", "sizeBytes"); got != 16*1024*1024*1024 {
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
	if got := localCASFileSize(t, local, "keyLocationMap", "onBlockDevice", "file", "sizeBytes"); got != klmBytes {
		t.Errorf("keyLocationMap sizeBytes = %v, want %d", got, klmBytes)
	}
	if got := klm["maximumGetAttempts"]; got != float64(getAttempts) {
		t.Errorf("maximumGetAttempts = %v, want %d", got, getAttempts)
	}
	if got := klm["maximumPutAttempts"]; got != float64(putAttempts) {
		t.Errorf("maximumPutAttempts = %v, want %d", got, putAttempts)
	}

	if got := localCASFileSize(t, local, "blocksOnBlockDevice", "source", "file", "sizeBytes"); got != blocksBytes {
		t.Errorf("blocks sizeBytes = %v, want %d", got, blocksBytes)
	}

	// Setting one field leaves the others at their defaults.
	worker = nativeWorker(nil)
	worker.Spec.Config.Generated.CASCache = &bbv1.CASCacheSpec{
		KeyLocationMapSizeBytes: &klmBytes,
	}
	local = evalLocalCAS(t, worker)
	klm, _ = local["keyLocationMap"].(map[string]any)
	if got := localCASFileSize(t, local, "keyLocationMap", "onBlockDevice", "file", "sizeBytes"); got != klmBytes {
		t.Errorf("keyLocationMap sizeBytes = %v, want %d", got, klmBytes)
	}
	if got := klm["maximumGetAttempts"]; got != float64(16) {
		t.Errorf("maximumGetAttempts = %v, want default 16", got)
	}
	if got := klm["maximumPutAttempts"]; got != float64(64) {
		t.Errorf("maximumPutAttempts = %v, want default 64", got)
	}
	if got := localCASFileSize(t, local, "blocksOnBlockDevice", "source", "file", "sizeBytes"); got != 16*1024*1024*1024 {
		t.Errorf("blocks sizeBytes = %v, want default %d", got, 16*1024*1024*1024)
	}
}

// Size the shipped pools against the rendered CAS, so changes to either
// Jsonnet defaults or per-pool overrides exercise the same storage budget.
func TestWorkerManifestStorageHeadroom(t *testing.T) {
	manifests := os.DirFS("../../../../custom-values/rbeworkers")
	checked := 0
	err := fs.WalkDir(manifests, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || path.Ext(name) != ".yaml" {
			return nil
		}
		data, err := fs.ReadFile(manifests, name)
		if err != nil {
			return err
		}
		decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
		for {
			var worker bbv1.RbeWorker
			if err := decoder.Decode(&worker); err == io.EOF {
				return nil
			} else if err != nil {
				return fmt.Errorf("decode %s: %w", name, err)
			}
			generated := worker.Spec.Config.Generated
			limit, capped := worker.Spec.Worker.Resources.Limits[corev1.ResourceEphemeralStorage]
			if worker.Kind != "RbeWorker" || !capped || generated == nil || generated.VirtualBuildDirectory == nil {
				continue
			}
			pool := generated.VirtualBuildDirectory
			if !strings.HasPrefix(path.Clean(pool.FilePoolPath), casStorageMountPath(&worker)+"/") {
				continue
			}
			checked++
			t.Run(worker.Name, func(t *testing.T) {
				local := evalLocalCAS(t, &worker)
				index := localCASFileSize(t, local, "keyLocationMap", "onBlockDevice", "file", "sizeBytes")
				blocks := localCASFileSize(t, local, "blocksOnBlockDevice", "source", "file", "sizeBytes")
				// Each worker thread gets its own maximumFilePoolSizeBytes quota.
				// Together they can fill the shared filePoolSizeBytes backing file.
				// Reserve space for logs, writable layers and scratch files.
				const headroom = 2 << 30
				if want := blocks + index + pool.FilePoolSizeBytes + headroom; limit.Value() < want {
					t.Errorf("%s: ephemeral-storage limit %s needs at least %s for CAS, file pool and 2 GiB headroom",
						name, limit.String(), resource.NewQuantity(want, resource.BinarySI))
				}
			})
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no storage-limited worker manifests with a colocated file pool found")
	}
}
