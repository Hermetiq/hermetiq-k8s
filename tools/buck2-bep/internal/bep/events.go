package bep

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/bazel"
	bes "github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/pb/build_event_stream"
)

func progressID(n int32) *bes.BuildEventId {
	return &bes.BuildEventId{Id: &bes.BuildEventId_Progress{Progress: &bes.BuildEventId_ProgressId{OpaqueCount: n}}}
}

func startedEvent(inv *Invocation) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_Started{Started: &bes.BuildEventId_BuildStartedId{}}},
		Children: []*bes.BuildEventId{
			{Id: &bes.BuildEventId_Pattern{Pattern: &bes.BuildEventId_PatternExpandedId{Pattern: inv.Targets}}},
			progressID(0),
		},
		Payload: &bes.BuildEvent_Started{Started: &bes.BuildStarted{
			Uuid:               inv.ID,
			StartTime:          timestamppb.New(inv.Started),
			BuildToolVersion:   inv.ToolVersion,
			OptionsDescription: strings.Join(inv.Flags, " "),
			Command:            inv.Subcommand,
			WorkingDirectory:   inv.WorkingDir,
			WorkspaceDirectory: inv.WorkspaceDir,
		}},
	}
}

// commandLineEvent sends the canonical command line. Hermetiq reads the
// remote_executor and remote_cache options from it to mark the build as using
// remote execution.
func commandLineEvent(inv *Invocation) *bes.BuildEvent {
	options := make([]*bazel.Option, 0, len(inv.Flags)+2)
	for _, f := range inv.Flags {
		name, value, _ := strings.Cut(strings.TrimLeft(f, "-"), "=")
		options = append(options, &bazel.Option{CombinedForm: f, OptionName: name, OptionValue: value})
	}
	for _, o := range []struct{ name, addr string }{{"remote_executor", inv.RemoteExecutor}, {"remote_cache", inv.RemoteCache}} {
		if o.addr != "" {
			options = append(options, &bazel.Option{CombinedForm: "--" + o.name + "=" + o.addr, OptionName: o.name, OptionValue: o.addr})
		}
	}
	chunks := func(c ...string) *bazel.CommandLineSection_ChunkList {
		return &bazel.CommandLineSection_ChunkList{ChunkList: &bazel.ChunkList{Chunk: c}}
	}
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_StructuredCommandLine{
			StructuredCommandLine: &bes.BuildEventId_StructuredCommandLineId{CommandLineLabel: "canonical"},
		}},
		Payload: &bes.BuildEvent_StructuredCommandLine{StructuredCommandLine: &bazel.CommandLine{
			CommandLineLabel: "canonical",
			Sections: []*bazel.CommandLineSection{
				{SectionLabel: "executable", SectionType: chunks(inv.Tool)},
				{SectionLabel: "command", SectionType: chunks(inv.Subcommand)},
				{SectionLabel: "command options", SectionType: &bazel.CommandLineSection_OptionList{
					OptionList: &bazel.OptionList{Option: options},
				}},
				{SectionLabel: "residual", SectionType: chunks(inv.Targets...)},
			},
		}},
	}
}

func unstructuredCommandLineEvent(inv *Invocation) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_UnstructuredCommandLine{
			UnstructuredCommandLine: &bes.BuildEventId_UnstructuredCommandLineId{},
		}},
		Payload: &bes.BuildEvent_UnstructuredCommandLine{UnstructuredCommandLine: &bes.UnstructuredCommandLine{
			Args: inv.Command,
		}},
	}
}

func optionsParsedEvent(inv *Invocation) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_OptionsParsed{OptionsParsed: &bes.BuildEventId_OptionsParsedId{}}},
		Payload: &bes.BuildEvent_OptionsParsed{OptionsParsed: &bes.OptionsParsed{
			CmdLine:         inv.Flags,
			ExplicitCmdLine: inv.Flags,
			ToolTag:         inv.Tool + "-bep",
		}},
	}
}

