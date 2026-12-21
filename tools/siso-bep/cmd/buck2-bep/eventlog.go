package main

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/internal/bep"
)

// Buck2's event log has one JSON object per line: a header, the events, and
// the result. The types below have only the fields that are used. The names
// come from buck2_data/data.proto. Events come in pairs, SpanStart and SpanEnd,
// with the same span_id.

type timestamp [2]int64 // seconds, nanoseconds

func (t timestamp) time() time.Time { return time.Unix(t[0], t[1]) }

type micros int64

func (m micros) duration() time.Duration { return time.Duration(m) * time.Microsecond }

type logLine struct {
	// The header.
	TraceID   string    `json:"trace_id"`
	StartTime timestamp `json:"start_time"`

	Event *struct {
		Timestamp timestamp `json:"timestamp"`
		SpanID    uint64    `json:"span_id"`
		ParentID  uint64    `json:"parent_id"`
		Data      struct {
			SpanStart *struct {
				Data struct {
					ActionExecution *struct{} `json:"ActionExecution"`
					ExecutorStage   *struct {
						Stage struct {
							CacheQuery *struct{} `json:"CacheQuery"`
						} `json:"stage"`
					} `json:"ExecutorStage"`
				} `json:"data"`
			} `json:"SpanStart"`
			SpanEnd *struct {
				Duration micros `json:"duration_us"`
				Data     struct {
					ActionExecution *actionEnd  `json:"ActionExecution"`
					Command         *struct{}   `json:"Command"`
					TestRun         *testRunEnd `json:"TestRun"`
					ExecutorStage   *struct {
						CacheQuery *struct {
							RemoteLookup micros `json:"remote_lookup_us"`
						} `json:"cache_query"`
					} `json:"ExecutorStage"`
				} `json:"data"`
			} `json:"SpanEnd"`
			Instant *struct {
				Data struct {
					BuildGraphInfo *struct {
						CriticalPath []struct {
							SpanIDs []uint64 `json:"span_ids"`
						} `json:"critical_path2"`
					} `json:"BuildGraphInfo"`
					TestResult *testCase `json:"TestResult"`
				} `json:"data"`
			} `json:"Instant"`
		} `json:"data"`
	} `json:"Event"`

	Result *struct {
		Result struct {
			BuildResponse *struct {
				BuildTargets []struct {
					Target   string `json:"target"`
					RuleType string `json:"target_rule_type_name"`
					// RunArgs is the command that "buck2 run" starts.
					RunArgs []string `json:"run_args"`
				} `json:"build_targets"`
				Errors []struct {
					Message string `json:"message"`
				} `json:"errors"`
			} `json:"build_response"`
			TestResponse *struct {
				BuildErrors []struct {
					Message string `json:"message"`
				} `json:"build_errors"`
				Statuses map[string]struct {
					Count int      `json:"count"`
					Tests []string `json:"example_tests"` // the first few
				} `json:"test_statuses"`
			} `json:"test_response"`
			Error *struct {
				Errors []struct {
					Message string `json:"message"`
				} `json:"errors"`
			} `json:"error"`
		} `json:"result"`
	} `json:"Result"`
}

type targetLabel struct {
	Package string `json:"package"` // "root//libs"
	Name    string `json:"name"`
}

type configuredLabel struct {
	Label targetLabel `json:"label"`
}

func (l *configuredLabel) String() string { return l.Label.Package + ":" + l.Label.Name }

