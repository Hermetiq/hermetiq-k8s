package main

import (
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/internal/bep"
)

// sisoBuild is one Siso build. It implements bep.Tool.
type sisoBuild struct {
	id         string
	outDir     string
	command    []string
	started    time.Time
	noFrontend bool

	siso  *sisoMetadata
	fifo  string
	edges *edgeTracker
}

// Prepare adds --frontend_file, which makes Siso stream step results to a FIFO.
func (b *sisoBuild) Prepare(args []string) (newArgs []string, cleanup func()) {
	if b.noFrontend {
		return args, func() {}
	}
	dir, err := os.MkdirTemp("", "siso-bep-")
	if err != nil {
		return args, func() {}
	}
	cleanup = func() { _ = os.RemoveAll(dir) }
	fifo := filepath.Join(dir, "frontend")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		log.Printf("no frontend stream: %v", err)
		return args, cleanup
	}
	b.fifo = fifo
	return insertSisoFlags(args, "--frontend_file="+fifo), cleanup
}

// Started reads the frontend stream until Siso closes it.
func (b *sisoBuild) Started(console *bep.Console) (wait func()) {
	if b.fifo == "" {
		return func() {}
	}
	b.edges = newEdgeTracker(console.Stdout, console.Stderr)
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.edges.read(b.fifo)
	}()
	return func() { waitFrontend(b.fifo, done) }
}

// Describe reads siso_metadata.json, which Siso writes at startup. Until it is
// there, the description comes from the command line.
func (b *sisoBuild) Describe(out *bep.Invocation) bool {
	if b.siso == nil {
		md, err := readSisoMetadata(filepath.Join(b.outDir, "siso_metadata.json"))
		if err == nil && md.BuildID == b.id {
			b.siso = md
		}
	}
	out.ToolVersion = b.toolVersion()
	out.Flags = b.sisoFlags()
	out.Targets = b.targets()
	out.RemoteExecutor = b.reapiAddress()
	out.RemoteCache = out.RemoteExecutor
	out.Platform = b.platformName()
	out.CPU = b.cpu()
	return b.siso != nil
}

// Collect reads siso_metrics.json and, if the frontend stream had no failures,
// siso_output.
func (b *sisoBuild) Collect(_ *bep.Invocation, result bep.Result) *bep.Report {
	start, failures := b.startAndFailures(result)
	report := &bep.Report{Start: start}
	for _, f := range failures {
		report.Failures = append(report.Failures, f.Message())
	}
	metrics, err := readSisoMetrics(filepath.Join(b.outDir, "siso_metrics.json"))
	switch {
	case err != nil:
		log.Printf("no step metrics: %v", err)
	case metrics.BuildID == "" && len(metrics.Steps) == 0:
	case metrics.BuildID != b.id:
		log.Print("siso_metrics.json is from another build; skipping step metrics")
	default:
		report.Build = metrics.build(byOutput(failures))
		report.Build.CAS = b.casTarget()
	}
	return report
}

// findWorkspaceRoot mirrors Siso: the workspace root is the nearest ancestor
// of the out dir that contains build/config/siso.
func findWorkspaceRoot(dir, fallback string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if st, err := os.Stat(filepath.Join(d, "build", "config", "siso")); err == nil && st.IsDir() {
			return d
		}
		if parent := filepath.Dir(d); parent == d {
			return fallback
		}
	}
}

// workspaceDir is the root of the source checkout.
func (b *sisoBuild) workspaceDir() string {
	cwd, _ := os.Getwd()
	outDir := b.outDir
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(cwd, outDir)
	}
	return findWorkspaceRoot(outDir, cwd)
}

func (b *sisoBuild) targets() []string {
	if b.siso != nil {
		if len(b.siso.Targets) > 0 {
			return b.siso.Targets
		}
		return []string{"default"}
	}
	if _, targets := b.parseArgs(); len(targets) > 0 {
		return targets
	}
	return []string{"default"}
}

func (b *sisoBuild) toolVersion() string {
	if b.siso != nil && b.siso.SisoVersion != "" {
		return "siso " + b.siso.SisoVersion
	}
	return "siso"
}

