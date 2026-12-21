// Package bep runs a build tool that doesn't send Build Event Protocol itself
// and reports the build to a Build Event Service the way Bazel would. Each tool
// implements Tool, which turns what the tool writes about a build into the
// types in this file.
package bep

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Tool is the part of a wrapper that knows one build tool.
type Tool interface {
	// Prepare is called before a reported build starts. It can add arguments to
	// the command. cleanup is called when the build has been reported.
	Prepare(args []string) (newArgs []string, cleanup func())
	// Started is called when the build process is running. wait is called after
	// the process has exited and returns once all its output is in console.
	Started(console *Console) (wait func())
	// Describe fills in what the tool has written about the build so far, and
	// reports whether that is everything the first events need.
	Describe(inv *Invocation) bool
	// Collect reads the finished build.
	Collect(inv *Invocation, result Result) *Report
}

// Invocation is what is known about a build before it finishes.
type Invocation struct {
	ID      string // BEP invocation ID, and the REAPI tool_invocation_id
	BuildID string
	Started time.Time

	Tool        string // "siso"
	ToolVersion string // "siso v1.4.22"
	Subcommand  string // "ninja"
	Kind        string // what Bazel calls such a command: "build", "test", "run"
	Command     []string
	Flags       []string // the tool's flags, with values joined as --name=value
	Targets     []string

	// RemoteExecutor and RemoteCache are the REAPI addresses, or empty if the
	// build doesn't use them.
	RemoteExecutor string
	RemoteCache    string
	Platform       string // "linux_amd64"
	CPU            string

	WorkingDir   string
	WorkspaceDir string
	User         string
	Host         string
	Metadata     map[string]string
}

// Report is a finished build. Build is nil when the tool left no record of the
// steps; the result and failures are still reported then.
type Report struct {
	Start time.Time
	// Failures say why the build failed, for a person.
	Failures []string
	// Built says that the build itself succeeded, so a nonzero exit code is
	// from what the tool ran afterwards: a program, or failed tests.
	Built       bool
	TestsFailed bool
	Build       *Build
}

// Build is what a build tool did.
type Build struct {
	Steps []*Step
	// CriticalPath is the chain of steps that decided how long the build took,
	// in build order.
	CriticalPath []*Step
	Wall         time.Duration
	// Analysis is the time before the first step could run.
	Analysis time.Duration
	// Targets are targets to report besides the ones that have steps.
	Targets []*Target
	Tests   []*Test
	// CAS is where the profile and test logs are uploaded, or nil.
	CAS *CASTarget
	// ProfileSource says what the profile was made from, for someone reading it.
	ProfileSource string
}

// Runner is how a step got its result, with the names Bazel uses in
// BuildMetrics. Hermetiq's cache and remote-execution summaries count them.
type Runner string

const (
	RunnerCacheHit Runner = "remote cache hit"
	RunnerRemote   Runner = "remote"
	RunnerLocal    Runner = "local"
	RunnerInternal Runner = "internal"
)

// Step is one action. Times are relative to the start of the build.
type Step struct {
	ID       string
	Label    string // target label
	Package  string // "base/files", or empty
	Mnemonic string // "cxx"
	Kind     string // rule kind of the target, "cxx_library rule"
	Output   string // main output, if known
	Name     string // tells it apart from the target's other steps, if Output doesn't

	Begin, End time.Duration
	Runner     Runner

	// CacheCheck is zero when the step did no remote cache lookup.
	CacheCheck time.Duration
	// The rest is set only for steps that ran remotely.
	Queue, Fetch, Exec, Upload time.Duration
	CPU                        time.Duration

	Failed  bool
	Failure *Failure // the details of a failed step, if known
}

func (s *Step) duration() time.Duration { return s.End - s.Begin }

// Target is a target reported even when it has no steps of its own.
type Target struct {
	Label   string
	Kind    string
	Failure string // empty if it was built
}

// Failure is a failed step as the build tool described it.
type Failure struct {
	Desc    string
	Command string
	Outputs []string
	Status  int64
	Output  string
	// Err is the tool's own error. An infrastructure failure has no step
	// output, so this is all that explains it.
	Err string
}

const maxStepOutput = 4 << 10

// Message describes the failure for a person.
func (f *Failure) Message() string {
	msg := fmt.Sprintf("%s failed (exit %d)", f.Desc, f.Status)
	if out := strings.TrimSpace(f.Output); out != "" {
		msg += "\n" + truncate(out, maxStepOutput)
	} else if f.Err != "" {
		msg += "\n" + truncate(f.Err, maxStepOutput)
	}
	return msg
}

// truncate cuts s to at most n bytes, on a character boundary.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "\n… (truncated)"
}