type actionEnd struct {
	Key struct {
		Owner struct {
			TargetLabel        *configuredLabel `json:"TargetLabel"`
			TestTargetLabel    *configuredLabel `json:"TestTargetLabel"`
			LocalResourceSetup *configuredLabel `json:"LocalResourceSetup"`
			AnonTarget         *struct {
				Name targetLabel `json:"name"`
			} `json:"AnonTarget"`
			BxlKey *struct {
				Label struct {
					Path string `json:"bxl_path"`
					Name string `json:"name"`
				} `json:"label"`
			} `json:"BxlKey"`
		} `json:"owner"`
	} `json:"key"`
	Name struct {
		Category   string `json:"category"`
		Identifier string `json:"identifier"`
	} `json:"name"`
	Failed        bool            `json:"failed"`
	ExecutionKind int             `json:"execution_kind"`
	RuleType      string          `json:"target_rule_type_name"`
	Commands      []commandReport `json:"commands"`
	// Error is set when the command isn't what failed.
	Error *struct {
		Unknown        string `json:"Unknown"`
		MissingOutputs *struct {
			Message string `json:"message"`
		} `json:"MissingOutputs"`
	} `json:"error"`
}

// commandReport is one attempt to run the command of an action or a test.
type commandReport struct {
	Details commandDetails `json:"details"`
	// Status has one field that is set.
	Status struct {
		Success       *struct{} `json:"Success"`
		Failure       *struct{} `json:"Failure"`
		WorkerFailure *struct{} `json:"WorkerFailure"`
		Timeout       *struct{} `json:"Timeout"`
		Cancelled     *struct{} `json:"Cancelled"`
		Error         *struct {
			Stage string `json:"stage"`
			Error string `json:"error"`
		} `json:"Error"`
	} `json:"status"`
}

type commandDetails struct {
	ExitCode    *int64 `json:"signed_exit_code"`
	Stdout      string `json:"stdout"`
	Stderr      string `json:"stderr"`
	CommandKind *struct {
		Command struct {
			LocalCommand *struct {
				Argv []string `json:"argv"`
			} `json:"LocalCommand"`
			WorkerCommand *struct{} `json:"WorkerCommand"`
			RemoteCommand *struct {
				CacheHit bool `json:"cache_hit"`
				Worker   *struct {
					Upload micros `json:"output_upload_us"`
				} `json:"re_worker"`
			} `json:"RemoteCommand"`
		} `json:"command"`
	} `json:"command_kind"`
	Metadata *struct {
		Wall          micros  `json:"wall_time_us"`
		Execution     micros  `json:"execution_time_us"`
		Inputs        micros  `json:"input_materialization_duration_us"`
		Queue         *micros `json:"queue_duration_us"`
		ClientAttempt *struct {
			StartTime timestamp `json:"start_time"`
		} `json:"client_attempt"`
	} `json:"metadata"`
}

// phases are the parts of the time a command took. Only a remote command has
// more than the execution itself.
func (d *commandDetails) phases() (queue, fetch, exec, upload time.Duration) {
	md, k := d.Metadata, d.CommandKind
	if md == nil {
		return 0, 0, 0, 0
	}
	exec = md.Execution.duration()
	if k == nil || k.Command.RemoteCommand == nil {
		return 0, 0, exec, 0
	}
	if md.Queue != nil {
		queue = md.Queue.duration()
	}
	if w := k.Command.RemoteCommand.Worker; w != nil {
		upload = w.Upload.duration()
	}
	return queue, md.Inputs.duration(), exec, upload
}

// ActionExecutionKind in data.proto.
const (
	kindLocal           = 1
	kindRemote          = 2
	kindActionCache     = 3
	kindLocalWorker     = 8
	kindRemoteDepFile   = 9
	kindRemoteWorker    = 11
	kindServedFromCache = 12
	kindDeduplicated    = 13
)

func (a *actionEnd) runner() bep.Runner {
	switch a.ExecutionKind {
	case kindLocal, kindLocalWorker:
		return bep.RunnerLocal
	case kindRemote, kindRemoteWorker, kindDeduplicated:
		return bep.RunnerRemote
	case kindActionCache, kindRemoteDepFile, kindServedFromCache:
		return bep.RunnerCacheHit
	default:
		// Buck2 did it itself, such as writing a file, or had the result locally.
		return bep.RunnerInternal
	}
}

