package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/internal/bep"
)

func TestInsertSisoFlagsGoesBeforeTargets(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "siso ninja",
			in:   []string{"siso", "ninja", "-C", "out/Default", "chrome"},
			want: []string{"siso", "ninja", "--build_id=X", "-C", "out/Default", "chrome"},
		},
		{
			name: "autoninja",
			in:   []string{"autoninja", "-C", "out/Default", "chrome"},
			want: []string{"autoninja", "--build_id=X", "-C", "out/Default", "chrome"},
		},
		{
			name: "autoninja building ninja target",
			in:   []string{"autoninja", "-C", "out/Default", "ninja"},
			want: []string{"autoninja", "--build_id=X", "-C", "out/Default", "ninja"},
		},
		{
			name: "siso ninja building ninja target",
			in:   []string{"siso", "ninja", "-C", "out/Default", "ninja"},
			want: []string{"siso", "ninja", "--build_id=X", "-C", "out/Default", "ninja"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := insertSisoFlags(tt.in, "--build_id=X"); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("insertSisoFlags = %q, want %q", got, tt.want)
			}
		})
	}
}

// autoninja rewrites arguments starting with -j or -t before Siso sees them.
func TestInsertedFlagsSurviveAutoninja(t *testing.T) {
	args, _ := prepareSisoArgs([]string{"autoninja", "-C", "out", "chrome"})
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "-j") || strings.HasPrefix(a, "-t") {
			t.Errorf("autoninja would rewrite %q", a)
		}
	}
}

func TestPrepareSisoArgsReusesCallerIDs(t *testing.T) {
	args, ids := prepareSisoArgs([]string{"siso", "ninja", "-build_id", "inv-1", "--job_id=job-1", "all"})
	if ids.invocationID != "inv-1" || ids.jobID != "job-1" {
		t.Fatalf("ids = %+v, want the caller's", ids)
	}
	if len(args) != 6 {
		t.Errorf("args = %q, want them unchanged", args)
	}

	args, ids = prepareSisoArgs([]string{"siso", "ninja", "-C", "out", "all"})
	if ids.invocationID == "" || ids.jobID == "" {
		t.Fatalf("ids = %+v, want generated IDs", ids)
	}
	if args[2] != "--job_id="+ids.jobID || args[3] != "--build_id="+ids.invocationID || args[len(args)-1] != "all" {
		t.Errorf("args = %q, want IDs after the subcommand and the target last", args)
	}
	if got := sisoOutDir(args); got != "out" {
		t.Errorf("sisoOutDir = %q, want out", got)
	}
}

// frame encodes one length-delimited ninja.Status message.
func frame(status []byte) []byte {
	return append(protowire.AppendVarint(nil, uint64(len(status))), status...)
}

func field(num protowire.Number, msg []byte) []byte {
	b := protowire.AppendTag(nil, num, protowire.BytesType)
	return protowire.AppendBytes(b, msg)
}

