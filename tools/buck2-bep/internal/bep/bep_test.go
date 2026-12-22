package bep

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	bspb "google.golang.org/genproto/googleapis/bytestream"
	buildpb "google.golang.org/genproto/googleapis/devtools/build/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"

	bes "github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/build_event_stream"
)

// helloBuild is a small build with a cache hit, a remote step, a local step
// and a failed step.
func helloBuild() *Build {
	const ms = time.Millisecond
	compile := &Step{ID: "a", Label: "obj/main.o", Mnemonic: "cxx", Kind: "cxx rule", Output: "obj/main.o",
		Begin: 30 * ms, End: 35 * ms, Runner: RunnerCacheHit, CacheCheck: 2 * ms}
	link := &Step{ID: "b", Label: "hello", Mnemonic: "link", Kind: "link rule", Output: "hello",
		Begin: 35 * ms, End: 115 * ms, Runner: RunnerRemote, CacheCheck: ms,
		Queue: 400 * time.Microsecond, Fetch: 900 * time.Microsecond, Exec: 66 * ms, Upload: 3700 * time.Microsecond}
	stamp := &Step{ID: "c", Label: "all.stamp", Mnemonic: "stamp", Kind: "stamp rule", Output: "all.stamp",
		Begin: 115 * ms, End: 118 * ms, Runner: RunnerLocal, CPU: 3 * ms}
	broken := &Step{ID: "d", Label: "obj/broken.o", Mnemonic: "cxx", Kind: "cxx rule", Output: "obj/broken.o",
		Begin: 30 * ms, End: 40 * ms, Runner: RunnerRemote, Failed: true,
		Failure: &Failure{Desc: "CXX obj/broken.o", Status: 1, Output: "error: boom"}}
	return &Build{
		Steps:        []*Step{compile, link, stamp, broken},
		CriticalPath: []*Step{compile, link, stamp},
		Wall:         120 * ms,
		Analysis:     29 * ms,
	}
}

// fakeTool reports a fixed build.
type fakeTool struct{ build *Build }

func (fakeTool) Prepare(args []string) ([]string, func()) { return args, func() {} }
func (f fakeTool) Collect(inv *Invocation) *Report {
	return &Report{Start: inv.Started, Build: f.build}
}

func TestCountRunners(t *testing.T) {
	want := runnerCounts{total: 4, cacheHits: 1, remote: 2, local: 1, cacheMisses: 1}
	if got := countRunners(helloBuild().Steps); got != want {
		t.Errorf("countRunners = %+v, want %+v", got, want)
	}
}

// A target Buck2 was asked for can be up to date, or fail because of a
// dependency. Neither has steps of its own.
func TestTargetsWithoutStepsAreReported(t *testing.T) {
	build := helloBuild()
	build.Targets = []*Target{{Label: "//:up_to_date", Kind: "filegroup rule"}, {Label: "//:all", Failure: "dependency failed"}, {Label: "hello", Kind: "binary rule"}}
	targets := summarizeTargets(time.Unix(1000, 0), build)
	if len(targets) != 6 {
		t.Fatalf("targets = %d, want 4 with steps and 2 without", len(targets))
	}
	if targets[1].kind != "binary rule" || targets[1].steps != 1 {
		t.Errorf("hello = %+v, want its steps and the given kind", targets[1])
	}
	if got := targets[4]; got.failed != 0 || got.kind != "filegroup rule" || !got.first.Equal(got.last) {
		t.Errorf("up-to-date target = %+v", got)
	}
	if msg := targetCompletedEvent(targets[5], "buck2").GetCompleted().GetFailureDetail().GetMessage(); msg != "dependency failed" {
		t.Errorf("failed target message = %q", msg)
	}
}

// A daemon that the build started can hold on to its output.
func TestRunDoesNotWaitForBackgroundProcesses(t *testing.T) {
	begin := time.Now()
	code := runBuild(context.Background(), []string{"sh", "-c", `sleep 60 & echo "$GREETING"`}, []string{"GREETING=hi"}, &Invocation{}, &reporter{
		opts: &Options{FlushTimeout: time.Millisecond}, tool: fakeTool{},
		pub:  newPublisher(buildpb.NewPublishBuildEventClient(dialFakeBES(t, &fakeBES{})), metadata.MD{}, "", "b", "i"),
		stop: make(chan struct{}), stopped: make(chan struct{}),
	})
	if elapsed := time.Since(begin); code != 0 || elapsed > 3*outputGrace {
		t.Errorf("exit code %d after %s, want 0 soon after the build exits", code, elapsed)
	}
}