func buildMetadataEvent(inv *Invocation) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id:      &bes.BuildEventId{Id: &bes.BuildEventId_BuildMetadata{BuildMetadata: &bes.BuildEventId_BuildMetadataId{}}},
		Payload: &bes.BuildEvent_BuildMetadata{BuildMetadata: &bes.BuildMetadata{Metadata: inv.Metadata}},
	}
}

func workspaceStatusEvent(inv *Invocation) *bes.BuildEvent {
	items := []*bes.WorkspaceStatus_Item{
		{Key: "BUILD_TIMESTAMP", Value: fmt.Sprint(inv.Started.Unix())},
	}
	if inv.User != "" {
		items = append(items, &bes.WorkspaceStatus_Item{Key: "BUILD_USER", Value: inv.User})
	}
	if inv.Host != "" {
		items = append(items, &bes.WorkspaceStatus_Item{Key: "BUILD_HOST", Value: inv.Host})
	}
	return &bes.BuildEvent{
		Id:      &bes.BuildEventId{Id: &bes.BuildEventId_WorkspaceStatus{WorkspaceStatus: &bes.BuildEventId_WorkspaceStatusId{}}},
		Payload: &bes.BuildEvent_WorkspaceStatus{WorkspaceStatus: &bes.WorkspaceStatus{Item: items}},
	}
}

func configurationEvent(inv *Invocation) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_Configuration{Configuration: &bes.BuildEventId_ConfigurationId{Id: inv.Tool}}},
		Payload: &bes.BuildEvent_Configuration{Configuration: &bes.Configuration{
			Mnemonic:     inv.Tool,
			PlatformName: inv.Platform,
			Cpu:          inv.CPU,
		}},
	}
}

func progressEvent(n int32, stdout, stderr string) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id:       progressID(n),
		Children: []*bes.BuildEventId{progressID(n + 1)},
		Payload:  &bes.BuildEvent_Progress{Progress: &bes.Progress{Stdout: stdout, Stderr: stderr}},
	}
}

// targetSummary groups the steps that belong to one target.
type targetSummary struct {
	label   string
	kind    string
	first   time.Time
	last    time.Time
	failed  int
	steps   int
	failure string
	tests   []*Test
}

func (s *Step) times(buildStart time.Time) (begin, end time.Time) {
	return buildStart.Add(s.Begin), buildStart.Add(s.End)
}

// summarizeTargets groups steps by target. Configured and completed events
// carry the target's first step start and last step end as their event times,
// which is how Hermetiq derives per-target duration.
func summarizeTargets(start time.Time, b *Build) []*targetSummary {
	byLabel := map[string]*targetSummary{}
	var order []string
	for _, s := range b.Steps {
		label := s.Label
		t := byLabel[label]
		begin, end := s.times(start)
		if t == nil {
			t = &targetSummary{label: label, first: begin, last: end}
			byLabel[label] = t
			order = append(order, label)
		}
		t.steps++
		// The step that finishes last names the kind: a link for an
		// executable, a compile for an object file.
		if !end.Before(t.last) || t.kind == "" {
			t.kind = s.Kind
		}
		if begin.Before(t.first) {
			t.first = begin
		}
		if end.After(t.last) {
			t.last = end
		}
		if s.Failed {
			t.failed++
			if s.Failure != nil && t.failure == "" {
				t.failure = s.Failure.Message()
			}
		}
	}
	for _, extra := range b.Targets {
		t := byLabel[extra.Label]
		if t == nil {
			// It did no work, so it has no duration.
			at := start.Add(b.Wall)
			t = &targetSummary{label: extra.Label, first: at, last: at}
			byLabel[extra.Label] = t
			order = append(order, extra.Label)
		}
		if extra.Kind != "" {
			t.kind = extra.Kind
		}
		if extra.Failure != "" && t.failed == 0 {
			t.failed, t.failure = 1, extra.Failure
		}
	}
	for _, test := range b.Tests {
		t := byLabel[test.Label]
		if t == nil {
			// Nothing had to be built for it.
			at := start.Add(test.Begin)
			t = &targetSummary{label: test.Label, first: at, last: at}
			byLabel[test.Label] = t
			order = append(order, test.Label)
		}
		t.kind = test.Kind
		t.tests = append(t.tests, test)
	}
	out := make([]*targetSummary, 0, len(order))
	for _, label := range order {
		out = append(out, byLabel[label])
	}
	return out
}

