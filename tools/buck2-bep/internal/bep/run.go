package bep

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	buildpb "google.golang.org/genproto/googleapis/devtools/build/v1"
)

// outputGrace is how long to wait for the build's output to end after the
// build has exited. A background process it left behind, such as a build
// daemon, can keep the pipe open.
const outputGrace = 5 * time.Second

// Run runs the build command args, with env added to the environment, and
// returns its exit code. If opts names a Build Event Service, it also reports
// the build there; a service that can't be reached never fails the build.
func Run(ctx context.Context, opts *Options, tool Tool, inv *Invocation, args, env []string) int {
	var rep *reporter
	if opts.BESBackend != "" {
		r, err := newReporter(ctx, opts, tool, inv)
		if err != nil {
			log.Printf("BES disabled: %v", err)
		} else {
			rep = r
			defer rep.close()
			if opts.ResultsURL != "" {
				log.Printf("results at %s%s", opts.ResultsURL, inv.ID)
			}
		}
	}
	return runBuild(ctx, args, env, inv, rep)
}

// runBuild runs the command and, when rep is non-nil, reports it.
func runBuild(ctx context.Context, args, env []string, inv *Invocation, rep *reporter) int {
	if rep != nil {
		var cleanup func()
		args, cleanup = rep.tool.Prepare(args)
		defer cleanup()
	}

	cmd := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // G204: running the user's build command is the point
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = outputGrace
	// The build runs in its own process group so the wrapper can forward
	// SIGINT and SIGTERM to it and everything it spawns, then stay alive to
	// report the interrupted build. Outside the terminal's foreground group
	// the build can't read the terminal, so only other input is passed on.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice == 0 {
		cmd.Stdin = os.Stdin
	}
	// The console is buffered for Progress events only when reporting;
	// otherwise output goes straight to the terminal.
	console := newConsole(os.Stdout, os.Stderr, rep != nil)
	cmd.Stdout = console.Stdout
	cmd.Stderr = console.Stderr

	signals := make(chan os.Signal, 1)
	notifySignals(signals)
	defer signal.Stop(signals)

	if err := cmd.Start(); err != nil {
		log.Print(err)
		if rep != nil {
			rep.finishBuild(ctx, inv, Result{ExitCode: 2, StartErr: err})
		}
		return 2
	}

	if rep != nil {
		rep.startStreaming(inv, console)
	}

	var received atomic.Value
	waited := make(chan struct{})
	forwardDone := make(chan struct{})
	go func() {
		defer close(forwardDone)
		for {
			select {
			case sig := <-signals:
				received.Store(sig)
				if s, ok := sig.(syscall.Signal); ok {
					_ = syscall.Kill(-cmd.Process.Pid, s)
				}
			case <-waited:
				return
			}
		}
	}()

	waitErr := cmd.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		waitErr = nil // The build itself succeeded.
	}
	close(waited)
	<-forwardDone
	signal.Stop(signals)
	result := Result{ExitCode: exitCode(waitErr), Interrupted: signaled(waitErr)}
	if sig, ok := received.Load().(syscall.Signal); ok {
		result.Interrupted = true
		if result.ExitCode == 0 {
			result.ExitCode = 128 + int(sig)
		}
	}
	if rep != nil {
		rep.finishBuild(ctx, inv, result)
	}
	return result.ExitCode
}

// notifySignals registers the signals forwarded to the build. Tests replace
// it to deliver signals without signaling the test process.
var notifySignals = func(c chan<- os.Signal) { signal.Notify(c, os.Interrupt, syscall.SIGTERM) }

// Result is how the build process ended.
type Result struct {
	ExitCode    int
	Interrupted bool
	StartErr    error // the process could not be started
	TestsFailed bool
}

// bazelExitCode is the result in Bazel's terms, used for both the Finished
// event and InvocationAttemptFinished so Hermetiq stores one exit code.
func (r Result) bazelExitCode() (name string, code int32, status buildpb.BuildStatus_Result) {
	switch {
	case r.Interrupted:
		return "INTERRUPTED", 8, buildpb.BuildStatus_CANCELLED //nolint:misspell // the proto enum's name
	case r.TestsFailed:
		return "TESTS_FAILED", 3, buildpb.BuildStatus_COMMAND_FAILED
	case r.ExitCode != 0:
		return "BUILD_FAILURE", 1, buildpb.BuildStatus_COMMAND_FAILED
	default:
		return "SUCCESS", 0, buildpb.BuildStatus_COMMAND_SUCCEEDED
	}
}

// exitCode is the build's exit status, with 128+signal for a build killed by
// a signal, as a shell reports it.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return 1
	}
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return exitErr.ExitCode()
}

func signaled(err error) bool {
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}