func TestCriticalPathLog(t *testing.T) {
	log := criticalPathLog(helloBuild().CriticalPath)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 4 {
		t.Fatalf("critical path = %q, want a header and 3 steps", log)
	}
	if !strings.HasPrefix(lines[0], "Critical Path: 0.09s, Remote (96.59% of the time)") {
		t.Errorf("header = %q", lines[0])
	}
	if !strings.Contains(lines[1], "action 'cxx obj/main.o'") ||
		!strings.Contains(lines[2], "Remote (100.00% of the time): [queue: 0.50%") ||
		!strings.Contains(lines[3], "action 'stamp all.stamp'") {
		t.Errorf("entries = %q", lines[1:])
	}
}

func TestSummarizeTargetsUsesStepTimesAndFailures(t *testing.T) {
	start := time.Unix(1000, 0)
	targets := summarizeTargets(start, helloBuild())
	if len(targets) != 4 {
		t.Fatalf("targets = %d, want 4", len(targets))
	}
	link := targets[1]
	if link.label != "hello" || link.kind != "link rule" ||
		link.first != start.Add(35*time.Millisecond) || link.last != start.Add(115*time.Millisecond) {
		t.Errorf("link target = %+v", link)
	}
	broken := targets[3]
	if broken.failed != 1 || !strings.Contains(broken.failure, "boom") {
		t.Errorf("broken target = %+v, want the step's failure output", broken)
	}
	ev := targetCompletedEvent(broken, "buck2")
	if ev.GetCompleted().GetSuccess() || !strings.Contains(ev.GetCompleted().GetFailureDetail().GetMessage(), "boom") {
		t.Errorf("TargetComplete = %v", ev)
	}
}

// fakeBES records events and drops the first stream after a few acks, to
// check that the publisher resends unacknowledged events.
type fakeBES struct {
	buildpb.UnimplementedPublishBuildEventServer
	mu         sync.Mutex
	lifecycle  []*buildpb.PublishLifecycleEventRequest
	seqs       []int64
	events     []*buildpb.BuildEvent
	streams    int
	failFirstN int
	// failEveryN drops every stream after it has received this many events.
	failEveryN int
	headers    metadata.MD
	// stall makes the server stop acknowledging tool events and hang the
	// final lifecycle event until the client gives up.
	stall bool
}

func (f *fakeBES) PublishLifecycleEvent(ctx context.Context, req *buildpb.PublishLifecycleEventRequest) (*emptypb.Empty, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lifecycle = append(f.lifecycle, req)
	f.headers, _ = metadata.FromIncomingContext(ctx)
	stall := f.stall && req.GetBuildEvent().GetSequenceNumber() == 2
	f.mu.Unlock()
	if stall {
		<-ctx.Done()
		f.mu.Lock()
		return nil, ctx.Err()
	}
	f.mu.Lock()
	return &emptypb.Empty{}, nil
}

func (f *fakeBES) PublishBuildToolEventStream(stream buildpb.PublishBuildEvent_PublishBuildToolEventStreamServer) error {
	f.mu.Lock()
	f.streams++
	first := f.streams == 1
	f.mu.Unlock()
	received := 0
	for {
		req, err := stream.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		received++
		if f.stall {
			continue
		}
		if first && f.failFirstN > 0 && received > f.failFirstN {
			return io.ErrUnexpectedEOF
		}
		if f.failEveryN > 0 && received > f.failEveryN {
			return io.ErrUnexpectedEOF
		}
		obe := req.GetOrderedBuildEvent()
		f.mu.Lock()
		f.seqs = append(f.seqs, obe.GetSequenceNumber())
		f.events = append(f.events, obe.GetEvent())
		f.mu.Unlock()
		if err := stream.Send(&buildpb.PublishBuildToolEventStreamResponse{
			StreamId: obe.GetStreamId(), SequenceNumber: obe.GetSequenceNumber(),
		}); err != nil {
			return err
		}
	}
}

