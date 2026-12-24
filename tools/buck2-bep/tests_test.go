package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/bep"
	bes "github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/build_event_stream"
)

// test.json-lines is a real "buck2 test" of a script that prints "got" and
// exits with code 7.
func TestTestFromEventLog(t *testing.T) {
	b := readLog(t, "test.json-lines").build("root")
	if len(b.Tests) != 1 {
		t.Fatalf("tests = %d, want 1", len(b.Tests))
	}
	got := *b.Tests[0]
	if got.Begin <= 0 || got.End-got.Begin != 6499*time.Microsecond {
		t.Errorf("ran from %s to %s, want 6.499ms", got.Begin, got.End)
	}
	got.Begin, got.End = 0, 0
	want := bep.Test{
		Label: "//t:bin", Kind: "buck2_test rule", Status: bes.TestStatus_FAILED,
		Duration: 4353 * time.Microsecond, Strategy: "remote", ExitCode: 7,
		Queue: 303 * time.Microsecond, Fetch: 603 * time.Microsecond, Exec: 1119 * time.Microsecond, Upload: 590 * time.Microsecond,
		Details: "failed tests: root//t:bin", Log: "got",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("test =\n%+v, want\n%+v", got, want)
	}
}

func testLogLines(lines ...string) string {
	return `{"trace_id":"x","start_time":[100,0]}` + "\n" + strings.Join(lines, "\n") + "\n"
}

const testLabel = `"target_label":{"label":{"package":"root//a","name":"%s"}}`

func runLine(target, names, command string) string {
	return fmt.Sprintf(`{"Event":{"timestamp":[102,0],"span_id":1,"data":{"SpanEnd":{"duration_us":1000000,"data":{"TestRun":{"suite":{"test_names":[%s],`+testLabel+`},"command_report":%s}}}}}}`, names, target, command)
}

func caseLine(target, name string, status int) string {
	return fmt.Sprintf(`{"Event":{"timestamp":[103,0],"data":{"Instant":{"data":{"TestResult":{"name":%q,"status":%d,"details":"why",`+testLabel+`}}}}}}`, name, status, target)
}

func TestTestStatuses(t *testing.T) {
	const passed = `{"details":{},"status":{"Success":{}}}`
	for name, tt := range map[string]struct {
		lines []string
		want  []string
	}{
		"passed":  {[]string{runLine("t", `"c1"`, passed), caseLine("t", "c1", 1)}, []string{"//a:t PASSED "}},
		"timeout": {[]string{runLine("t", `"c1"`, `{"details":{},"status":{"Timeout":{}}}`), caseLine("t", "c1", 6)}, []string{"//a:t TIMEOUT failed tests: c1"}},
		"infrastructure": {
			[]string{runLine("t", "", `{"details":{},"status":{"Error":{"stage":"remote_upload_error","error":"gone"}}}`)},
			[]string{"//a:t REMOTE_FAILURE remote_upload_error: gone"},
		},
		"cases decide without a command": {
			[]string{runLine("t", `"c1","c2"`, "null"), caseLine("t", "c1", 1), caseLine("t", "c2", 5)},
			[]string{"//a:t FAILED failed tests: c2"},
		},
		"a run for each case": {
			[]string{runLine("t", `"c1"`, passed), runLine("t", `"c2"`, `{"details":{},"status":{"Failure":{}}}`), caseLine("t", "c2", 2), caseLine("t", "c1", 1)},
			[]string{"//a:t PASSED ", "//a:t FAILED failed tests: c2"},
		},
		"listing failed, so nothing ran": {
			[]string{caseLine("t", "listing", 10)},
			[]string{"//a:t FAILED_TO_BUILD failed tests: listing"},
		},
	} {
		log, err := parseEventLog(strings.NewReader(testLogLines(tt.lines...)))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, test := range log.tests("root") {
			got = append(got, fmt.Sprintf("%s %s %s", test.Label, test.Status, test.Details))
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: tests = %q, want %q", name, got, tt.want)
		}
	}
}
