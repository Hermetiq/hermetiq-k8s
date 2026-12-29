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

// Package runnerinstall installs the upstream runner and the network launcher
// into the volume shared with the runner container.
package runnerinstall

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	runnerName    = "bb_runner"
	launcherName  = "bb_runner_network"
	markerName    = "installed"
	stagingPrefix = ".bb-runner-install-"
)

// Install runs the original Buildbarn installer in a private staging directory
// and installs its unchanged runner together with launcherPath. It publishes the
// installed marker only after both executables are in place. The destination
// must already exist and be writable by the calling user; root is not required.
func Install(ctx context.Context, upstreamPath, launcherPath, destination string) (retErr error) {
	markerPath := filepath.Join(destination, markerName)
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove previous installation marker: %w", err)
	}
	if err := removeStaleStaging(destination); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(destination, stagingPrefix+"*")
	if err != nil {
		return fmt.Errorf("create installation staging directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(staging); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("remove installation staging directory: %w", err))
		}
	}()

	command := exec.CommandContext(ctx, upstreamPath, staging)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("run upstream runner installer: %w", err)
	}
	if err := validateFile(filepath.Join(staging, runnerName)); err != nil {
		return fmt.Errorf("validate upstream runner: %w", err)
	}
	if err := validateFile(filepath.Join(staging, markerName)); err != nil {
		return fmt.Errorf("validate upstream installation marker: %w", err)
	}
	if err := os.Chmod(filepath.Join(staging, runnerName), 0o555); err != nil {
		return fmt.Errorf("set runner permissions: %w", err)
	}
	if err := copyExecutable(launcherPath, filepath.Join(staging, launcherName)); err != nil {
		return fmt.Errorf("stage network launcher: %w", err)
	}
	if err := os.Chmod(filepath.Join(staging, markerName), 0o444); err != nil {
		return fmt.Errorf("set installation marker permissions: %w", err)
	}
	for _, name := range []string{runnerName, launcherName, markerName} {
		if err := os.Rename(filepath.Join(staging, name), filepath.Join(destination, name)); err != nil {
			return fmt.Errorf("publish %s: %w", name, err)
		}
	}
	return nil
}

// removeStaleStaging removes staging directories that an interrupted earlier
// attempt left behind, for example after the init container was killed. The
// volume outlives container restarts, so they would otherwise accumulate.
func removeStaleStaging(destination string) error {
	entries, err := os.ReadDir(destination)
	if err != nil {
		return fmt.Errorf("read installation directory: %w", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), stagingPrefix) {
			// RemoveAll does not follow a symlink; it removes the link.
			if err := os.RemoveAll(filepath.Join(destination, entry.Name())); err != nil {
				return fmt.Errorf("remove stale installation staging directory: %w", err)
			}
		}
	}
	return nil
}

func validateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

func copyExecutable(source, destination string) (retErr error) {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, input.Close()) }()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", source)
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o555)
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, output.Close()) }()
	if _, err := io.Copy(output, input); err != nil {
		return err
	}
	return output.Chmod(0o555)
}