// dialFakeBES serves fake over an in-memory listener and returns a client
// connection to it.
func dialFakeBES(t *testing.T, fake *fakeBES) *grpc.ClientConn {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	buildpb.RegisterPublishBuildEventServer(server, fake)
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestPublisherResendsAfterStreamFailure(t *testing.T) {
	fake := &fakeBES{failFirstN: 2}
	conn := dialFakeBES(t, fake)

	ctx := context.Background()
	pub := newPublisher(buildpb.NewPublishBuildEventClient(conn), metadata.Pairs("x-forwarded-user", "dev"), "proj", "build", "inv")
	if err := pub.lifecycle(ctx, 1, time.Now(), invocationStarted()); err != nil {
		t.Fatal(err)
	}
	pub.start(ctx)
	for i := range 5 {
		if err := pub.send(progressEvent(int32(i), "line\n", ""), time.Time{}); err != nil { //nolint:gosec // G115: tiny test counts
			t.Fatal(err)
		}
	}
	finishCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pub.finish(finishCtx); err != nil {
		t.Fatal(err)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.streams < 2 {
		t.Errorf("streams = %d, want a reconnect", fake.streams)
	}
	// Events 1-2 were acked on the first stream; 3-6 (5 progress events plus
	// ComponentStreamFinished) must arrive on the second, in order.
	if want := []int64{1, 2, 3, 4, 5, 6}; !reflect.DeepEqual(fake.seqs, want) {
		t.Errorf("acked sequence numbers = %v, want %v", fake.seqs, want)
	}
	if len(fake.lifecycle) != 1 || fake.lifecycle[0].GetProjectId() != "proj" ||
		fake.lifecycle[0].GetBuildEvent().GetStreamId().GetInvocationId() != "inv" {
		t.Errorf("lifecycle = %v", fake.lifecycle)
	}
	if got := fake.headers.Get("x-forwarded-user"); len(got) != 1 || got[0] != "dev" {
		t.Errorf("x-forwarded-user = %q", got)
	}
}

func TestFinishedEventMapsExitCodes(t *testing.T) {
	at := time.Now()
	for _, tt := range []struct {
		result Result
		name   string
		code   int32
	}{
		{Result{ExitCode: 0}, "SUCCESS", 0},
		{Result{ExitCode: 1}, "BUILD_FAILURE", 1},
		{Result{TestsFailed: true}, "TESTS_FAILED", 3},
		{Result{ExitCode: 130, Interrupted: true}, "INTERRUPTED", 8},
	} {
		ev := finishedEvent(at, "buck2", tt.result, nil)
		got := ev.GetFinished().GetExitCode()
		if got.GetName() != tt.name || got.GetCode() != tt.code {
			t.Errorf("exit %d: got %s/%d, want %s/%d", tt.result.ExitCode, got.GetName(), got.GetCode(), tt.name, tt.code)
		}
	}
}

func TestBuildProfileIsBazelShaped(t *testing.T) {
	inv := &Invocation{ID: "inv-1", Tool: "buck2", ToolVersion: "buck2 2026-12-10-9f6389dc"}
	start := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	gz, err := buildProfile(inv, start, helloBuild())
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	var p traceProfile
	if err := json.NewDecoder(zr).Decode(&p); err != nil {
		t.Fatal(err)
	}
	if p.OtherData["date"] != "2026-10-30T12:00:00Z" || p.OtherData["build_id"] != "inv-1" {
		t.Errorf("otherData = %v", p.OtherData)
	}
	counts := map[string]int{}
	for _, e := range p.TraceEvents {
		counts[e.Cat+"/"+e.Ph]++
		if e.Cat == categoryAction {
			if e.Args["mnemonic"] == "" || e.Args["target"] == "" || e.Args["target_label"] == "" || e.Out == "" || e.Ts <= 0 || e.Dur <= 0 {
				t.Errorf("action event the parser would drop: %+v", e)
			}
		}
	}
	for key, want := range map[string]int{
		"action processing/X":                  4,
		"critical path component/X":            3,
		"remote execution queuing time/X":      1,
		"remote execution process wall time/X": 1,
		"remote action cache check/X":          2,
		"build phase marker/i":                 6,
	} {
		if counts[key] != want {
			t.Errorf("%s events = %d, want %d", key, counts[key], want)
		}
	}
	if counts["/C"] == 0 {
		t.Error("no action count counter events")
	}
}

func TestSIGTERMIsForwardedToTheBuild(t *testing.T) {
	signals := make(chan chan<- os.Signal, 1)
	saved := notifySignals
	notifySignals = func(c chan<- os.Signal) { signals <- c }
	t.Cleanup(func() { notifySignals = saved })

	started := filepath.Join(t.TempDir(), "started")
	// Exits 0 only once it gets SIGTERM; without forwarding it never exits.
	script := `trap 'exit 0' TERM; touch "$1"; while :; do sleep 0.05; done`
	done := make(chan int, 1)
	go func() {
		done <- runBuild(context.Background(), []string{"sh", "-c", script, "sh", started}, nil, &Invocation{}, nil)
	}()

	c := <-signals
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("build never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c <- syscall.SIGTERM
	select {
	case code := <-done:
		// The build exited 0 after the signal; the wrapper still reports it
		// as interrupted, the way a shell would.
		if code != 128+int(syscall.SIGTERM) {
			t.Errorf("exit code = %d, want %d", code, 128+int(syscall.SIGTERM))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("build kept running after SIGTERM")
	}
}

func TestInterruptedBuildReportsOneExitCode(t *testing.T) {
	result := Result{ExitCode: 130, Interrupted: true}
	finished := finishedEvent(time.Now(), "buck2", result, nil).GetFinished().GetExitCode()
	status := invocationFinished(result).GetInvocationAttemptFinished().GetInvocationStatus()
	if finished.GetCode() != 8 || status.GetBuildToolExitCode().GetValue() != 8 {
		t.Errorf("Finished code %d, lifecycle code %d; want 8 for both", finished.GetCode(), status.GetBuildToolExitCode().GetValue())
	}
	if status.GetResult() != buildpb.BuildStatus_CANCELLED {
		t.Errorf("lifecycle result = %v, want CANCELLED", status.GetResult())
	}
	failed := invocationFinished(Result{ExitCode: 2}).GetInvocationAttemptFinished().GetInvocationStatus()
	if failed.GetBuildToolExitCode().GetValue() != 1 || failed.GetResult() != buildpb.BuildStatus_COMMAND_FAILED {
		t.Errorf("failed build status = %v", failed)
	}
}

func TestFinishBuildHonorsFlushTimeout(t *testing.T) {
	fake := &fakeBES{stall: true}
	conn := dialFakeBES(t, fake)
	ctx := context.Background()
	pub := newPublisher(buildpb.NewPublishBuildEventClient(conn), metadata.MD{}, "proj", "build", "inv")
	if err := pub.lifecycle(ctx, 1, time.Now(), invocationStarted()); err != nil {
		t.Fatal(err)
	}
	pub.start(ctx)
	r := &reporter{
		opts:    &Options{FlushTimeout: 100 * time.Millisecond},
		pub:     pub,
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}
	inv := &Invocation{ID: "inv", Started: time.Now()}
	r.tool = fakeTool{}

	begin := time.Now()
	r.finishBuild(ctx, inv, Result{})
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Errorf("finishBuild took %s with a 100ms flush timeout", elapsed)
	}
}

func TestConsoleWithoutReportingDoesNotBuffer(t *testing.T) {
	var out, errOut bytes.Buffer
	c := newConsole(&out, &errOut, false)
	_, _ = c.Stdout.Write([]byte("hello\n"))
	_, _ = c.Stderr.Write([]byte("oops\n"))
	if stdout, stderr := c.take(); stdout != "" || stderr != "" {
		t.Errorf("unreported output kept: %q %q", stdout, stderr)
	}
	if out.String() != "hello\n" || errOut.String() != "oops\n" {
		t.Errorf("terminal got %q %q", out.String(), errOut.String())
	}
	buffered := newConsole(io.Discard, io.Discard, true)
	_, _ = buffered.Stdout.Write([]byte("line\n"))
	if stdout, _ := buffered.take(); stdout != "line\n" {
		t.Errorf("buffered console take = %q", stdout)
	}
}

type stalledByteStream struct {
	bspb.UnimplementedByteStreamServer
}

func (s *stalledByteStream) Write(stream bspb.ByteStream_WriteServer) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func TestFinishBuildHungProfileUploadDoesNotStarveLifecycle(t *testing.T) {
	casLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	casServer := grpc.NewServer()
	bspb.RegisterByteStreamServer(casServer, &stalledByteStream{})
	go func() { _ = casServer.Serve(casLis) }()
	t.Cleanup(casServer.Stop)

	fake := &fakeBES{}
	conn := dialFakeBES(t, fake)
	ctx := context.Background()
	pub := newPublisher(buildpb.NewPublishBuildEventClient(conn), metadata.MD{}, "proj", "build", "inv-1")
	if err := pub.lifecycle(ctx, 1, time.Now(), invocationStarted()); err != nil {
		t.Fatal(err)
	}
	pub.start(ctx)

	inv := &Invocation{ID: "inv-1", BuildID: "build", Started: time.Now()}
	build := helloBuild()
	build.CAS = &CASTarget{Address: casLis.Addr().String(), Insecure: true}
	r := &reporter{
		tool:    fakeTool{build: build},
		opts:    &Options{FlushTimeout: 200 * time.Millisecond},
		pub:     pub,
		stop:    make(chan struct{}),
		stopped: make(chan struct{}),
	}

	begin := time.Now()
	r.finishBuild(ctx, inv, Result{ExitCode: 1})
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Errorf("finishBuild took %s with a 200ms flush timeout", elapsed)
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.lifecycle) != 2 || fake.lifecycle[1].GetBuildEvent().GetSequenceNumber() != 2 {
		t.Errorf("lifecycle events = %d, want InvocationAttemptStarted and InvocationAttemptFinished", len(fake.lifecycle))
	}
	if len(fake.seqs) == 0 {
		t.Error("tool stream events were starved by the hung CAS profile upload")
	}
}

func TestBuildProfilePhaseEventsStayWithinActionSpan(t *testing.T) {
	const ms = time.Millisecond
	step := Step{
		Mnemonic: "cxx", Output: "obj/a.o", Runner: RunnerRemote, End: 10 * ms,
		CacheCheck: 2 * ms, Queue: 3 * ms, Fetch: 2 * ms, Exec: 5 * ms, Upload: 2 * ms,
	}
	actionStart, actionDur := stepSpan(&step)
	actionEnd := actionStart + actionDur
	phases := stepPhaseEvents(&step, firstLaneTid)
	if len(phases) == 0 {
		t.Fatal("expected phase events")
	}
	for _, ev := range phases {
		if ev.Ts < actionStart || ev.Ts+ev.Dur > actionEnd {
			t.Errorf("phase %q [%d, %d] overflows action [%d, %d]", ev.Cat, ev.Ts, ev.Ts+ev.Dur, actionStart, actionEnd)
		}
	}
}

func TestFailureMessageHasNoTerminalCodes(t *testing.T) {
	f := &Failure{Desc: "//a:b (rustc)", Status: 1, Output: "\x1b[1m\x1b[91merror[E0308]\x1b[0m\x1b[1m: mismatched types\x1b[0m\n"}
	if got, want := f.Message(), "//a:b (rustc) failed (exit 1)\nerror[E0308]: mismatched types"; got != want {
		t.Errorf("message = %q, want %q", got, want)
	}
}

func TestTruncateKeepsCharactersWhole(t *testing.T) {
	s := strings.Repeat("a", 9) + "‘quoted’"
	got := truncate(s, 10) // byte 10 is inside the 3-byte ‘
	if !utf8.ValidString(got) || !strings.HasPrefix(got, strings.Repeat("a", 9)+"\n") {
		t.Errorf("truncate = %q, want 9 a's then the truncation note", got)
	}
}

func TestPublisherSendsEventsWithInvalidUTF8(t *testing.T) {
	fake := &fakeBES{}
	conn := dialFakeBES(t, fake)
	ctx := context.Background()
	pub := newPublisher(buildpb.NewPublishBuildEventClient(conn), metadata.MD{}, "proj", "build", "inv")
	pub.start(ctx)
	if err := pub.send(progressEvent(0, "bad \xff byte\n", ""), time.Time{}); err != nil {
		t.Fatalf("send with invalid UTF-8: %v", err)
	}
	finishCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pub.finish(finishCtx); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	var be bes.BuildEvent
	if err := fake.events[0].GetBazelEvent().UnmarshalTo(&be); err != nil {
		t.Fatal(err)
	}
	if got := be.GetProgress().GetStdout(); got != "bad � byte\n" {
		t.Errorf("stdout = %q", got)
	}
}

func TestConsoleHoldsBackACutOffCharacter(t *testing.T) {
	c := newConsole(io.Discard, io.Discard, true)
	quote := []byte("‘") // 3 bytes
	_, _ = c.Stdout.Write(append([]byte("x"), quote[:2]...))
	if got, _ := c.take(); got != "x" {
		t.Errorf("first take = %q, want the complete part only", got)
	}
	_, _ = c.Stdout.Write(quote[2:])
	if got, _ := c.take(); got != "‘" {
		t.Errorf("second take = %q, want the completed character", got)
	}
}

func TestHelperURI(t *testing.T) {
	for in, want := range map[string]string{
		"grpcs://bes.example.com:443": "https://bes.example.com:443",
		"grpc://localhost:8985":       "http://localhost:8985",
		"bes.example.com:443":         "https://bes.example.com:443",
	} {
		if got := helperURI(in); got != want {
			t.Errorf("helperURI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHelperCredentialsRerunHelperWhenHeadersExpire(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	helper := filepath.Join(dir, "helper")
	script := "#!/bin/sh\necho x >> " + count + "\n" +
		`echo '{"headers":{"Authorization":["Bearer t"]},"expires":"2026-01-01T01:00:00Z"}'` + "\n"
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil { //nolint:gosec // G306: test helper must be executable
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newHelperCredentials(helper, "grpcs://bes.example.com")
	c.now = func() time.Time { return now }
	calls := func() int {
		b, _ := os.ReadFile(count) //nolint:gosec // G304: test file
		return strings.Count(string(b), "x")
	}

	for range 2 {
		md, err := c.GetRequestMetadata(context.Background())
		if err != nil || md["authorization"] != "Bearer t" {
			t.Fatalf("GetRequestMetadata = %v, %v", md, err)
		}
	}
	if calls() != 1 {
		t.Errorf("helper ran %d times before expiry, want 1", calls())
	}
	now = now.Add(time.Hour)
	if _, err := c.GetRequestMetadata(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls() != 2 {
		t.Errorf("helper ran %d times after expiry, want 2", calls())
	}
	if !c.RequireTransportSecurity() {
		t.Error("credential helper headers must not go over plaintext")
	}
}

// A helper that gives no "expires" but returns a JWT is rerun shortly before
// the JWT expires, not after the default cache duration.
func TestHelperCredentialsUseJWTExpiry(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	helper := filepath.Join(dir, "helper")
	// exp 1767229200 is 2026-01-01T01:00:00Z.
	jwt := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1767229200}`)) + ".sig"
	script := "#!/bin/sh\necho x >> " + count + "\n" +
		`echo '{"headers":{"x-hermetiq-m2m-access-token":["` + jwt + `"]}}'` + "\n"
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil { //nolint:gosec // G306: test helper must be executable
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newHelperCredentials(helper, "grpcs://bes.example.com")
	c.now = func() time.Time { return now }
	runs := func() int {
		b, _ := os.ReadFile(count) //nolint:gosec // G304: test file
		return strings.Count(string(b), "x")
	}
	get := func() {
		t.Helper()
		if _, err := c.GetRequestMetadata(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	get()
	now = now.Add(59 * time.Minute) // past the 30-minute default, before exp
	get()
	if runs() != 1 {
		t.Errorf("helper ran %d times before the JWT expired, want 1", runs())
	}
	now = now.Add(45 * time.Second) // within the refresh slack
	get()
	if runs() != 2 {
		t.Errorf("helper ran %d times near the JWT's expiry, want 2", runs())
	}
}

// A failing helper isn't rerun for every call.
func TestHelperCredentialsBackOff(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	helper := filepath.Join(dir, "helper")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\necho x >> "+count+"\nexit 1\n"), 0o700); err != nil { //nolint:gosec // G306: test helper must be executable
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newHelperCredentials(helper, "grpcs://bes.example.com")
	c.stderr = io.Discard
	c.now = func() time.Time { return now }
	runs := func() int {
		b, _ := os.ReadFile(count) //nolint:gosec // G304: test file
		return strings.Count(string(b), "x")
	}
	for range 3 {
		if _, err := c.GetRequestMetadata(context.Background()); err == nil {
			t.Fatal("no error from a failing helper")
		}
	}
	if runs() != 1 {
		t.Fatalf("helper ran %d times within the back-off, want 1", runs())
	}
	now = now.Add(helperRetryMin)
	_, _ = c.GetRequestMetadata(context.Background())
	if runs() != 2 {
		t.Fatalf("helper ran %d times after the back-off, want 2", runs())
	}
}

func TestCollectEnvironmentRepoURLNeverCarriesCredential(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for origin, want := range map[string]string{
		"https://u:V10DUMMY^x@example.invalid/org/repo.git":    "https://example.invalid/org/repo.git",
		"https://u:12/V10DUMMY@example.invalid/org/repo.git":   "",
		"https://u:p@ss/V10DUMMY@example.invalid/org/repo.git": "",
	} {
		root := t.TempDir()
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
			if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v: %s", args, err, out)
			}
		}
		inv := &Invocation{}
		inv.CollectEnvironment(context.Background(), root, nil)
		got, set := inv.Metadata["REPO_URL"]
		if want == "" && set {
			t.Errorf("origin %q: REPO_URL = %q, want omitted", origin, got)
		} else if want != "" && got != want {
			t.Errorf("origin %q: REPO_URL = %q, want %q", origin, got, want)
		}
	}
}

func TestPublisherSurvivesRepeatedStreamResets(t *testing.T) {
	old := reconnectBackoff
	reconnectBackoff = time.Millisecond
	t.Cleanup(func() { reconnectBackoff = old })

	fake := &fakeBES{failEveryN: 2}
	conn := dialFakeBES(t, fake)
	ctx := context.Background()
	pub := newPublisher(buildpb.NewPublishBuildEventClient(conn), metadata.MD{}, "proj", "build", "inv")
	pub.start(ctx)
	// Every stream acknowledges two events and then drops, so this needs far
	// more than maxReconnects streams in total.
	for i := range 3 * maxReconnects {
		if err := pub.send(progressEvent(int32(i), "line\n", ""), time.Time{}); err != nil { //nolint:gosec // G115: tiny test counts
			t.Fatal(err)
		}
	}
	finishCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := pub.finish(finishCtx); err != nil {
		t.Fatalf("finish after periodic stream resets: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.streams <= maxReconnects+1 {
		t.Errorf("streams = %d; the test needs more than maxReconnects+1 to mean anything", fake.streams)
	}
}

func TestBuildMetricsEvent(t *testing.T) {
	build := helloBuild()
	build.Steps[0].Package = "base"
	build.Steps[1].Package = "chrome"
	ev := buildMetricsEvent(time.Unix(1000, 0), build).GetBuildMetrics()
	timing := ev.GetTimingMetrics()
	if timing.GetAnalysisPhaseTimeInMs() != 29 || timing.GetExecutionPhaseTimeInMs() != 91 || timing.GetWallTimeInMs() != 120 {
		t.Errorf("TimingMetrics = %+v, want analysis=29ms execution=91ms wall=120ms", timing)
	}
	if got := ev.GetPackageMetrics().GetPackagesLoaded(); got != 2 {
		t.Errorf("PackagesLoaded = %d, want 2", got)
	}
}

func TestSanitizeUTF8MapKeysAndFinalConsoleDrain(t *testing.T) {
	inv := &Invocation{
		Metadata: map[string]string{
			"bad\xffkey": "bad\xfeval",
		},
	}
	ev := buildMetadataEvent(inv)
	sanitizeUTF8(ev)
	md := ev.GetBuildMetadata().GetMetadata()
	if md["bad\ufffdkey"] != "bad\ufffdval" {
		t.Errorf("sanitized map = %v", md)
	}

	c := newConsole(io.Discard, io.Discard, true)
	quote := []byte("‘") // 3-byte UTF-8 rune
	_, _ = c.Stdout.Write(quote[:2])
	if got, _ := c.take(); got != "" {
		t.Errorf("take before completion = %q, want empty", got)
	}
	if got, _ := c.drain(); got != string(quote[:2]) {
		t.Errorf("drain on exit = %q, want remaining partial rune bytes", got)
	}
}

func TestSanitizeRepoURLAndRequestMetadataValidation(t *testing.T) {
	for in, want := range map[string]string{
		"https://x-access-token:ghs_secret@github.com/org/repo.git": "https://github.com/org/repo.git",
		"https://token@github.com/org/repo.git":                     "https://github.com/org/repo.git",
		"ssh://git:secret@github.com/org/repo.git":                  "ssh://git@github.com/org/repo.git",
		"ssh://git@github.com/org/repo.git":                         "ssh://git@github.com/org/repo.git",
		"git@github.com:org/repo.git":                               "git@github.com:org/repo.git",
		"https://github.com/org/repo.git":                           "https://github.com/org/repo.git",
		"https://host:8443/org/repo.git?ref=main#top":               "https://host:8443/org/repo.git?ref=main#top",
		// url.Parse rejects these; the secret must still be stripped.
		"https://u:V10DUMMY^x@example.invalid/org/repo.git":   "https://example.invalid/org/repo.git",
		"https://u:V10DUMMY\"x@example.invalid/org/repo.git":  "https://example.invalid/org/repo.git",
		"https://u:V10 DUMMY@example.invalid/org/repo.git":    "https://example.invalid/org/repo.git",
		"https://u:V10DUMMY%g1@example.invalid/org/repo.git":  "https://example.invalid/org/repo.git",
		"https://u:V10DUMMY@example.invalid:abc/org/repo.git": "https://example.invalid:abc/org/repo.git",
		"HTTPS://u:V10DUMMY|x@example.invalid/org/repo.git":   "HTTPS://example.invalid/org/repo.git",
		"https://u:p@ss:V10DUMMY@example.invalid/org/repo":    "https://example.invalid/org/repo",
		"ssh://git:V10DUMMY^x@example.invalid/org/repo.git":   "ssh://git@example.invalid/org/repo.git",
	} {
		if got, ok := sanitizeRepoURL(in); !ok || got != want {
			t.Errorf("sanitizeRepoURL(%q) = %q, %v, want %q, true", in, got, ok, want)
		}
	}
	// An '@' outside the delimited authority cannot be separated from the
	// host safely (url.Parse accepts the first form with User == nil), so
	// REPO_URL is omitted.
	for _, in := range []string{
		"https://u:12/V10DUMMY@example.invalid/org/repo.git",
		"https://u:V10/DUMMY@example.invalid/org/repo.git",
		"https://u:V10?DUMMY@example.invalid/org/repo.git",
		"https://u:V10#DUMMY@example.invalid/org/repo.git",
		// An '@' inside the authority does not make a later one safe.
		"https://u:p@ss/V10DUMMY@example.invalid/org/repo.git",
		"https://u:p@ss?V10DUMMY@example.invalid/org/repo.git",
		"https://u:p@ss#V10DUMMY@example.invalid/org/repo.git",
		"ssh://git:p@ss/V10DUMMY@example.invalid/org/repo.git",
	} {
		if got, ok := sanitizeRepoURL(in); ok || got != "" {
			t.Errorf("sanitizeRepoURL(%q) = %q, %v, want omitted", in, got, ok)
		}
	}
	if _, err := requestMetadata(&Options{Headers: []string{"=value"}}); err == nil {
		t.Error("requestMetadata accepted empty header name")
	}
}

type memoryByteStream struct {
	bspb.UnimplementedByteStreamServer
	mu       sync.Mutex
	resource string
	data     []byte
}

func (m *memoryByteStream) Write(stream bspb.ByteStream_WriteServer) error {
	var buf bytes.Buffer
	var res string
	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if req.GetResourceName() != "" {
			res = req.GetResourceName()
		}
		buf.Write(req.GetData())
		if req.GetFinishWrite() {
			break
		}
	}
	m.mu.Lock()
	m.resource = res
	m.data = buf.Bytes()
	m.mu.Unlock()
	return stream.SendAndClose(&bspb.WriteResponse{CommittedSize: int64(buf.Len())})
}

func TestUploadBlobWritesProfileToCAS(t *testing.T) {
	casLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cas := &memoryByteStream{}
	casServer := grpc.NewServer()
	bspb.RegisterByteStreamServer(casServer, cas)
	go func() { _ = casServer.Serve(casLis) }()
	t.Cleanup(casServer.Stop)

	target := CASTarget{Address: casLis.Addr().String(), Instance: "proj-1", Insecure: true}
	payload := []byte("profile-bytes")
	uri, err := uploadBlob(context.Background(), target, "", payload)
	if err != nil {
		t.Fatalf("uploadBlob: %v", err)
	}
	if !strings.HasPrefix(uri, "bytestream://"+casLis.Addr().String()+"/proj-1/blobs/") || !strings.HasSuffix(uri, "/13") {
		t.Errorf("uri = %q", uri)
	}
	cas.mu.Lock()
	defer cas.mu.Unlock()
	if !bytes.Equal(cas.data, payload) || !strings.HasPrefix(cas.resource, "proj-1/uploads/") {
		t.Errorf("uploaded resource=%q data=%q", cas.resource, cas.data)
	}
}

func TestStepWithoutOutputStaysUsable(t *testing.T) {
	s := &Step{ID: "step-1", Label: "//base:base", Mnemonic: "action", Begin: time.Millisecond, End: 2 * time.Millisecond, Failed: true}
	ev := actionEvent(time.Unix(1000, 0), s, "buck2")
	if got := ev.GetId().GetActionCompleted().GetPrimaryOutput(); got != "step-1" {
		t.Errorf("ActionCompleted PrimaryOutput = %q, want step-1", got)
	}
	// Hermetiq matches the profile's action to the event by this name.
	if got := stepOutput(s); got != "step-1" {
		t.Errorf("profile output = %q, want the event's primary output", got)
	}
	if got := stepDescription(s); got != "action //base:base" {
		t.Errorf("description = %q, want the label", got)
	}
}

func TestNewCASTarget(t *testing.T) {
	for in, want := range map[string]CASTarget{
		"grpc://localhost:8980":     {Address: "localhost:8980", Instance: "p", Insecure: true},
		"grpcs://cas.example.com:1": {Address: "cas.example.com:1", Instance: "p"},
		"cas.example.com:1":         {Address: "cas.example.com:1", Instance: "p"},
	} {
		if got := NewCASTarget(in, "p", false); *got != want {
			t.Errorf("NewCASTarget(%q) = %+v, want %+v", in, *got, want)
		}
	}
	if got := NewCASTarget("", "p", false); got != nil {
		t.Errorf("no address gave %+v, want nil", got)
	}
	if uri := (CASTarget{Address: "localhost:8980", Instance: "p"}).bytestreamURI("abc", 42); uri != "bytestream://localhost:8980/p/blobs/abc/42" {
		t.Errorf("bytestreamURI = %q", uri)
	}
}