func targetCompletedID(label, configuration string) *bes.BuildEventId {
	return &bes.BuildEventId{Id: &bes.BuildEventId_TargetCompleted{TargetCompleted: &bes.BuildEventId_TargetCompletedId{
		Label:         label,
		Configuration: &bes.BuildEventId_ConfigurationId{Id: configuration},
	}}}
}

func targetConfiguredEvent(t *targetSummary, configuration string) *bes.BuildEvent {
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_TargetConfigured{
			TargetConfigured: &bes.BuildEventId_TargetConfiguredId{Label: t.label},
		}},
		Children: []*bes.BuildEventId{targetCompletedID(t.label, configuration)},
		Payload:  &bes.BuildEvent_Configured{Configured: &bes.TargetConfigured{TargetKind: t.kind}},
	}
}

func targetCompletedEvent(t *targetSummary, configuration string) *bes.BuildEvent {
	completed := &bes.TargetComplete{Success: t.failed == 0}
	if t.failed > 0 {
		msg := t.failure
		if msg == "" {
			msg = fmt.Sprintf("%d of %d steps failed", t.failed, t.steps)
		}
		completed.FailureDetail = &bazel.FailureDetail{Message: msg}
	}
	return &bes.BuildEvent{
		Id:       targetCompletedID(t.label, configuration),
		Children: testChildren(t, configuration),
		Payload:  &bes.BuildEvent_Completed{Completed: completed},
	}
}

// actionEvent reports one step. Hermetiq drops successful actions unless the
// project stores them, so by default only failed steps are sent. Hermetiq
// keeps stdout and stderr only as bytestream:// files, so a failed step's
// output goes into the failure message instead.
func actionEvent(start time.Time, s *Step, configuration string) *bes.BuildEvent {
	begin, end := s.times(start)
	action := &bes.ActionExecuted{
		Success:   !s.Failed,
		Type:      s.Mnemonic,
		StartTime: timestamppb.New(begin),
		EndTime:   timestamppb.New(end),
	}
	if s.Output != "" {
		action.PrimaryOutput = &bes.File{Name: s.Output}
	}
	if s.Failed {
		action.ExitCode = 1
		msg := "step failed"
		if f := s.Failure; f != nil {
			action.ExitCode = int32(f.Status) //nolint:gosec // G115: exit statuses fit in int32
			action.CommandLine = strings.Fields(f.Command)
			msg = f.Message()
		}
		action.FailureDetail = &bazel.FailureDetail{Message: msg}
	}
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_ActionCompleted{ActionCompleted: &bes.BuildEventId_ActionCompletedId{
			PrimaryOutput: stepOutput(s),
			Label:         s.Label,
			Configuration: &bes.BuildEventId_ConfigurationId{Id: configuration},
		}}},
		Payload: &bes.BuildEvent_Action{Action: action},
	}
}

// runnerCounts counts steps by how they got their result.
type runnerCounts struct {
	total, cacheHits, remote, local, internal, cacheMisses int32
}

func countRunners(steps []*Step) runnerCounts {
	var c runnerCounts
	for _, s := range steps {
		c.total++
		switch s.Runner {
		case RunnerCacheHit:
			c.cacheHits++
		case RunnerRemote:
			c.remote++
		case RunnerInternal:
			c.internal++
		default:
			c.local++
		}
		// A step with a cache lookup that wasn't a hit is a miss.
		if s.Runner != RunnerCacheHit && s.CacheCheck > 0 {
			c.cacheMisses++
		}
	}
	return c
}