var sisoBoolFlags = map[string]bool{
	"b":                            true,
	"batch":                        true,
	"clobber":                      true,
	"confirm_no_op":                true,
	"dry_run":                      true,
	"enable_cloud_logging":         true,
	"enable_cloud_monitoring":      true,
	"enable_cloud_profiler":        true,
	"enable_cloud_trace":           true,
	"fast_exit":                    true,
	"fast_last_failure":            true,
	"fast_nop":                     true,
	"fs_keep_tainted":              true,
	"h":                            true,
	"help":                         true,
	"local_cache_enable":           true,
	"n":                            true,
	"o":                            true,
	"offline":                      true,
	"prepare":                      true,
	"q":                            true,
	"quiet":                        true,
	"re_cache_enable_read":         true,
	"re_cache_enable_write":        true,
	"reapi_enable_rbe_cred_helper": true,
	"reapi_insecure":               true,
	"strict_remote":                true,
	"v":                            true,
	"verbose":                      true,
	"version":                      true,
}

// sisoFlagArgs returns Siso's command line stripped of the leading binary,
// "ninja" subcommand and, when siso_metadata.json is loaded, trailing targets.
func (b *sisoBuild) sisoFlagArgs() []string {
	args := b.command
	if b.siso != nil && len(b.siso.CommandLine) > 0 {
		args = b.siso.CommandLine
	}
	isAutoninja := len(args) > 0 && strings.Contains(filepath.Base(args[0]), "autoninja")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") && args[0] != "ninja" {
		args = args[1:]
	}
	if !isAutoninja {
		for i, a := range args {
			if a == "ninja" {
				args = append(append([]string(nil), args[:i]...), args[i+1:]...)
				break
			}
			if a == "--" || strings.HasPrefix(a, "-C") || strings.HasPrefix(a, "--C") {
				break
			}
		}
	}
	if b.siso != nil {
		if n := len(b.siso.Targets); n > 0 && n <= len(args) {
			args = args[:len(args)-n]
		}
	}
	return args
}

func (b *sisoBuild) parseArgs() (flags, targets []string) {
	args := b.sisoFlagArgs()
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			targets = append(targets, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			targets = append(targets, a)
			continue
		}
		if len(a) > 2 && strings.HasPrefix(a, "-C") && a[2] != '=' {
			flags = append(flags, "-C="+a[2:])
			continue
		}
		trimmed := strings.TrimLeft(a, "-")
		if !strings.Contains(a, "=") && !sisoBoolFlags[trimmed] && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			a += "=" + args[i+1]
			i++
		}
		flags = append(flags, a)
	}
	return flags, targets
}

// sisoFlags is Siso's own command line without the subcommand and targets,
// with "-C dir" style pairs joined as "-C=dir".
func (b *sisoBuild) sisoFlags() []string {
	flags, _ := b.parseArgs()
	return flags
}

func (b *sisoBuild) reapiAddress() string {
	if b.siso != nil {
		if v := flagValue(b.siso.CommandLine, "reapi_address"); v != "" {
			return v
		}
	}
	if v := flagValue(b.command, "reapi_address"); v != "" {
		return v
	}
	return os.Getenv("SISO_REAPI_ADDRESS")
}

func (b *sisoBuild) platformName() string {
	if b.siso == nil {
		return ""
	}
	p := b.siso.Machine.Platform
	return p.OS + "_" + p.Architecture
}

func (b *sisoBuild) cpu() string {
	if b.siso == nil {
		return ""
	}
	return b.siso.Machine.Platform.Architecture
}

// casTarget is where Siso stores blobs: the REAPI address and instance from
// its command line or environment, as Siso itself resolves them.
func (b *sisoBuild) casTarget() *bep.CASTarget {
	address := b.reapiAddress()
	instance := os.Getenv("SISO_REAPI_INSTANCE")
	insecure := os.Getenv("RBE_service_no_security") == "true" || os.Getenv("SISO_REAPI_INSECURE") == "true"
	applyArgs := func(args []string) {
		if v := flagValue(args, "reapi_instance"); v != "" {
			instance = v
		}
		if v := flagValue(args, "reapi_cas_address"); v != "" {
			address = v
		}
		for _, a := range args {
			if a == "--" {
				break
			}
			switch a {
			case "-reapi_insecure", "--reapi_insecure", "-reapi_insecure=true", "--reapi_insecure=true":
				insecure = true
			case "-reapi_insecure=false", "--reapi_insecure=false":
				insecure = false
			}
		}
	}
	applyArgs(b.command)
	if b.siso != nil {
		applyArgs(b.siso.CommandLine)
		if v := b.siso.ReapiInstance; v != "" {
			instance = v
		}
	}
	return bep.NewCASTarget(address, instance, insecure)
}

