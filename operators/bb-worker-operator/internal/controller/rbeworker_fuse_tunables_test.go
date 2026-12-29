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
	"reflect"
	"strings"
	"testing"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	bdiMaxRatio    = "max_ratio"
	bdiStrictLimit = "strict_limit"
	// maxRatioValueError is the message for a max_ratio entry whose value is not
	// an unsigned integer.
	maxRatioValueError = `["max_ratio"] must be an unsigned integer`
)

// evalFUSEMount evaluates the worker Jsonnet and returns
// buildDirectories[0].virtual.mount.fuse.
func evalFUSEMount(t *testing.T, worker *bbv1.RbeWorker) map[string]any {
	t.Helper()
	cfg := evalWorkerJsonnet(t, worker, false)
	buildDirs, ok := cfg["buildDirectories"].([]any)
	if !ok || len(buildDirs) != 1 {
		t.Fatalf("buildDirectories = %#v", cfg["buildDirectories"])
	}
	virtual, ok := buildDirs[0].(map[string]any)["virtual"].(map[string]any)
	if !ok {
		t.Fatalf("buildDirectories[0] has no virtual block: %#v", buildDirs[0])
	}
	mount, _ := virtual["mount"].(map[string]any)
	fuse, ok := mount["fuse"].(map[string]any)
	if !ok {
		t.Fatalf("virtual.mount has no fuse block: %#v", virtual["mount"])
	}
	return fuse
}

func TestGeneratedFUSEKernelTunablesOmittedByDefault(t *testing.T) {
	// A pool that sets neither tunable must render the mount config earlier
	// operators rendered, both in the config JSON and in the evaluated Jsonnet.
	worker := virtualWorkerWithPrefetching(nil)
	configJSON, err := generatedWorkerConfigJSON(worker)
	if err != nil {
		t.Fatalf("generatedWorkerConfigJSON: %v", err)
	}
	for _, key := range []string{"maximumBackgroundTasks", "linuxBackingDevInfoTunables"} {
		if strings.Contains(configJSON, key) {
			t.Errorf("config JSON carries %s although the pool did not set it:\n%s", key, configJSON)
		}
	}

	fuse := evalFUSEMount(t, worker)
	for _, key := range []string{"maximumBackgroundTasks", "linuxBackingDevInfoTunables"} {
		if _, ok := fuse[key]; ok {
			t.Errorf("fuse block carries %s although the pool did not set it: %#v", key, fuse)
		}
	}
	if got := fuse["mountMethod"]; got != "DIRECT" {
		t.Errorf("mountMethod = %v, want DIRECT", got)
	}
}

func TestGeneratedFUSEKernelTunablesRender(t *testing.T) {
	maxBackground := int32(1664)
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.VirtualBuildDirectory.FUSE = bbv1.VirtualBuildDirectoryFUSESpec{
		MaximumBackgroundTasks:      &maxBackground,
		LinuxBackingDevInfoTunables: map[string]string{bdiMaxRatio: "10", bdiStrictLimit: "0"},
	}

	fuse := evalFUSEMount(t, worker)
	if got := fuse["maximumBackgroundTasks"]; got != float64(maxBackground) {
		t.Errorf("maximumBackgroundTasks = %v, want %d", got, maxBackground)
	}
	want := map[string]any{bdiMaxRatio: "10", bdiStrictLimit: "0"}
	if got := fuse["linuxBackingDevInfoTunables"]; !reflect.DeepEqual(got, want) {
		t.Errorf("linuxBackingDevInfoTunables = %#v, want %#v", got, want)
	}
	// Setting the tunables must not disturb the existing mount settings.
	if got := fuse["directoryEntryValidity"]; got != "300s" {
		t.Errorf("directoryEntryValidity = %v, want 300s", got)
	}
	if got := fuse["allowOther"]; got != true {
		t.Errorf("allowOther = %v, want true", got)
	}
}

func TestGeneratedFUSEKernelTunablesRenderIndependently(t *testing.T) {
	// Each tunable renders without the other.
	maxBackground := int32(256)
	worker := virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.VirtualBuildDirectory.FUSE.MaximumBackgroundTasks = &maxBackground
	fuse := evalFUSEMount(t, worker)
	if got := fuse["maximumBackgroundTasks"]; got != float64(maxBackground) {
		t.Errorf("maximumBackgroundTasks = %v, want %d", got, maxBackground)
	}
	if _, ok := fuse["linuxBackingDevInfoTunables"]; ok {
		t.Errorf("linuxBackingDevInfoTunables rendered without being set: %#v", fuse)
	}

	worker = virtualWorkerWithPrefetching(nil)
	worker.Spec.Config.Generated.VirtualBuildDirectory.FUSE.LinuxBackingDevInfoTunables = map[string]string{bdiMaxRatio: "10"}
	fuse = evalFUSEMount(t, worker)
	if _, ok := fuse["maximumBackgroundTasks"]; ok {
		t.Errorf("maximumBackgroundTasks rendered without being set: %#v", fuse)
	}
	if got := fuse["linuxBackingDevInfoTunables"]; !reflect.DeepEqual(got, map[string]any{bdiMaxRatio: "10"}) {
		t.Errorf("linuxBackingDevInfoTunables = %#v", got)
	}
}

func TestValidateLinuxBackingDevInfoTunables(t *testing.T) {
	tests := []struct {
		name      string
		tunables  map[string]string
		wantError string
	}{
		{name: "unset"},
		{name: "documented values", tunables: map[string]string{bdiMaxRatio: "10", bdiStrictLimit: "0"}},
		{name: "path traversal in name", tunables: map[string]string{"../max_ratio": "10"}, wantError: `key "../max_ratio"`},
		{name: "nested path in name", tunables: map[string]string{"power/control": "1"}, wantError: `key "power/control"`},
		{name: "empty name", tunables: map[string]string{"": "10"}, wantError: `key ""`},
		{name: "uppercase name", tunables: map[string]string{"Max_Ratio": "10"}, wantError: `key "Max_Ratio"`},
		{name: "empty value", tunables: map[string]string{bdiMaxRatio: ""}, wantError: maxRatioValueError},
		{name: "non-numeric value", tunables: map[string]string{bdiMaxRatio: "ten"}, wantError: maxRatioValueError},
		{name: "negative value", tunables: map[string]string{bdiMaxRatio: "-1"}, wantError: maxRatioValueError},
		{name: "value with newline", tunables: map[string]string{bdiMaxRatio: "10\n"}, wantError: maxRatioValueError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			worker := virtualWorkerWithPrefetching(nil)
			worker.Spec.Config.Generated.VirtualBuildDirectory.FUSE.LinuxBackingDevInfoTunables = tt.tunables

			err := validateRbeWorkerSpec(worker, SpecPolicy{})
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("validateRbeWorkerSpec rejected valid tunables: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateRbeWorkerSpec accepted %#v", tt.tunables)
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Errorf("error %q does not contain %q", err, tt.wantError)
			}
			var notReady *configNotReadyError
			if !errors.As(err, &notReady) || notReady.reason != reasonSpecInvalid {
				t.Errorf("want reason %q, got %v", reasonSpecInvalid, err)
			}
		})
	}
}