func buildMetricsEvent(start time.Time, b *Build) *bes.BuildEvent {
	type mnemonicData struct {
		count       int64
		first, last time.Duration
	}
	byMnemonic := map[string]*mnemonicData{}
	var cpu time.Duration
	targets := map[string]bool{}
	packages := map[string]bool{}
	for _, s := range b.Steps {
		d := byMnemonic[s.Mnemonic]
		if d == nil {
			d = &mnemonicData{first: s.Begin, last: s.End}
			byMnemonic[s.Mnemonic] = d
		}
		d.count++
		d.first = min(d.first, s.Begin)
		d.last = max(d.last, s.End)
		cpu += s.CPU
		targets[s.Label] = true
		if s.Package != "" {
			packages[s.Package] = true
		}
	}
	for _, t := range b.Targets {
		targets[t.Label] = true
	}
	for _, t := range b.Tests {
		targets[t.Label] = true
	}
	mnemonics := make([]string, 0, len(byMnemonic))
	for k := range byMnemonic {
		mnemonics = append(mnemonics, k)
	}
	sort.Strings(mnemonics)
	actionData := make([]*bes.BuildMetrics_ActionSummary_ActionData, 0, len(mnemonics))
	epochMs := func(rel time.Duration) int64 { return start.Add(rel).UnixMilli() }
	for _, k := range mnemonics {
		d := byMnemonic[k]
		actionData = append(actionData, &bes.BuildMetrics_ActionSummary_ActionData{
			Mnemonic:        k,
			ActionsCreated:  d.count,
			ActionsExecuted: d.count,
			FirstStartedMs:  epochMs(d.first),
			LastEndedMs:     epochMs(d.last),
		})
	}

	c := countRunners(b.Steps)
	return &bes.BuildEvent{
		Id: &bes.BuildEventId{Id: &bes.BuildEventId_BuildMetrics{BuildMetrics: &bes.BuildEventId_BuildMetricsId{}}},
		Payload: &bes.BuildEvent_BuildMetrics{BuildMetrics: &bes.BuildMetrics{
			ActionSummary: &bes.BuildMetrics_ActionSummary{
				ActionsCreated:                    int64(c.total),
				ActionsCreatedNotIncludingAspects: int64(c.total),
				ActionsExecuted:                   int64(c.total),
				ActionData:                        actionData,
				RunnerCount: []*bes.BuildMetrics_ActionSummary_RunnerCount{
					{Name: "total", Count: c.total},
					{Name: "remote cache hit", Count: c.cacheHits, ExecKind: "Remote"},
					{Name: "remote", Count: c.remote, ExecKind: "Remote"},
					{Name: "local", Count: c.local, ExecKind: "Local"},
					{Name: "internal", Count: c.internal},
				},
				ActionCacheStatistics: &bazel.ActionCacheStatistics{
					Hits:   c.cacheHits,
					Misses: c.cacheMisses,
				},
			},
			TargetMetrics: &bes.BuildMetrics_TargetMetrics{
				TargetsConfigured:                    int64(len(targets)),
				TargetsConfiguredNotIncludingAspects: int64(len(targets)),
			},
			PackageMetrics: &bes.BuildMetrics_PackageMetrics{PackagesLoaded: int64(len(packages))},
			TimingMetrics: &bes.BuildMetrics_TimingMetrics{
				WallTimeInMs:           b.Wall.Milliseconds(),
				CpuTimeInMs:            cpu.Milliseconds(),
				AnalysisPhaseTimeInMs:  b.Analysis.Milliseconds(),
				ExecutionPhaseTimeInMs: max(b.Wall-b.Analysis, 0).Milliseconds(),
			},
			CumulativeMetrics: &bes.BuildMetrics_CumulativeMetrics{NumAnalyses: 1, NumBuilds: 1},
		}},
	}
}

