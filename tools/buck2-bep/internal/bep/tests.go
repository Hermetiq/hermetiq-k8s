package bep

import (
	"cmp"
	"context"
	"log"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	bes "github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/build_event_stream"
)

// Test is one run of a test target. A target that ran more than once, such as
// once per test case, is reported as a test with shards.
type Test struct {
	Label  string
	Kind   string // rule kind of the target, "python_test rule"
	Status bes.TestStatus

	Begin, End time.Duration
	// Duration is how long the test took, without waiting to be started.
	Duration time.Duration

	Strategy string // "remote", "local" or "worker"
	Cached   bool   // the result came from the remote cache
	ExitCode int32
	// The parts of Duration, if known.
	Queue, Fetch, Exec, Upload time.Duration

	Details string // which test cases failed, or why it didn't run
	Log     string
}

// maxTestLogs limits how many logs are uploaded, as each takes a request.
const maxTestLogs = 100

// uploadTestLogs stores the logs of tests that didn't pass in the build's CAS,
// and returns their URIs. Hermetiq keeps a test's log only as a bytestream://
// file.
func (r *reporter) uploadTestLogs(ctx context.Context, b *Build) map[*Test]string {
	uris := map[*Test]string{}
	if b.CAS == nil {
		return uris
	}
	for _, t := range b.Tests {
		if t.Log == "" || t.Status == bes.TestStatus_PASSED {
			continue
		}
		if len(uris) == maxTestLogs {
			log.Printf("uploaded the logs of the first %d tests that didn't pass", maxTestLogs)
			break
		}
		uri, err := uploadBlob(ctx, *b.CAS, r.opts.CredentialHelper, []byte(t.Log))
		if err != nil {
			log.Printf("upload test log: %v", err)
			break // The next one would fail as well.
		}
		uris[t] = uri
	}
	return uris
}

func testResultID(label, configuration string, shard int32) *bes.BuildEventId {
	return &bes.BuildEventId{Id: &bes.BuildEventId_TestResult{TestResult: &bes.BuildEventId_TestResultId{
		Label: label, Run: 1, Shard: shard, Attempt: 1,
		Configuration: &bes.BuildEventId_ConfigurationId{Id: configuration},
	}}}
}

func testSummaryID(label, configuration string) *bes.BuildEventId {
	return &bes.BuildEventId{Id: &bes.BuildEventId_TestSummary{TestSummary: &bes.BuildEventId_TestSummaryId{
		Label: label, Configuration: &bes.BuildEventId_ConfigurationId{Id: configuration},
	}}}
}

// testChildren are the events that follow the completion of a test target.
func testChildren(t *targetSummary, configuration string) []*bes.BuildEventId {
	if len(t.tests) == 0 {
		return nil
	}
	var ids []*bes.BuildEventId
	for i := range t.tests {
		ids = append(ids, testResultID(t.label, configuration, int32(i+1))) //nolint:gosec // G115: a count of test runs
	}
	return append(ids, testSummaryID(t.label, configuration))
}

func testResultEvent(start time.Time, t *Test, configuration string, shard int32, logURI string) *bes.BuildEvent {
	timing := &bes.TestResult_ExecutionInfo_TimingBreakdown{Name: "totalTime", Time: durationpb.New(t.Duration)}
	for _, p := range []struct {
		name string
		took time.Duration
	}{{"queueTime", t.Queue}, {"fetchTime", t.Fetch}, {"executionWallTime", t.Exec}, {"uploadTime", t.Upload}} {
		if p.took > 0 {
			timing.Child = append(timing.Child, &bes.TestResult_ExecutionInfo_TimingBreakdown{Name: p.name, Time: durationpb.New(p.took)})
		}
	}
	return &bes.BuildEvent{
		Id: testResultID(t.Label, configuration, shard),
		Payload: &bes.BuildEvent_TestResult{TestResult: &bes.TestResult{
			Status:              t.Status,
			StatusDetails:       truncate(t.Details, maxStepOutput),
			TestAttemptStart:    timestamppb.New(start.Add(t.Begin)),
			TestAttemptDuration: durationpb.New(t.Duration),
			TestActionOutput:    testLog(t, logURI),
			ExecutionInfo: &bes.TestResult_ExecutionInfo{
				Strategy:        t.Strategy,
				CachedRemotely:  t.Cached,
				ExitCode:        t.ExitCode,
				TimingBreakdown: timing,
			},
		}},
	}
}

// testLog is the log of a test that didn't pass, inline if it wasn't uploaded.
func testLog(t *Test, uri string) []*bes.File {
	switch {
	case uri != "":
		return []*bes.File{{Name: "test.log", File: &bes.File_Uri{Uri: uri}}}
	case t.Log != "" && t.Status != bes.TestStatus_PASSED:
		return []*bes.File{{Name: "test.log", File: &bes.File_Contents{Contents: []byte(truncate(t.Log, maxStepOutput))}}}
	}
	return nil
}

// statusOrder has the statuses from best to worst.
var statusOrder = []bes.TestStatus{
	bes.TestStatus_NO_STATUS, bes.TestStatus_PASSED, bes.TestStatus_FLAKY, bes.TestStatus_INCOMPLETE,
	bes.TestStatus_FAILED_TO_BUILD, bes.TestStatus_REMOTE_FAILURE, bes.TestStatus_TIMEOUT, bes.TestStatus_FAILED,
}

// WorstStatus is the status of a test made up of parts with these statuses.
func WorstStatus(statuses ...bes.TestStatus) bes.TestStatus {
	if len(statuses) == 0 {
		return bes.TestStatus_NO_STATUS
	}
	return slices.MaxFunc(statuses, func(a, b bes.TestStatus) int {
		return cmp.Compare(slices.Index(statusOrder, a), slices.Index(statusOrder, b))
	})
}

func testSummaryEvent(start time.Time, target *targetSummary, configuration string, logURIs map[*Test]string) *bes.BuildEvent {
	first, last := target.tests[0].Begin, target.tests[0].End
	summary := &bes.TestSummary{
		RunCount:     1,
		AttemptCount: 1,
		ShardCount:   int32(len(target.tests)), //nolint:gosec // G115: a count of test runs
	}
	var total time.Duration
	for _, t := range target.tests {
		summary.OverallStatus = WorstStatus(summary.OverallStatus, t.Status)
		summary.TotalRunCount++
		if t.Cached {
			summary.TotalNumCached++
		}
		first, last = min(first, t.Begin), max(last, t.End)
		total += t.Duration
		summary.Failed = append(summary.Failed, testLog(t, logURIs[t])...)
	}
	summary.FirstStartTime = timestamppb.New(start.Add(first))
	summary.LastStopTime = timestamppb.New(start.Add(last))
	summary.TotalRunDuration = durationpb.New(total)
	return &bes.BuildEvent{
		Id:      testSummaryID(target.label, configuration),
		Payload: &bes.BuildEvent_TestSummary{TestSummary: summary},
	}
}
