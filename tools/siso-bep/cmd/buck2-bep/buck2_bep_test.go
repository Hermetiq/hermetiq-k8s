package main

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/internal/bep"
)

// testdata has logs from real Buck2 2026-12-10 builds, with unused events left
// out. ok: two compiles were cached and one ran remotely. fail: one compile
// failed, so the target that needs it failed as well.

func readLog(t *testing.T, name string) *eventLog {
	t.Helper()
	log, err := readEventLog(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return log
}

func findStep(t *testing.T, b *bep.Build, id string) *bep.Step {
	t.Helper()
	for _, s := range b.Steps {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no step %q", id)
	return nil
}

func TestBuildFromEventLog(t *testing.T) {
	log := readLog(t, "ok.json-lines")
	if log.traceID != "11111111-1111-4111-8111-111111111111" {
		t.Errorf("trace ID = %q", log.traceID)
	}
	b := log.build("root")
	counts := map[bep.Runner]int{}
	for _, s := range b.Steps {
		if s.Mnemonic == "javac" {
			counts[s.Runner]++
		}
		if s.Begin < 0 || s.End < s.Begin || s.End > b.Wall {
			t.Errorf("%s runs from %s to %s in a build of %s", s.ID, s.Begin, s.End, b.Wall)
		}
	}
	if want := map[bep.Runner]int{bep.RunnerCacheHit: 2, bep.RunnerRemote: 1}; !reflect.DeepEqual(counts, want) {
		t.Errorf("javac runners = %v, want %v", counts, want)
	}
	write := findStep(t, b, "//libs:lib0002 (write compile.params)")
	if write.Runner != bep.RunnerInternal || write.CacheCheck != 0 {
		t.Errorf("write = %+v, want an internal step without a cache lookup", write)
	}
	compile := findStep(t, b, "//libs:lib0002 (javac)")
	if compile.Label != "//libs:lib0002" || compile.Package != "libs" || compile.Kind != "java_library rule" || compile.Failed {
		t.Errorf("compile = %+v", compile)
	}
	if compile.CacheCheck <= 0 || compile.Exec <= 0 || compile.Fetch <= 0 || compile.Upload <= 0 {
		t.Errorf("compile = %+v, want the time of each remote phase", compile)
	}
	if phases := compile.Queue + compile.Fetch + compile.Exec + compile.Upload; phases > compile.End-compile.Begin {
		t.Errorf("phases take %s of a step of %s", phases, compile.End-compile.Begin)
	}
	if len(b.CriticalPath) == 0 || b.CriticalPath[len(b.CriticalPath)-1].Mnemonic != "javac" {
		t.Errorf("critical path = %+v, want it to end in a compile", b.CriticalPath)
	}
}

func TestCollectFailedBuild(t *testing.T) {
	b := &buck2Build{
		id: "22222222-2222-4222-8222-222222222222", rootCell: "root",
		eventLog: "testdata/fail.json-lines", buildReport: "testdata/fail-report.json",
		remote: remoteConfig{cas: "grpc://localhost:8980", instance: "proj"},
	}
	report := b.Collect(&bep.Invocation{Started: time.Now()}, bep.Result{ExitCode: 3})
	if report.Build == nil {
		t.Fatal("no build")
	}
	if len(report.Failures) != 1 || !strings.Contains(report.Failures[0], "//libs:lib0001 (javac) failed (exit 1)") ||
		!strings.Contains(report.Failures[0], "reached end of file while parsing") {
		t.Errorf("failures = %q, want the compiler's error", report.Failures)
	}
	if s := findStep(t, report.Build, "//libs:lib0001 (javac)"); !s.Failed || s.Failure.Status != 1 {
		t.Errorf("failed step = %+v", s)
	}
	targets := map[string]*bep.Target{}
	for _, target := range report.Build.Targets {
		targets[target.Label] = target
	}
	if got := targets["//libs:lib0000"]; got == nil || got.Failure != "" || got.Kind != "java_library rule" {
		t.Errorf("//libs:lib0000 = %+v, want it built", got)
	}
	if got := targets["//libs:libs"]; got == nil || !strings.Contains(got.Failure, "lib0001") {
		t.Errorf("//libs:libs = %+v, want it failed because of lib0001", got)
	}
	if want := (&bep.CASTarget{Address: "localhost:8980", Instance: "proj", Insecure: true}); !reflect.DeepEqual(report.Build.CAS, want) {
		t.Errorf("CAS = %+v, want %+v", report.Build.CAS, want)
	}
}

func TestLogFromAnotherBuildIsSkipped(t *testing.T) {
	b := &buck2Build{id: "other", eventLog: "testdata/ok.json-lines", buildReport: "testdata/ok-report.json"}
	if report := b.Collect(&bep.Invocation{}, bep.Result{}); report.Build != nil {
		t.Errorf("build = %+v, want none", report.Build)
	}
	if _, err := readBuildReport("testdata/ok-report.json", "other"); err == nil {
		t.Error("another build's report was accepted")
	}
}

// A build that is killed leaves a log that stops in the middle of a line.
func TestCutOffLogKeepsWhatWasWritten(t *testing.T) {
	data, err := os.ReadFile("testdata/ok.json-lines")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "log.json-lines.gz")
	f, err := os.Create(path) //nolint:gosec // G304: test file
	if err != nil {
		t.Fatal(err)
	}
	zw := gzip.NewWriter(f)
	_, _ = zw.Write(data[:len(data)/2])
	_ = zw.Flush() // No gzip trailer either.
	_ = f.Close()
	log, err := readEventLog(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, all := len(log.order), len(readLog(t, "ok.json-lines").order); got == 0 || got >= all {
		t.Errorf("read %d of %d actions, want some", got, all)
	}
}

func TestFailuresWithoutCommandOutput(t *testing.T) {
	const header = `{"trace_id":"x","start_time":[100,0]}` + "\n" +
		`{"Event":{"timestamp":[101,0],"span_id":1,"data":{"SpanStart":{"data":{"ActionExecution":{}}}}}}` + "\n"
	const action = `{"Event":{"timestamp":[102,0],"span_id":1,"data":{"SpanEnd":{"duration_us":1000000,"data":{"ActionExecution":{` +
		`"key":{"owner":{"TargetLabel":{"label":{"package":"prelude//a","name":"b"}}}},"name":{"category":"cxx_compile","identifier":"x.cpp"},"failed":true,`
	for name, tt := range map[string]struct{ rest, want string }{
		"missing outputs": {`"commands":[{"details":{"signed_exit_code":0}}],"error":{"MissingOutputs":{"message":"x.o"}}`, "missing outputs: x.o"},
		"no command":      {`"commands":[],"error":{"Unknown":"could not write"}`, "could not write"},
		"infrastructure":  {`"commands":[{"details":{},"status":{"Error":{"stage":"remote_call_error","error":"no workers"}}}]`, "remote_call_error: no workers"},
	} {
		log, err := parseEventLog(strings.NewReader(header + action + tt.rest + "}}}}}}\n"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := log.build("root").Steps[0]
		if s.Label != "@prelude//a:b" || s.Failure == nil || !strings.Contains(s.Failure.Message(), tt.want) {
			t.Errorf("%s: step = %+v, failure = %+v, want %q", name, s, s.Failure, tt.want)
		}
	}
}

// The build worked in all of these. Only the exit code after it differs.
func TestWhatRanAfterTheBuild(t *testing.T) {
	for name, tt := range map[string]struct {
		command, result    string
		built, testsFailed bool
	}{
		"program ran":    {"run", `{"build_response":{"build_targets":[{"target":"root//a:b","run_args":["b"]}]}}`, true, false},
		"not a program":  {"run", `{"build_response":{"build_targets":[{"target":"root//a:b","run_args":[]}]}}`, false, false},
		"only built":     {"build", `{"build_response":{"build_targets":[{"target":"root//a:b","run_args":["b"]}]}}`, false, false},
		"failed test":    {"test", `{"test_response":{"test_statuses":{"failed":{"count":1,"example_tests":["root//a:b"]}}}}`, true, true},
		"test not built": {"test", `{"test_response":{"build_errors":[{"message":"x"}],"test_statuses":{"failed":{"count":1}}}}`, false, false},
	} {
		path := filepath.Join(t.TempDir(), "log.json-lines")
		log := `{"trace_id":"x","start_time":[100,0]}` + "\n" + `{"Result":{"result":` + tt.result + "}}\n"
		if err := os.WriteFile(path, []byte(log), 0o600); err != nil {
			t.Fatal(err)
		}
		b := &buck2Build{id: "x", eventLog: path, cmd: parseCommand([]string{"buck2", tt.command, "//a:b"})}
		report := b.Collect(&bep.Invocation{}, bep.Result{ExitCode: 7})
		if report.Built != tt.built || report.TestsFailed != tt.testsFailed {
			t.Errorf("%s: built = %t, tests failed = %t, want %t, %t", name, report.Built, report.TestsFailed, tt.built, tt.testsFailed)
		}
	}
}

func TestRemoteServices(t *testing.T) {
	const separate = `{"buck2_re_client.engine_address":"re:1","buck2_re_client.action_cache_address":"ac:1","buck2_re_client.cas_address":"cas:1"}`
	const shared = `{"buck2_re_client.address":"all:1"}`
	for _, tt := range []struct{ config, flag, executor, cache, cas string }{
		{separate, "", "re:1", "ac:1", "cas:1"},
		{shared, "", "all:1", "all:1", "all:1"},
		{shared, "--local-only", "", "all:1", "all:1"},
		{shared, "--no-remote-cache", "all:1", "", "all:1"},
		{"{}", "", "", "", ""},
	} {
		buck2 := filepath.Join(t.TempDir(), "buck2")
		script := "#!/bin/sh\n[ \"$1 $2\" = 'audit config' ] && echo '" + tt.config + "'\n"
		if err := os.WriteFile(buck2, []byte(script), 0o700); err != nil { //nolint:gosec // G306: it has to be executable
			t.Fatal(err)
		}
		args := []string{buck2, "build", "//a:b"}
		if tt.flag != "" {
			args = append(args, tt.flag)
		}
		b, inv := &buck2Build{cmd: parseCommand(args)}, &bep.Invocation{}
		b.query(t.Context(), inv)
		if inv.RemoteExecutor != tt.executor || inv.RemoteCache != tt.cache || b.remote.cas != tt.cas {
			t.Errorf("%s %s: executor %q, cache %q, CAS %q", tt.config, tt.flag, inv.RemoteExecutor, inv.RemoteCache, b.remote.cas)
		}
	}
}

func TestParseCommand(t *testing.T) {
	c := parseCommand(strings.Fields("buck2 --isolation-dir x build -c a.b=c --config-file=f //a:b -j 4 --keep-going //c/... -- --not-ours"))
	if c.subcommand != "build" {
		t.Errorf("subcommand = %q", c.subcommand)
	}
	if want := []string{"//a:b", "//c/..."}; !reflect.DeepEqual(c.targets, want) {
		t.Errorf("targets = %q, want %q", c.targets, want)
	}
	if want := []string{"--isolation-dir=x", "-c=a.b=c", "--config-file=f", "-j=4", "--keep-going"}; !reflect.DeepEqual(c.flags, want) {
		t.Errorf("flags = %q, want %q", c.flags, want)
	}
	if want := []string{"--isolation-dir", "x", "-c", "a.b=c", "--config-file", "f"}; !reflect.DeepEqual(c.config, want) {
		t.Errorf("config = %q, want %q", c.config, want)
	}
	if got := strings.Join(c.insert("--new")[:5], " "); got != "buck2 --isolation-dir x build --new" {
		t.Errorf("insert = %q, want the flag after the subcommand", got)
	}
	if c := parseCommand([]string{"buck2", "targets", "//..."}); c.subcommand != "" {
		t.Errorf("subcommand = %q for a command that builds nothing", c.subcommand)
	}
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"buck2_re_client.http_headers=Authorization: Bearer x":          "buck2_re_client.http_headers=REDACTED",
		"--config=buck2_re_client.http_headers=Authorization: Bearer x": "--config=buck2_re_client.http_headers=REDACTED",
		"-c=root//my.api_key=x":           "-c=root//my.api_key=REDACTED",
		"buck2_re_client.instance_name=x": "buck2_re_client.instance_name=x",
		"//my.tokens:lib":                 "//my.tokens:lib",
	} {
		if got := redact([]string{in})[0]; got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrepareKeepsTheCallersFiles(t *testing.T) {
	b := &buck2Build{cmd: parseCommand([]string{"buck2", "build", "--event-log", "/x/log.json-lines", "//a:b"})}
	args, cleanup := b.Prepare(b.cmd.args)
	defer cleanup()
	if b.eventLog != "/x/log.json-lines" || len(args) != 6 || args[2] != "--build-report="+b.buildReport {
		t.Errorf("args = %q, event log = %q, want only --build-report added", args, b.eventLog)
	}
}

func TestProjectRoot(t *testing.T) {
	top := t.TempDir()
	inner := filepath.Join(top, "cell", "pkg")
	if err := os.MkdirAll(inner, 0o750); err != nil {
		t.Fatal(err)
	}
	touch := func(path ...string) {
		if err := os.WriteFile(filepath.Join(append([]string{top}, path...)...), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	touch(".buckconfig")
	touch("cell", ".buckconfig")
	if got := projectRoot(inner); got != top {
		t.Errorf("projectRoot = %q, want the outermost %q", got, top)
	}
	touch("cell", ".buckroot")
	if got, want := projectRoot(inner), filepath.Join(top, "cell"); got != want {
		t.Errorf("projectRoot = %q, want %q because of .buckroot", got, want)
	}
}

func TestToolVersion(t *testing.T) {
	for in, want := range map[string]string{
		"buck2 2026-12-10-9f6389dc9a5bb5b30eb471ba7a7d665a20ece516\n": "buck2 2026-12-10-9f6389dc",
		"buck2 1.2.3\n": "buck2 1.2.3",
		"":              "buck2",
	} {
		if got := toolVersion(in); got != want {
			t.Errorf("toolVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
