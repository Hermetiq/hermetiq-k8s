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

package main

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestRunInstallsFromTheImagePaths(t *testing.T) {
	for _, tt := range []struct {
		args            []string
		wantDestination string
	}{
		{nil, "/bb"},
		{[]string{"/custom/bb"}, "/custom/bb"},
	} {
		var got []string
		err := run(t.Context(), tt.args, func(_ context.Context, upstream, launcher, destination string) error {
			got = []string{upstream, launcher, destination}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"/app/bb_runner_installer", "/app/bb_runner_network", tt.wantDestination}
		if !slices.Equal(got, want) {
			t.Errorf("run(%q) installed %q, want %q", tt.args, got, want)
		}
	}
}

func TestRunRejectsExtraArgumentsAndReportsInstallFailure(t *testing.T) {
	called := false
	if err := run(t.Context(), []string{"/a", "/b"}, func(context.Context, string, string, string) error {
		called = true
		return nil
	}); err == nil || called {
		t.Errorf("run with two destinations = %v (install called: %t), want a usage error before installing", err, called)
	}
	failure := errors.New("upstream installer failed")
	fail := func(context.Context, string, string, string) error { return failure }
	if err := run(t.Context(), nil, fail); !errors.Is(err, failure) {
		t.Errorf("run = %v, want the install error", err)
	}
}
