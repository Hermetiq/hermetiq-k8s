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

package runnerinstall

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const helperModeEnv = "BB_RUNNER_INSTALLER_TEST_MODE"

var upstreamBytes = []byte("unchanged upstream runner\x00\xff")

func TestMain(m *testing.M) {
	if mode := os.Getenv(helperModeEnv); mode != "" {
		if err := helperInstaller(mode, os.Args[len(os.Args)-1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helperInstaller(mode, destination string) error {
	if mode == "symlink" {
		return os.Symlink("missing-target", filepath.Join(destination, runnerName))
	}
	if err := os.WriteFile(filepath.Join(destination, runnerName), upstreamBytes, 0o555); err != nil {
		return err
	}
	if mode == "missing-marker" {
		return nil
	}
	if err := os.WriteFile(filepath.Join(destination, markerName), nil, 0o444); err != nil {
		return err
	}
	if mode == "failure" {
		return errors.New("upstream installer failed after writing staging files")
	}
	return nil
}

func installerFixture(t *testing.T) (string, string, string) {
	t.Helper()
	upstream, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	destination := filepath.Join(root, "installation with spaces")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(root, launcherName)
	if err := os.WriteFile(launcher, []byte("static network launcher\x00\xff"), 0o555); err != nil {
		t.Fatal(err)
	}
	return upstream, launcher, destination
}

func TestInstallPreservesBothExecutablesAndSupportsRetry(t *testing.T) {
	t.Setenv(helperModeEnv, "success")
	upstream, launcher, destination := installerFixture(t)
	launcherBytes, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Install(t.Context(), upstream, launcher, destination); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string][]byte{runnerName: upstreamBytes, launcherName: launcherBytes, markerName: {}} {
			path := filepath.Join(destination, name)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("installed %s = %q, want %q", name, got, want)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			wantMode := os.FileMode(0o555)
			if name == markerName {
				wantMode = 0o444
			}
			if got := info.Mode().Perm(); got != wantMode {
				t.Errorf("installed %s mode = %o, want %o", name, got, wantMode)
			}
		}
		entries, err := os.ReadDir(destination)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 3 {
			t.Errorf("installation contains %d entries, want only the two binaries and marker", len(entries))
		}
	}
}

func TestInstallFailureRemovesStaleMarkerAndKeepsPriorRunner(t *testing.T) {
	for _, mode := range []string{"failure", "missing-marker", "symlink", "missing-launcher"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(helperModeEnv, mode)
			upstream, launcher, destination := installerFixture(t)
			if err := os.WriteFile(filepath.Join(destination, markerName), nil, 0o444); err != nil {
				t.Fatal(err)
			}
			const previousRunner = "previous runner"
			if err := os.WriteFile(filepath.Join(destination, runnerName), []byte(previousRunner), 0o555); err != nil {
				t.Fatal(err)
			}
			if mode == "missing-launcher" {
				launcher += ".missing"
			}
			if err := Install(t.Context(), upstream, launcher, destination); err == nil {
				t.Fatal("Install succeeded, want failure before publishing")
			}
			if _, err := os.Lstat(filepath.Join(destination, markerName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("installation marker error = %v, want os.ErrNotExist", err)
			}
			got, err := os.ReadFile(filepath.Join(destination, runnerName))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != previousRunner {
				t.Errorf("prior runner = %q, want %q", got, previousRunner)
			}
			entries, err := os.ReadDir(destination)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("failed installation left %d entries, want only the prior runner", len(entries))
			}
		})
	}
}

func TestInstallReplacesDestinationSymlinksWithoutFollowingThem(t *testing.T) {
	t.Setenv(helperModeEnv, "success")
	upstream, launcher, destination := installerFixture(t)
	victim := filepath.Join(t.TempDir(), "unrelated-file")
	const original = "do not overwrite"
	if err := os.WriteFile(victim, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{runnerName, launcherName, markerName} {
		if err := os.Symlink(victim, filepath.Join(destination, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Install(t.Context(), upstream, launcher, destination); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf("unrelated file = %q, want %q", got, original)
	}
}

func TestInstallCancelledDoesNotPublishMarker(t *testing.T) {
	t.Setenv(helperModeEnv, "success")
	upstream, launcher, destination := installerFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Install(ctx, upstream, launcher, destination); !errors.Is(err, context.Canceled) {
		t.Errorf("Install cancelled = %v, want context.Canceled", err)
	}
	if _, err := os.Lstat(filepath.Join(destination, markerName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("installation marker error = %v, want os.ErrNotExist", err)
	}
}

func TestInstallRemovesStagingLeftByAnInterruptedAttempt(t *testing.T) {
	t.Setenv(helperModeEnv, "success")
	upstream, launcher, destination := installerFixture(t)
	stale := filepath.Join(destination, stagingPrefix+"123456")
	if err := os.MkdirAll(filepath.Join(stale, "partial"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, runnerName), []byte("partial runner"), 0o555); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "unrelated-file")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(victim), filepath.Join(destination, stagingPrefix+"link")); err != nil {
		t.Fatal(err)
	}
	if err := Install(t.Context(), upstream, launcher, destination); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{runnerName, launcherName, markerName}; !slices.Equal(names, want) {
		t.Errorf("installation contains %v, want only %v", names, want)
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "keep" {
		t.Errorf("file behind a stale staging symlink = %q, %v; want it untouched", got, err)
	}
}