// buildToolLogsEvent sends the logs Hermetiq parses: elapsed time, the
// critical path in Bazel's text format, a process summary and, when uploaded,
// the trace profile.
func buildToolLogsEvent(b *Build, profileURI string) *bes.BuildEvent {
	c := countRunners(b.Steps)
	var parts []string
	for _, p := range []struct {
		n    int32
		name string
	}{{c.cacheHits, "remote cache hit"}, {c.remote, "remote"}, {c.local, "local"}, {c.internal, "internal"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.name))
		}
	}
	logs := []*bes.File{
		{Name: "elapsed time", File: &bes.File_Contents{Contents: fmt.Appendf(nil, "%.3f", b.Wall.Seconds())}},
		{Name: "process stats", File: &bes.File_Contents{Contents: fmt.Appendf(nil, "%d processes: %s.", c.total, strings.Join(parts, ", "))}},
	}
	if cp := criticalPathLog(b.CriticalPath); cp != "" {
		logs = append(logs, &bes.File{Name: "critical path", File: &bes.File_Contents{Contents: []byte(cp)}})
	}
	if profileURI != "" {
		logs = append(logs, &bes.File{Name: "command.profile.gz", File: &bes.File_Uri{Uri: profileURI}})
	}
	return &bes.BuildEvent{
		Id:      &bes.BuildEventId{Id: &bes.BuildEventId_BuildToolLogs{BuildToolLogs: &bes.BuildEventId_BuildToolLogsId{}}},
		Payload: &bes.BuildEvent_BuildToolLogs{BuildToolLogs: &bes.BuildToolLogs{Log: logs}},
	}
}

// criticalPathLog writes the critical path in Bazel's text format, which
// bep-nats parses into critical path entries.
func criticalPathLog(chain []*Step) string {
	if len(chain) == 0 {
		return ""
	}
	var total, remote time.Duration
	for _, s := range chain {
		d := s.duration()
		total += d
		if s.Runner == RunnerRemote || s.Runner == RunnerCacheHit {
			remote += d
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Critical Path: %.2fs, Remote (%.2f%% of the time)\n", total.Seconds(), percent(remote, total))
	for _, s := range chain {
		fmt.Fprintf(&b, "  %.2fs", s.duration().Seconds())
		if s.Runner == RunnerRemote {
			fmt.Fprintf(&b, ", Remote (100.00%% of the time): [%s]", stepPhases(s))
		}
		fmt.Fprintf(&b, " action '%s %s'\n", s.Mnemonic, s.Label)
	}
	return b.String()
}

func stepPhases(s *Step) string {
	queue, fetch, process, upload := s.Queue, s.Fetch, s.Exec, s.Upload
	d := max(s.duration(), queue+fetch+upload+process)
	other := max(d-queue-fetch-upload-process, 0)
	return fmt.Sprintf("queue: %.2f%%, fetch: %.2f%%, process: %.2f%%, upload: %.2f%%, other: %.2f%%",
		percent(queue, d), percent(fetch, d), percent(process, d), percent(upload, d), percent(other, d))
}

func percent(part, whole time.Duration) float64 {
	if whole <= 0 {
		return 0
	}
	return 100 * float64(part) / float64(whole)
}

func finishedEvent(at time.Time, tool string, result Result, failures []string) *bes.BuildEvent {
	name, code, _ := result.bazelExitCode()
	finished := &bes.BuildFinished{
		ExitCode:   &bes.BuildFinished_ExitCode{Name: name, Code: code},
		FinishTime: timestamppb.New(at),
	}
	if code != 0 {
		msg := fmt.Sprintf("%s exited with code %d", tool, result.ExitCode)
		switch {
		case result.StartErr != nil:
			msg = result.StartErr.Error()
		case len(failures) > 0:
			msg = strings.Join(failures, "\n\n")
		}
		finished.FailureDetail = &bazel.FailureDetail{Message: truncate(msg, maxFailureMessage)}
	}
	return &bes.BuildEvent{
		Id:          &bes.BuildEventId{Id: &bes.BuildEventId_BuildFinished{BuildFinished: &bes.BuildEventId_BuildFinishedId{}}},
		LastMessage: true,
		Payload:     &bes.BuildEvent_Finished{Finished: finished},
	}
}

const maxFailureMessage = 16 << 10