func varintField(num protowire.Number, v uint64) []byte {
	b := protowire.AppendTag(nil, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func stringField(num protowire.Number, s string) []byte { return field(num, []byte(s)) }

func TestReadFrontendRecordsFailedStepAndPrintsProgress(t *testing.T) {
	var stream bytes.Buffer
	stream.Write(frame(field(statusTotalEdges, varintField(totalEdgesCount, 2))))
	for _, e := range []struct {
		id     uint64
		desc   string
		status int64
		output string
	}{
		{1, "CXX obj/a.o", 0, ""},
		{2, "CXX obj/b.o", 1, "b.cc:1: error: boom"},
	} {
		started := append(varintField(edgeStartedID, e.id), stringField(edgeStartedDesc, e.desc)...)
		started = append(started, stringField(edgeStartedOutputs, strings.TrimPrefix(e.desc, "CXX "))...)
		started = append(started, stringField(edgeStartedCommand, "g++ -c x")...)
		stream.Write(frame(field(statusEdgeStarted, started)))
		finished := append(varintField(edgeFinishedID, e.id), varintField(edgeFinishedTime, 1500)...)
		finished = append(finished, varintField(edgeFinishedStatus, protowire.EncodeZigZag(e.status))...)
		finished = append(finished, stringField(edgeFinishedOutput, e.output)...)
		stream.Write(frame(field(statusEdgeFinished, finished)))
	}
	msg := append(varintField(messageLevel, messageInfo), stringField(messageText, "Build Failure")...)
	stream.Write(frame(field(statusMessage, msg)))

	var out, errOut bytes.Buffer
	tracker := newEdgeTracker(&out, &errOut)
	if err := readFrontend(&stream, tracker.handle); err != nil {
		t.Fatal(err)
	}
	failures := tracker.failed()
	if len(failures) != 1 || failures[0].Status != 1 || failures[0].Outputs[0] != "obj/b.o" {
		t.Fatalf("failures = %+v, want obj/b.o with status 1", failures)
	}
	if !strings.Contains(failures[0].Message(), "boom") {
		t.Errorf("message = %q, want the step output", failures[0].Message())
	}
	for _, want := range []string{"[1/2] 1.50s CXX obj/a.o", "[2/2] 1.50s CXX obj/b.o", "Build Failure"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("progress output %q is missing %q", out.String(), want)
		}
	}
	if !strings.Contains(errOut.String(), "FAILED: obj/b.o") {
		t.Errorf("stderr %q is missing the failure line", errOut.String())
	}
}

// helloMetrics is a trimmed siso_metrics.json from examples/siso-hello.
const helloMetrics = `{"step_id":"a","action":"cxx","outputs":["obj/main.o"],"cached":true,"cache_nanos":2000000,"action_start_nanos":30000000,"action_end_nanos":35000000,"duration_nanos":5000000,"ready_nanos":29000000}
{"step_id":"b","action":"link","outputs":["hello"],"is_remote":true,"cache_nanos":1000000,"prev":"a","action_start_nanos":35000000,"action_end_nanos":115000000,"duration_nanos":80000000,"queue_nanos":400000,"input_fetch_nanos":900000,"exec_nanos":66000000,"output_upload_nanos":3700000}
{"step_id":"c","action":"stamp","outputs":["all.stamp"],"is_local":true,"prev":"b","action_start_nanos":115000000,"action_end_nanos":118000000,"duration_nanos":3000000,"utime_nanos":1000000,"stime_nanos":2000000}
{"step_id":"d","action":"cxx","outputs":["obj/broken.o"],"is_remote":true,"err":true,"action_start_nanos":30000000,"action_end_nanos":40000000,"duration_nanos":10000000}
{"build_id":"inv-1","duration_nanos":120000000,"err":true}
`

func writeMetrics(t *testing.T) *sisoMetrics {
	t.Helper()
	path := filepath.Join(t.TempDir(), "siso_metrics.json")
	if err := os.WriteFile(path, []byte(helloMetrics), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := readSisoMetrics(path)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReadSisoMetrics(t *testing.T) {
	m := writeMetrics(t)
	if len(m.Steps) != 4 || m.BuildID != "inv-1" || m.BuildDuration != 120*time.Millisecond || !m.BuildErr {
		t.Fatalf("metrics = %+v", m)
	}
	b := m.build(map[string]*bep.Failure{"obj/broken.o": {Desc: "CXX obj/broken.o", Output: "boom"}})
	var runners []bep.Runner
	for _, s := range b.Steps {
		runners = append(runners, s.Runner)
	}
	if want := []bep.Runner{bep.RunnerCacheHit, bep.RunnerRemote, bep.RunnerLocal, bep.RunnerRemote}; !reflect.DeepEqual(runners, want) {
		t.Errorf("runners = %q, want %q", runners, want)
	}
	if want := []*bep.Step{b.Steps[0], b.Steps[1], b.Steps[2]}; !reflect.DeepEqual(b.CriticalPath, want) {
		t.Errorf("critical path = %+v, want it to follow the prev links a, b, c", b.CriticalPath)
	}
	if b.Analysis != 29*time.Millisecond || b.Wall != 120*time.Millisecond {
		t.Errorf("analysis = %s, wall = %s, want 29ms and 120ms", b.Analysis, b.Wall)
	}
	want := &bep.Step{
		ID: "b", Label: "hello", Mnemonic: "link", Kind: "link rule", Output: "hello", Runner: bep.RunnerRemote,
		Begin: 35 * time.Millisecond, End: 115 * time.Millisecond, CacheCheck: time.Millisecond,
		Queue: 400 * time.Microsecond, Fetch: 900 * time.Microsecond, Exec: 66 * time.Millisecond, Upload: 3700 * time.Microsecond,
		CPU: 66 * time.Millisecond,
	}
	if !reflect.DeepEqual(b.Steps[1], want) {
		t.Errorf("remote step = %+v, want %+v", b.Steps[1], want)
	}
	if broken := b.Steps[3]; !broken.Failed || broken.Failure == nil || broken.Failure.Output != "boom" {
		t.Errorf("failed step = %+v, want its failure attached", broken)
	}
}

func TestReadSisoFailures(t *testing.T) {
	const output = "FAILED: 5dffa308-5440 \"./obj/broken.o\" CXX obj/broken.o\n" +
		"err: remote-exec 6794/328 failed: exit=3\n" +
		"second line of err\n" +
		"stacktrace: siso/build/run.go:42\n" +
		"digest: 6794/328\n" +
		"build step: cxx \"./obj/broken.o\"\n" +
		"siso_rule: cxx\n" +
		"/usr/bin/g++ -c ../../src/broken.cc -o obj/broken.o\n" +
		"stdout:\n" +
		"note from stdout\n" +
		"stderr:\n" +
		"broken.cc:3:23: error: 'undefined_symbol' was not declared in this scope\n" +
		"auxiliary outputs:\n" +
		"obj/broken.o.d\n" +
		"\f\n" +
		"SUCCESS: 8b00 \"./obj/warn.o\" CXX obj/warn.o\n" +
		"build step: cxx \"./obj/warn.o\"\n" +
		"/usr/bin/g++ -c warn.cc -o obj/warn.o\n" +
		"stderr:\n" +
		"warn.cc:1: warning: unused variable\n" +
		"\f\n" +
		"FAILED[remote]: 7a11 \"./obj/other.o\" CXX obj/other.o\n" +
		"err: remote-exec timed out\n" +
		"/usr/bin/g++ -c other.cc -o obj/other.o\n" +
		"stderr:\n" +
		"\f\n"
	path := filepath.Join(t.TempDir(), "siso_output")
	started := time.Now()
	if err := os.WriteFile(path, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	failures := readSisoFailures(path, started)
	if len(failures) != 2 {
		t.Fatalf("failures = %+v, want 2", failures)
	}
	broken := failures[0]
	if broken.Desc != "CXX obj/broken.o" || broken.Status != 3 || broken.Outputs[0] != "obj/broken.o" ||
		broken.Command != "/usr/bin/g++ -c ../../src/broken.cc -o obj/broken.o" ||
		!strings.Contains(broken.Err, "second line of err") {
		t.Errorf("first failure = %+v", broken)
	}
	if !strings.Contains(broken.Output, "note from stdout") ||
		!strings.Contains(broken.Output, "undefined_symbol") ||
		strings.Contains(broken.Output, "stderr:") ||
		strings.Contains(broken.Output, "unused variable") ||
		strings.Contains(broken.Output, "broken.o.d") {
		t.Errorf("output = %q", broken.Output)
	}
	// With no exit status in the err line and an empty stderr: section, the
	// step still counts as failed and falls back to err in message().
	if failures[1].Status != 1 || failures[1].Outputs[0] != "obj/other.o" || failures[1].Output != "" ||
		!strings.Contains(failures[1].Message(), "remote-exec timed out") {
		t.Errorf("second failure = %+v, message = %q", failures[1], failures[1].Message())
	}
	// An older build's file is not this build's failures.
	if got := readSisoFailures(path, time.Now().Add(time.Hour)); got != nil {
		t.Errorf("stale file gave %+v", got)
	}
	if got := readSisoFailures(path+".missing", time.Time{}); got != nil {
		t.Errorf("missing file gave %+v", got)
	}
}

func TestActiveIntervalExcludesSisoSlotWaits(t *testing.T) {
	retried := stepMetric{
		IsRemote: true, ActionStartNanos: 10, ActionEndNanos: 3350, DurationNanos: 3340, ExecStartNanos: -5,
		Spans: []span{
			{Name: "step:cxx", StartNs: 8, DurNs: 3340},
			{Name: "exec-remote-cache-check", StartNs: 10, DurNs: 4},
			{Name: "exec-remote-exec-attempt", StartNs: 16, DurNs: 120},
			{Name: "exec-remote-exec-attempt", StartNs: 3230, DurNs: 120},
		},
	}
	if b, e := retried.activeInterval(); b != 3230 || e != 3350 {
		t.Errorf("retried remote step = %d..%d, want its last attempt 3230..3350", b, e)
	}
	localWithCacheCheck := stepMetric{
		IsLocal: true, ActionStartNanos: 10, ExecStartNanos: 90, ActionEndNanos: 100,
		Spans: []span{
			{Name: "exec-remote-cache-check", StartNs: 12, DurNs: 3},
			{Name: "exec-local-run", StartNs: 90, DurNs: 10},
		},
	}
	if b, e := localWithCacheCheck.activeInterval(); b != 90 || e != 100 {
		t.Errorf("local step with cache check = %d..%d, want 90..100", b, e)
	}
	fallback := stepMetric{
		IsRemote: true, IsLocal: true, Fallback: true,
		ActionStartNanos: 10, ExecStartNanos: 90, ActionEndNanos: 100,
		Spans: []span{
			{Name: "exec-remote-exec-attempt", StartNs: 16, DurNs: 50},
			{Name: "exec-local-run", StartNs: 90, DurNs: 10},
		},
	}
	if b, e := fallback.activeInterval(); b != 90 || e != 100 {
		t.Errorf("fallback step = %d..%d, want local execution 90..100", b, e)
	}
	missingEnd := stepMetric{IsLocal: true, ActionStartNanos: 10, ExecStartNanos: 90, DurationNanos: 90}
	if b, e := missingEnd.activeInterval(); b != 90 || e != 100 {
		t.Errorf("missing ActionEndNanos step = %d..%d, want 90..100", b, e)
	}
	noExec := stepMetric{NoExec: true, ActionStartNanos: 10, ExecStartNanos: -5, ActionEndNanos: 12}
	if b, _ := noExec.activeInterval(); b != 10 {
		t.Errorf("no-exec step begins at %d, want 10", b)
	}
}

func TestGNActionRulesShareOneMnemonic(t *testing.T) {
	gn := stepMetric{Action: "__base_buildflags___build_toolchain_linux_clang_x64__rule", Rule: "x"}
	if got := gn.mnemonic(); got != "action" {
		t.Errorf("mnemonic = %q, want action", got)
	}
	cxx := stepMetric{Action: "cxx", Rule: "clang/cxx"}
	if got := cxx.mnemonic(); got != "cxx" {
		t.Errorf("mnemonic = %q, want cxx", got)
	}
}

func TestInfraFailureMessageKeepsSisoError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "siso_output")
	output := `FAILED: 1 "./obj/a.o" CXX obj/a.o
err: remote-exec 1/2 no-fallback: failed to get op: Unimplemented
digest: 1/2
g++ -c a.cc
`
	if err := os.WriteFile(path, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	failures := readSisoFailures(path, time.Time{})
	if len(failures) != 1 || !strings.Contains(failures[0].Message(), "Unimplemented") {
		t.Errorf("failures = %+v", failures)
	}
}

func TestGNTargetLabelGetsSlashes(t *testing.T) {
	s := stepMetric{StepID: "x", GNTarget: "base:base", Outputs: []string{"obj/base/a.o"}}
	if got := s.label(); got != "//base:base" {
		t.Errorf("label = %q", got)
	}
}

func TestLocalFallbackCountsAsLocal(t *testing.T) {
	// Siso sets both flags on a step whose remote attempt fell back to local.
	fallback := stepMetric{
		StepID: "f", Action: "cxx", Outputs: []string{"obj/f.o"},
		IsRemote: true, IsLocal: true, Fallback: true, ExecNanos: 5_000_000,
		ActionStartNanos: 1_000_000, ActionEndNanos: 9_000_000, DurationNanos: 8_000_000,
	}
	if s := fallback.step(nil); s.Runner != bep.RunnerLocal || s.Exec != 0 {
		t.Errorf("step = %+v, want a local step without remote phases", s)
	}
}

func TestSisoOutDirAndFlagValue(t *testing.T) {
	if got := sisoOutDir([]string{"autoninja", "-Cout/Default", "chrome"}); got != "out/Default" {
		t.Errorf("sisoOutDir(-Cout/Default) = %q, want out/Default", got)
	}
	if got := sisoOutDir([]string{"siso", "ninja", "-C", "out/Debug", "-C", "out/Release", "chrome"}); got != "out/Release" {
		t.Errorf("sisoOutDir(repeated -C) = %q, want out/Release", got)
	}
	if got := sisoOutDir([]string{"siso", "ninja", "--", "-C", "out/Ignored"}); got != "." {
		t.Errorf("sisoOutDir(after --) = %q, want .", got)
	}
}

func TestSisoFlagsAndCASTarget(t *testing.T) {
	inv := &sisoBuild{
		command: []string{"/usr/bin/siso", "ninja", "-Cout/Default", "-reapi_insecure", "--reapi_address=grpc://localhost:8980", "--reapi_instance=proj-1", "--", "chrome"},
	}
	wantFlags := []string{"-C=out/Default", "-reapi_insecure", "--reapi_address=grpc://localhost:8980", "--reapi_instance=proj-1"}
	if got := inv.sisoFlags(); !reflect.DeepEqual(got, wantFlags) {
		t.Errorf("sisoFlags (fallback to command) = %q, want %q", got, wantFlags)
	}

	if got, want := inv.casTarget(), (&bep.CASTarget{Address: "localhost:8980", Instance: "proj-1", Insecure: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("casTarget = %+v, want %+v", got, want)
	}

	inv.siso = &sisoMetadata{
		CommandLine:   []string{"siso", "ninja", "-C", "out/Default", "--reapi_address=grpcs://cas.example.com:443", "--reapi_insecure=true", "--reapi_insecure=false", "chrome"},
		Targets:       []string{"chrome"},
		ReapiInstance: "proj-2",
	}
	if got, want := inv.casTarget(), (&bep.CASTarget{Address: "cas.example.com:443", Instance: "proj-2"}); !reflect.DeepEqual(got, want) {
		t.Errorf("casTarget with metadata override = %+v, want %+v", got, want)
	}
}

func TestFastExitWithoutOpeningFIFODoesNotStall(t *testing.T) {
	b := &sisoBuild{outDir: t.TempDir()}
	args, cleanup := b.Prepare([]string{"siso", "ninja", "all"})
	defer cleanup()
	if len(args) != 4 || args[2] != "--frontend_file="+b.fifo {
		t.Fatalf("args = %q, want --frontend_file after the subcommand", args)
	}
	begin := time.Now()
	b.Started(&bep.Console{Stdout: io.Discard, Stderr: io.Discard})()
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Errorf("waited %s for a command that never opened the frontend FIFO", elapsed)
	}
}

func TestInsertSisoFlagsAfterSisoTopLevelFlags(t *testing.T) {
	got := insertSisoFlags([]string{"siso", "-log_dir", "/tmp", "ninja", "-C", "out", "chrome"}, "--build_id=x")
	want := []string{"siso", "-log_dir", "/tmp", "ninja", "--build_id=x", "-C", "out", "chrome"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("insertSisoFlags = %q, want %q", got, want)
	}
}

func TestWorkspaceDirWithAbsoluteOutDir(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "build/config/siso"), 0o750); err != nil {
		t.Fatal(err)
	}
	b := &sisoBuild{outDir: filepath.Join(root, "out/Default")}
	if got := b.workspaceDir(); got != root {
		t.Errorf("workspaceDir = %q, want %q", got, root)
	}
}

func TestReadSisoMetricsKeepsStepBuildIDWithoutSummaryLine(t *testing.T) {
	const stepOnly = `{"build_id":"inv-step-only","step_id":"s1","action":"cxx","outputs":["obj/a.o"],"is_remote":true,"action_start_nanos":1000000,"action_end_nanos":5000000,"duration_nanos":4000000}
`
	path := filepath.Join(t.TempDir(), "siso_metrics.json")
	if err := os.WriteFile(path, []byte(stepOnly), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := readSisoMetrics(path)
	if err != nil {
		t.Fatal(err)
	}
	if m.BuildID != "inv-step-only" || len(m.Steps) != 1 {
		t.Fatalf("readSisoMetrics = %+v, want BuildID inv-step-only and 1 step", m)
	}
	if got := m.wallTime(); got != 5*time.Millisecond {
		t.Errorf("wallTime = %v, want 5ms", got)
	}
}

func TestMultiLineSisoFailureWithoutBuildStepHeader(t *testing.T) {
	const output = "FAILED: 1 \"./obj/a.o\" CXX obj/a.o\n" +
		"err: remote-exec 1/2 failed: exit=2\n" +
		"line two of error\n" +
		"line three of error\n" +
		"digest: 1/2\n" +
		"/usr/bin/clang++ -c a.cc -o obj/a.o\n"
	path := filepath.Join(t.TempDir(), "siso_output")
	if err := os.WriteFile(path, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	failures := readSisoFailures(path, time.Time{})
	if len(failures) != 1 {
		t.Fatalf("failures = %+v, want 1", failures)
	}
	f := failures[0]
	if !strings.Contains(f.Err, "line two of error") || !strings.Contains(f.Err, "line three of error") {
		t.Errorf("err = %q, want all continuation lines", f.Err)
	}
	if f.Command != "/usr/bin/clang++ -c a.cc -o obj/a.o" {
		t.Errorf("command = %q, want the compiler command after digest:", f.Command)
	}
}

func TestStartAndFailuresBackfillsInfraErrorFromSisoOutput(t *testing.T) {
	outDir := t.TempDir()
	const sisoOut = "FAILED: 1 \"./obj/a.o\" CXX obj/a.o\n" +
		"err: remote-exec 1/2 no-fallback: DeadlineExceeded\n" +
		"digest: 1/2\n" +
		"g++ -c a.cc -o obj/a.o\n"
	if err := os.WriteFile(filepath.Join(outDir, "siso_output"), []byte(sisoOut), 0o600); err != nil {
		t.Fatal(err)
	}
	tracker := newEdgeTracker(io.Discard, io.Discard)
	tracker.handle(frontendEvent{Started: &edgeStarted{ID: 1, Desc: "CXX obj/a.o", Outputs: []string{"obj/a.o"}, Command: "g++ -c a.cc -o obj/a.o"}})
	tracker.handle(frontendEvent{Finished: &edgeFinished{ID: 1, EndMs: 100, Status: 1}})

	inv := &sisoBuild{outDir: outDir, started: time.Now(), edges: tracker}
	_, failures := inv.startAndFailures(bep.Result{ExitCode: 1})
	if len(failures) != 1 || !strings.Contains(failures[0].Message(), "DeadlineExceeded") {
		t.Fatalf("failures = %+v, message = %q, want DeadlineExceeded from siso_output", failures, failures[0].Message())
	}
}

func TestSisoFlagsAndTargetsWithTopLevelAndQuietFlags(t *testing.T) {
	inv := &sisoBuild{
		command: []string{"siso", "-log_dir", "/tmp", "-v", "ninja", "-C", "out/Default", "--quiet", "chrome", "unit_tests"},
	}
	wantFlags := []string{"-log_dir=/tmp", "-v", "-C=out/Default", "--quiet"}
	if got := inv.sisoFlags(); !reflect.DeepEqual(got, wantFlags) {
		t.Errorf("sisoFlags = %q, want %q", got, wantFlags)
	}
	wantTargets := []string{"chrome", "unit_tests"}
	if got := inv.targets(); !reflect.DeepEqual(got, wantTargets) {
		t.Errorf("targets = %q, want %q", got, wantTargets)
	}
}

func TestStepWithEmptyActionRuleAndOutputsKeepsLabelAndMnemonic(t *testing.T) {
	s := stepMetric{
		StepID:           "step-1",
		GNTarget:         "//base:base",
		ActionStartNanos: 1_000_000,
		ActionEndNanos:   2_000_000,
		DurationNanos:    1_000_000,
		Err:              true,
	}
	if got := s.label(); got != "//base:base" {
		t.Errorf("label = %q, want //base:base", got)
	}
	if got := s.mnemonic(); got != "action" {
		t.Errorf("mnemonic = %q, want action", got)
	}
	if got := s.step(nil); got.ID != "step-1" || got.Package != "base" || got.Output != "" {
		t.Errorf("step = %+v", got)
	}
}
