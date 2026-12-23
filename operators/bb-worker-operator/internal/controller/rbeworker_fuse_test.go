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
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Exercise the actual FUSE cleanup shell command without requiring privileged
// host mounts.
func TestFuseCleanupOnSignal(t *testing.T) {
	const (
		mountPath = "/worker's custom path"
		buildPath = mountPath + "/build"
	)

	for _, tc := range []struct {
		name       string
		signal     syscall.Signal
		fail       bool
		wantExit   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "SIGTERM success",
			signal:     syscall.SIGTERM,
			wantExit:   0,
			wantStdout: "Unmounting FUSE build directory: " + buildPath + "\nUnmounted FUSE build directory: " + buildPath + "\n",
		},
		{
			name:       "SIGINT success",
			signal:     syscall.SIGINT,
			wantExit:   0,
			wantStdout: "Unmounting FUSE build directory: " + buildPath + "\nUnmounted FUSE build directory: " + buildPath + "\n",
		},
		{
			name:       "SIGTERM failure",
			signal:     syscall.SIGTERM,
			fail:       true,
			wantExit:   1,
			wantStdout: "Unmounting FUSE build directory: " + buildPath + "\n",
			wantStderr: "Failed to unmount FUSE build directory: " + buildPath + "\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "unmount")
			ready := filepath.Join(dir, "ready")
			// Append to $MARKER and re-signal the parent shell during umount so a
			// missing `trap '' TERM INT` would re-enter cleanup and duplicate args.
			script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$MARKER\"\nkill -TERM \"$PPID\" 2>/dev/null || true\nkill -INT \"$PPID\" 2>/dev/null || true\n"
			if tc.fail {
				script += "exit 1\n"
			}
			if err := os.WriteFile(filepath.Join(dir, "umount"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			// Readiness confirms the shell installed its trap and started the background sleep.
			if err := os.WriteFile(filepath.Join(dir, "sleep"), []byte("#!/bin/sh\n: > \"$READY\"\nexec /bin/sleep 30 </dev/null >/dev/null 2>&1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			container := fuseCleanupContainer(generatedWorker("w", "ns"), mountPath)
			if container.Lifecycle != nil {
				t.Fatal("cleanup must not run in preStop")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, container.Command[0], container.Command[1:]...)
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "MARKER="+marker, "READY="+ready)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			for {
				if _, err := os.Stat(ready); err == nil {
					break
				}
				if ctx.Err() != nil {
					_ = cmd.Wait()
					t.Fatal("cleanup did not become ready")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("unmounted before termination signal")
			}
			if err := cmd.Process.Signal(tc.signal); err != nil {
				t.Fatal(err)
			}
			err := cmd.Wait()
			if (err != nil) != tc.fail || ctx.Err() != nil || cmd.ProcessState.ExitCode() != tc.wantExit {
				t.Fatalf("exit = %v (code %d, want %d), context = %v, stdout = %q, stderr = %q",
					err, cmd.ProcessState.ExitCode(), tc.wantExit, ctx.Err(), stdout.String(), stderr.String())
			}
			args, err := os.ReadFile(marker)
			if err != nil || string(args) != "-l\n"+buildPath+"\n" {
				t.Fatalf("unmount arguments = %q, error = %v", args, err)
			}
			if stdout.String() != tc.wantStdout {
				t.Fatalf("stdout = %q, want %q", stdout.String(), tc.wantStdout)
			}
			if stderr.String() != tc.wantStderr {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestFuseCleanupContainerDefaults(t *testing.T) {
	worker := generatedWorker("w", "ns")
	worker.Spec.Images.VolumeInit = ""

	container := fuseCleanupContainer(worker, "")
	if container.Image != "busybox:1.31.1-uclibc" {
		t.Fatalf("default image = %q, want busybox:1.31.1-uclibc", container.Image)
	}
	if len(container.Command) != 5 || container.Command[4] != "/worker/build" {
		t.Fatalf("default command = %q, want build directory /worker/build", container.Command)
	}
	if len(container.VolumeMounts) != 1 || container.VolumeMounts[0].MountPath != "/worker" {
		t.Fatalf("default volumeMounts = %+v, want mountPath /worker", container.VolumeMounts)
	}

	worker.Spec.Images.VolumeInit = "registry.example.com/busybox:custom"
	if got := fuseCleanupContainer(worker, "/custom").Image; got != "registry.example.com/busybox:custom" {
		t.Fatalf("custom image = %q, want registry.example.com/busybox:custom", got)
	}
}