// owner is the label of the target the action belongs to.
func (a *actionEnd) owner() string {
	o := a.Key.Owner
	for _, l := range []*configuredLabel{o.TargetLabel, o.TestTargetLabel, o.LocalResourceSetup} {
		if l != nil {
			return l.String()
		}
	}
	switch {
	case o.AnonTarget != nil:
		return o.AnonTarget.Name.Package + ":" + o.AnonTarget.Name.Name
	case o.BxlKey != nil:
		return o.BxlKey.Label.Path + ":" + o.BxlKey.Label.Name
	}
	return "unknown"
}

type span struct {
	start, end time.Time
	cacheCheck time.Duration
	action     *actionEnd // nil until it has finished
}

// eventLog is what was read from the log.
type eventLog struct {
	traceID      string
	start, end   time.Time
	spans        map[uint64]*span // actions, by span ID
	order        []uint64         // finished actions
	criticalPath []uint64
	kinds        map[string]string // rule type by Buck2 label
	errors       []string
	runnable     bool     // "buck2 run" had a program to start
	testFailures []string // "2 tests failed: ..."
	testRuns     []*testRunEnd
	testCases    []*testCase
}

// wanted are the events that are used. Other lines are most of the log, and
// skipping them before parsing makes reading a large log much faster.
var wanted = [][]byte{
	[]byte(`"ActionExecution"`), []byte(`"ExecutorStage"`), []byte(`"BuildGraphInfo"`), []byte(`"Command"`), []byte(`{"Result"`),
	[]byte(`"TestRun"`), []byte(`"TestResult"`),
}

func readEventLog(path string) (*eventLog, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the build's own event log
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var r io.Reader = f
	switch {
	case strings.HasSuffix(path, ".gz"):
		if r, err = gzip.NewReader(f); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	case !strings.HasSuffix(path, ".json-lines"):
		return nil, fmt.Errorf("%s: only .json-lines and .json-lines.gz can be read", path)
	}
	return parseEventLog(r)
}

func parseEventLog(r io.Reader) (*eventLog, error) {
	log := &eventLog{spans: map[uint64]*span{}, kinds: map[string]string{}}
	cacheQueries := map[uint64]uint64{} // cache query span to its action
	br := bufio.NewReaderSize(r, 1<<20)
	for n := 1; ; n++ {
		line, readErr := br.ReadBytes('\n')
		used := n == 1 || slices.ContainsFunc(wanted, func(w []byte) bool { return bytes.Contains(line, w) })
		if used && len(line) > 0 {
			var l logLine
			if err := json.Unmarshal(line, &l); err != nil {
				if readErr != nil && n > 1 {
					break // Cut off because the build was killed.
				}
				return nil, fmt.Errorf("line %d: %w", n, err)
			}
			if n == 1 {
				log.traceID, log.start = l.TraceID, l.StartTime.time()
			} else {
				log.add(&l, cacheQueries)
			}
		}
		if readErr != nil {
			if n == 1 || !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
				return nil, readErr
			}
			break
		}
	}
	return log, nil
}

