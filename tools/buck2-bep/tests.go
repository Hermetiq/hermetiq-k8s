package main

import (
	"slices"
	"strings"
	"time"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/bep"
	bes "github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/build_event_stream"
)

// testRunEnd is one command that ran tests of a target. The result of each test
// case is a separate event.
type testRunEnd struct {
	Suite struct {
		TestNames   []string         `json:"test_names"`
		TargetLabel *configuredLabel `json:"target_label"`
	} `json:"suite"`
	Command *commandReport `json:"command_report"`

	end  time.Time
	took time.Duration // with waiting to be started
}

type testCase struct {
	Name     string `json:"name"`
	Status   int    `json:"status"`
	Duration micros `json:"duration_us"`
	Details  string `json:"details"`
	Msg      *struct {
		Msg string `json:"msg"`
	} `json:"msg"`
	TargetLabel *configuredLabel `json:"target_label"`

	at time.Time
}

// bazelTestStatus has Bazel's name for each TestStatus in data.proto.
var bazelTestStatus = map[int]bes.TestStatus{
	1:  bes.TestStatus_PASSED,
	2:  bes.TestStatus_FAILED,
	3:  bes.TestStatus_INCOMPLETE, // skipped
	4:  bes.TestStatus_INCOMPLETE, // omitted
	5:  bes.TestStatus_FAILED,     // crashed
	6:  bes.TestStatus_TIMEOUT,
	8:  bes.TestStatus_FLAKY, // run again
	9:  bes.TestStatus_PASSED,
	10: bes.TestStatus_FAILED_TO_BUILD, // its tests couldn't be listed
	11: bes.TestStatus_REMOTE_FAILURE,
}

func (c *testCase) status() bes.TestStatus { return bazelTestStatus[c.Status] }

// testStatus is how the command ended.
func (c *commandReport) testStatus() bes.TestStatus {
	switch s := c.Status; {
	case s.Success != nil:
		return bes.TestStatus_PASSED
	case s.Failure != nil, s.WorkerFailure != nil:
		return bes.TestStatus_FAILED
	case s.Timeout != nil:
		return bes.TestStatus_TIMEOUT
	case s.Error != nil:
		return bes.TestStatus_REMOTE_FAILURE
	case s.Cancelled != nil:
		return bes.TestStatus_INCOMPLETE
	}
	return bes.TestStatus_NO_STATUS
}

// tests converts the test runs. A case without a run, such as when listing the
// tests failed, is reported on its own.
func (log *eventLog) tests(rootCell string) []*bep.Test {
	runs := map[string]int{} // by label
	for _, r := range log.testRuns {
		runs[r.Suite.TargetLabel.String()]++
	}
	cases := map[string][]*testCase{} // by label
	for _, c := range log.testCases {
		label := c.TargetLabel.String()
		cases[label] = append(cases[label], c)
	}
	var tests []*bep.Test
	used := map[*testCase]bool{}
	for _, r := range log.testRuns {
		label := r.Suite.TargetLabel.String()
		var own []*testCase
		for _, c := range cases[label] {
			if !used[c] && (runs[label] == 1 || slices.Contains(r.Suite.TestNames, c.Name)) {
				own = append(own, c)
				used[c] = true
			}
		}
		tests = append(tests, log.test(r, own, rootCell))
	}
	for _, c := range log.testCases {
		if !used[c] {
			r := &testRunEnd{end: c.at, took: c.Duration.duration()}
			r.Suite.TargetLabel = c.TargetLabel
			tests = append(tests, log.test(r, []*testCase{c}, rootCell))
		}
	}
	return tests
}

func (log *eventLog) test(r *testRunEnd, cases []*testCase, rootCell string) *bep.Test {
	label := r.Suite.TargetLabel.String()
	t := &bep.Test{
		Label:    bazelLabel(label, rootCell),
		Kind:     "buck2_test rule",
		Begin:    r.end.Add(-r.took).Sub(log.start),
		End:      r.end.Sub(log.start),
		Duration: r.took,
	}
	if kind := log.kinds[label]; strings.HasSuffix(kind, "_test") {
		t.Kind = kind + " rule"
	}

	var failed, messages []string
	for _, c := range cases {
		t.Status = bep.WorstStatus(t.Status, c.status())
		if s := c.status(); s != bes.TestStatus_PASSED && s != bes.TestStatus_FLAKY {
			failed = append(failed, c.Name)
		}
		if c.Msg != nil && c.Msg.Msg != "" {
			messages = append(messages, c.Name+": "+c.Msg.Msg)
		} else if c.Details != "" {
			messages = append(messages, c.Name+": "+c.Details)
		}
	}
	if len(failed) > 0 {
		t.Details = "failed tests: " + strings.Join(failed, ", ")
	}

	if c := r.Command; c != nil {
		// The command decides, as test runners don't all report every case.
		if s := c.testStatus(); s != bes.TestStatus_NO_STATUS {
			t.Status = s
		}
		d := &c.Details
		t.Queue, t.Fetch, t.Exec, t.Upload = d.phases()
		if md := d.Metadata; md != nil && md.Wall > 0 {
			t.Duration = md.Wall.duration()
		}
		if d.ExitCode != nil {
			t.ExitCode = int32(*d.ExitCode) //nolint:gosec // G115: exit statuses fit in int32
		}
		if k := d.CommandKind; k != nil {
			switch {
			case k.Command.RemoteCommand != nil:
				t.Strategy, t.Cached = "remote", k.Command.RemoteCommand.CacheHit
			case k.Command.WorkerCommand != nil:
				t.Strategy = "worker"
			default:
				t.Strategy = "local"
			}
		}
		if out := strings.TrimSpace(d.Stdout + "\n" + d.Stderr); out != "" {
			messages = []string{out} // The cases have the same output.
		}
		if e := c.Status.Error; e != nil && t.Details == "" {
			t.Details = e.Stage + ": " + e.Error
		}
	}
	t.Log = strings.Join(messages, "\n")
	return t
}
