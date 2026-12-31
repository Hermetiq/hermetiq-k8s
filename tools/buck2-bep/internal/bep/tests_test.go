package bep

import (
	"net"
	"strings"
	"testing"
	"time"

	bspb "google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"

	bes "github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/build_event_stream"
)

func TestTestEvents(t *testing.T) {
	passed := &Test{Label: "//a:t", Kind: "buck2_test rule", Status: bes.TestStatus_PASSED, Begin: time.Second, End: 2 * time.Second, Duration: time.Second, Cached: true, Log: "fine"}
	failed := &Test{Label: "//a:t", Kind: "buck2_test rule", Status: bes.TestStatus_FAILED, Begin: 2 * time.Second, End: 5 * time.Second, Duration: 3 * time.Second, Queue: time.Millisecond, Log: "boom"}
	start := time.Unix(1000, 0)
	targets := summarizeTargets(start, &Build{Tests: []*Test{passed, failed}})
	if len(targets) != 1 || targets[0].kind != "buck2_test rule" || targets[0].failed != 0 {
		t.Fatalf("targets = %+v, want one that was built", targets)
	}
	// Every result that was announced must follow, or the target looks unfinished.
	children := targetCompletedEvent(targets[0], "buck2").GetChildren()
	if len(children) != 3 || children[1].GetTestResult().GetShard() != 2 || children[2].GetTestSummary() == nil {
		t.Errorf("children = %v, want two results and a summary", children)
	}

	result := testResultEvent(start, failed, "buck2", 2, "bytestream://cas/1").GetTestResult()
	if out := result.GetTestActionOutput(); len(out) != 1 || out[0].GetName() != "test.log" || out[0].GetUri() != "bytestream://cas/1" {
		t.Errorf("output = %v, want the uploaded log", out)
	}
	if timing := result.GetExecutionInfo().GetTimingBreakdown().GetChild(); len(timing) != 1 || timing[0].GetName() != "queueTime" {
		t.Errorf("timing = %v, want only what is known", timing)
	}
	if out := testResultEvent(start, failed, "buck2", 2, "").GetTestResult().GetTestActionOutput(); len(out) != 1 || string(out[0].GetContents()) != "boom" {
		t.Errorf("output = %v, want the log inline without a CAS", out)
	}

	summary := testSummaryEvent(start, targets[0], "buck2", nil).GetTestSummary()
	if summary.GetOverallStatus() != bes.TestStatus_FAILED || summary.GetShardCount() != 2 || summary.GetTotalRunCount() != 2 || summary.GetTotalNumCached() != 1 {
		t.Errorf("summary = %v", summary)
	}
	if got := summary.GetTotalRunDuration().AsDuration(); got != 4*time.Second {
		t.Errorf("total duration = %s, want 4s", got)
	}
	if got := summary.GetLastStopTime().AsTime().Sub(start); got != 5*time.Second {
		t.Errorf("last stop = %s, want 5s", got)
	}
}

func TestOnlyLogsOfTestsThatDidNotPassAreUploaded(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	bspb.RegisterByteStreamServer(server, &memoryByteStream{})
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)

	passed := &Test{Status: bes.TestStatus_PASSED, Log: "fine"}
	failed := &Test{Status: bes.TestStatus_FAILED, Log: "boom"}
	b := &Build{CAS: &CASTarget{Address: lis.Addr().String(), Instance: "p", Insecure: true}, Tests: []*Test{passed, failed}}
	uris := (&reporter{opts: &Options{}}).uploadTestLogs(t.Context(), b)
	if len(uris) != 1 || !strings.HasPrefix(uris[failed], "bytestream://") {
		t.Errorf("uploaded %v, want the failed test's log", uris)
	}
}

func TestCommandLineNamesTheRemoteServicesInUse(t *testing.T) {
	for _, tt := range []struct {
		executor, cache string
		want            string
	}{
		{"re:1", "ac:1", "--remote_executor=re:1 --remote_cache=ac:1"},
		{"", "ac:1", "--remote_cache=ac:1"},
		{"re:1", "", "--remote_executor=re:1"},
		{"", "", ""},
	} {
		ev := commandLineEvent(&Invocation{RemoteExecutor: tt.executor, RemoteCache: tt.cache})
		var got []string
		for _, s := range ev.GetStructuredCommandLine().GetSections() {
			for _, o := range s.GetOptionList().GetOption() {
				got = append(got, o.GetCombinedForm())
			}
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("options = %q, want %q", got, tt.want)
		}
	}
}