func (log *eventLog) add(l *logLine, cacheQueries map[uint64]uint64) {
	if l.Result != nil {
		if resp := l.Result.Result.BuildResponse; resp != nil {
			for _, t := range resp.BuildTargets {
				log.kinds[t.Target] = t.RuleType
				log.runnable = log.runnable || len(t.RunArgs) > 0
			}
			for _, e := range resp.Errors {
				log.errors = append(log.errors, e.Message)
			}
		}
		if resp := l.Result.Result.TestResponse; resp != nil {
			for _, e := range resp.BuildErrors {
				log.errors = append(log.errors, e.Message)
			}
			for _, status := range []struct{ key, text string }{
				{"failed", "failed"}, {"timed_out", "timed out"}, {"fatals", "crashed"}, {"listing_failed", "failed to list"}, {"infra_failure", "hit an infrastructure failure"},
			} {
				if s := resp.Statuses[status.key]; s.Count > 0 {
					log.testFailures = append(log.testFailures, fmt.Sprintf("%d test(s) %s: %s", s.Count, status.text, strings.Join(s.Tests, ", ")))
				}
			}
		}
		if e := l.Result.Result.Error; e != nil {
			for _, e := range e.Errors {
				log.errors = append(log.errors, e.Message)
			}
		}
		return
	}
	if l.Event == nil {
		return
	}
	ev, at := l.Event, l.Event.Timestamp.time()
	if at.After(log.end) {
		log.end = at
	}
	switch {
	case ev.Data.SpanStart != nil:
		d := ev.Data.SpanStart.Data
		if d.ActionExecution != nil {
			log.spans[ev.SpanID] = &span{start: at}
		} else if d.ExecutorStage != nil && d.ExecutorStage.Stage.CacheQuery != nil {
			cacheQueries[ev.SpanID] = ev.ParentID
		}
	case ev.Data.SpanEnd != nil:
		d := ev.Data.SpanEnd.Data
		if s := log.spans[ev.SpanID]; s != nil && d.ActionExecution != nil {
			s.end, s.action = at, d.ActionExecution
			log.order = append(log.order, ev.SpanID)
		}
		if r := d.TestRun; r != nil && r.Suite.TargetLabel != nil {
			r.end, r.took = at, ev.Data.SpanEnd.Duration.duration()
			log.testRuns = append(log.testRuns, r)
		}
		if action, ok := cacheQueries[ev.SpanID]; ok {
			delete(cacheQueries, ev.SpanID)
			took := ev.Data.SpanEnd.Duration
			// Leave out the time spent waiting for a free lookup slot.
			if d.ExecutorStage != nil && d.ExecutorStage.CacheQuery != nil {
				took = d.ExecutorStage.CacheQuery.RemoteLookup
			}
			if s := log.spans[action]; s != nil {
				s.cacheCheck += max(took.duration(), time.Microsecond)
			}
		}
	case ev.Data.Instant != nil && ev.Data.Instant.Data.TestResult != nil:
		if c := ev.Data.Instant.Data.TestResult; c.TargetLabel != nil {
			c.at = at
			log.testCases = append(log.testCases, c)
		}
	case ev.Data.Instant != nil && ev.Data.Instant.Data.BuildGraphInfo != nil:
		log.criticalPath = nil
		for _, e := range ev.Data.Instant.Data.BuildGraphInfo.CriticalPath {
			log.criticalPath = append(log.criticalPath, e.SpanIDs...)
		}
	}
}

// build converts the log for reporting.
func (log *eventLog) build(rootCell string) *bep.Build {
	b := &bep.Build{Wall: log.end.Sub(log.start), ProfileSource: "from the Buck2 event log"}
	bySpan := map[uint64]*bep.Step{}
	for _, id := range log.order {
		if a := log.spans[id].action; a.RuleType != "" {
			log.kinds[a.owner()] = a.RuleType
		}
		s := log.step(log.spans[id], rootCell)
		bySpan[id] = s
		b.Steps = append(b.Steps, s)
	}
	b.Tests = log.tests(rootCell)
	slices.SortStableFunc(b.Steps, func(x, y *bep.Step) int { return cmp.Compare(x.Begin, y.Begin) })
	if len(b.Steps) > 0 {
		b.Analysis = b.Steps[0].Begin
	} else {
		b.Analysis = b.Wall
	}
	// Buck2's critical path also has steps such as analysis and waiting, which
	// Bazel's doesn't.
	for _, id := range log.criticalPath {
		if s := bySpan[id]; s != nil {
			b.CriticalPath = append(b.CriticalPath, s)
		}
	}
	return b
}