// edgeTracker follows the frontend stream. With -frontend_file set, Siso
// prints nothing to the terminal, so the tracker also writes ninja-style
// progress lines and Siso's messages to the console (terminal and build log).
type edgeTracker struct {
	mu       sync.Mutex
	started  map[uint64]*edgeStarted
	failures []*bep.Failure
	total    uint64
	done     uint64
	stdout   io.Writer
	stderr   io.Writer
}

func newEdgeTracker(stdout, stderr io.Writer) *edgeTracker {
	return &edgeTracker{started: map[uint64]*edgeStarted{}, stdout: stdout, stderr: stderr}
}

// read blocks until Siso opens the FIFO, then records failed steps until Siso
// closes it.
func (t *edgeTracker) read(path string) {
	f, err := os.Open(path) //nolint:gosec // G304: our own FIFO
	if err != nil {
		log.Printf("frontend stream: %v", err)
		return
	}
	defer func() { _ = f.Close() }()
	if err := readFrontend(f, t.handle); err != nil {
		log.Printf("frontend stream: %v", err)
	}
}

func (t *edgeTracker) handle(e frontendEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e.TotalEdges > 0 {
		t.total = e.TotalEdges
	}
	if e.Message != nil && e.Message.Level != messageDebug {
		w := t.stdout
		if e.Message.Level >= messageWarning {
			w = t.stderr
		}
		_, _ = fmt.Fprintln(w, strings.TrimRight(e.Message.Text, "\n"))
	}
	if e.Started != nil {
		t.started[e.Started.ID] = e.Started
	}
	if e.Finished == nil {
		return
	}
	s := t.started[e.Finished.ID]
	delete(t.started, e.Finished.ID)
	if s == nil {
		return
	}
	t.done++
	elapsed := time.Duration(min(e.Finished.EndMs, math.MaxUint32)) * time.Millisecond
	_, _ = fmt.Fprintf(t.stdout, "[%d/%d] %.2fs %s\n", t.done, t.total, elapsed.Seconds(), s.Desc)
	failed := e.Finished.Status != 0 && !e.Finished.Canceled
	if failed {
		_, _ = fmt.Fprintf(t.stderr, "FAILED: %s\n%s\n", strings.Join(s.Outputs, " "), s.Command)
	}
	if out := strings.TrimRight(e.Finished.Output, "\n"); out != "" {
		_, _ = fmt.Fprintln(t.stdout, out)
	}
	if failed {
		t.failures = append(t.failures, &bep.Failure{
			Desc:    s.Desc,
			Command: s.Command,
			Outputs: s.Outputs,
			Status:  e.Finished.Status,
			Output:  e.Finished.Output,
		})
	}
}

func (t *edgeTracker) failed() []*bep.Failure {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]*bep.Failure(nil), t.failures...)
}

// byOutput indexes failures by every output path.
func byOutput(failures []*bep.Failure) map[string]*bep.Failure {
	m := map[string]*bep.Failure{}
	for _, f := range failures {
		for _, o := range f.Outputs {
			m[o] = f
		}
	}
	return m
}

func (b *sisoBuild) startAndFailures(result bep.Result) (time.Time, []*bep.Failure) {
	start := b.started
	if b.siso != nil && !b.siso.StartTime.IsZero() {
		start = b.siso.StartTime
	}
	failures := b.edges.failed()
	needsOutputFallback := len(failures) == 0
	for _, f := range failures {
		if strings.TrimSpace(f.Output) == "" && f.Err == "" {
			needsOutputFallback = true
			break
		}
	}
	if needsOutputFallback && result.ExitCode != 0 {
		since := b.started
		if !start.IsZero() && (since.IsZero() || start.Before(since)) {
			since = start
		}
		fromFile := readSisoFailures(filepath.Join(b.outDir, "siso_output"), since)
		if len(failures) == 0 {
			failures = fromFile
		} else if len(fromFile) > 0 {
			byOut := byOutput(fromFile)
			for _, f := range failures {
				for _, o := range f.Outputs {
					other := byOut[o]
					if other == nil {
						other = byOut[strings.TrimPrefix(o, "./")]
					}
					if other == nil {
						continue
					}
					if f.Err == "" {
						f.Err = other.Err
					}
					if strings.TrimSpace(f.Output) == "" {
						f.Output = other.Output
					}
					if f.Command == "" {
						f.Command = other.Command
					}
					break
				}
			}
		}
	}
	return start, failures
}