func (log *eventLog) step(sp *span, rootCell string) *bep.Step {
	a := sp.action
	label := a.owner()
	name := strings.TrimSpace(a.Name.Category + " " + a.Name.Identifier)
	s := &bep.Step{
		ID:         fmt.Sprintf("%s (%s)", bazelLabel(label, rootCell), name),
		Label:      bazelLabel(label, rootCell),
		Mnemonic:   cmp.Or(a.Name.Category, "action"),
		Name:       a.Name.Identifier,
		Kind:       cmp.Or(a.RuleType, "buck2") + " rule",
		Begin:      sp.start.Sub(log.start),
		End:        sp.end.Sub(log.start),
		Runner:     a.runner(),
		CacheCheck: sp.cacheCheck,
		Failed:     a.Failed,
	}
	s.Package, _, _ = strings.Cut(strings.TrimPrefix(s.Label, "//"), ":")
	if len(a.Commands) > 0 {
		log.addCommand(s, sp, &a.Commands[len(a.Commands)-1])
	}
	if s.Failed && s.Failure == nil {
		s.Failure = &bep.Failure{Desc: s.ID, Status: 1}
	}
	if e := a.Error; e != nil && s.Failure != nil && s.Failure.Err == "" {
		s.Failure.Err = e.Unknown
		if e.MissingOutputs != nil {
			s.Failure.Err = "missing outputs: " + e.MissingOutputs.Message
		}
	}
	return s
}

// addCommand adds details from the attempt that decided the action's result.
func (log *eventLog) addCommand(s *bep.Step, sp *span, c *commandReport) {
	d := &c.Details
	if md := d.Metadata; md != nil && (s.Runner == bep.RunnerRemote || s.Runner == bep.RunnerLocal) {
		// The span also has the time before this attempt: earlier attempts, and
		// waiting for a local or remote slot. That isn't work.
		if at := md.ClientAttempt; at != nil && at.StartTime.time().After(sp.start) && at.StartTime.time().Before(sp.end) {
			s.Begin = at.StartTime.time().Sub(log.start)
		}
		s.CPU = md.Execution.duration()
		if s.Runner == bep.RunnerRemote {
			s.Queue, s.Fetch, s.Exec, s.Upload = d.phases()
		}
	}
	if !s.Failed {
		return
	}
	s.Failure = &bep.Failure{Desc: s.ID, Status: 1, Output: strings.TrimSpace(d.Stderr + "\n" + d.Stdout)}
	if d.ExitCode != nil {
		s.Failure.Status = *d.ExitCode
	}
	if k := d.CommandKind; k != nil && k.Command.LocalCommand != nil {
		s.Failure.Command = strings.Join(k.Command.LocalCommand.Argv, " ")
	}
	if e := c.Status.Error; e != nil {
		s.Failure.Err = e.Stage + ": " + e.Error
	}
}

// readBuildReport returns the targets that Buck2 was asked for, with Buck2
// labels.
func readBuildReport(path, traceID string) ([]*bep.Target, error) {
	b, err := os.ReadFile(path) //nolint:gosec // G304: the build's own report
	if err != nil {
		return nil, err
	}
	type reportErrors []struct {
		Message string `json:"message_content"` // key in Strings
	}
	var report struct {
		TraceID string `json:"trace_id"`
		Results map[string]struct {
			Success    string       `json:"success"`
			Errors     reportErrors `json:"errors"`
			Configured map[string]struct {
				Errors reportErrors `json:"errors"`
			} `json:"configured"`
		} `json:"results"`
		Strings map[string]string `json:"strings"`
	}
	if err := json.Unmarshal(b, &report); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if report.TraceID != traceID {
		return nil, fmt.Errorf("%s is from another build", path)
	}
	var targets []*bep.Target
	for label, r := range report.Results {
		t := &bep.Target{Label: label}
		if r.Success != "SUCCESS" {
			errs := r.Errors
			for _, c := range r.Configured {
				errs = append(errs, c.Errors...)
			}
			var messages []string
			for _, e := range errs {
				if m := report.Strings[e.Message]; m != "" {
					messages = append(messages, m)
				}
			}
			t.Failure = cmp.Or(strings.Join(messages, "\n"), "failed to build")
		}
		targets = append(targets, t)
	}
	slices.SortFunc(targets, func(x, y *bep.Target) int { return strings.Compare(x.Label, y.Label) })
	return targets, nil
}
