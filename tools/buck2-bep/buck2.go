package main

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/bep"
	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/proxy"
)

// buck2Build is one Buck2 build. It implements bep.Tool.
type buck2Build struct {
	id          string
	cmd         command
	remote      remoteConfig
	rootCell    string
	eventLog    string
	buildReport string
	daemons     daemonRecords
}

// remoteConfig is the part of [buck2_re_client] the wrapper needs.
type remoteConfig struct {
	engine, cache, cas, instance string
	tls                          bool
	// proxy is the local proxy's address when Buck2 goes through
	// "buck2-bep proxy"; engine, cache and cas are then the proxy's upstream.
	proxy string
	// headerNames and headerVars come from http_headers, without its values.
	headerNames []string
	headerVars  []headerVar
}

// projectRoot finds the project the way Buck2 does: the outermost directory
// with a .buckconfig, but no further up than one with a .buckroot.
func projectRoot(dir string) string {
	root := dir
	home, _ := os.UserHomeDir()
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".buckconfig")); err == nil {
			if d == home {
				return root
			}
			root = d
		}
		if _, err := os.Stat(filepath.Join(d, ".buckroot")); err == nil || filepath.Dir(d) == d {
			return root
		}
	}
}

// query asks Buck2 for its version and configuration. This starts the Buck2
// daemon if it isn't running, which the build would do anyway.
func (b *buck2Build) query(ctx context.Context, inv *bep.Invocation) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	inv.ToolVersion = "buck2"
	if out, err := b.buck2(ctx, nil, "--version"); err == nil {
		inv.ToolVersion = toolVersion(string(out))
	}

	// Ask for these keys only: the section can hold credentials. Of
	// http_headers, only the header names and variables are kept.
	keys := []string{"address", "engine_address", "action_cache_address", "cas_address", "instance_name", "tls", "tls_client_cert", "http_headers"}
	args := []string{"audit", "config", "--json"}
	args = append(args, b.cmd.config...)
	for _, k := range keys {
		args = append(args, "buck2_re_client."+k)
	}
	config := map[string]string{}
	if out, err := b.buck2(ctx, nil, args...); err != nil {
		log.Printf("can't read the Buck2 configuration: %v", err)
	} else if err := json.Unmarshal(out, &config); err != nil {
		log.Printf("can't read the Buck2 configuration: %v", err)
	}
	value := func(k string) string { return os.ExpandEnv(config["buck2_re_client."+k]) }
	b.remote = remoteConfig{
		engine:   cmp.Or(value("engine_address"), value("address")),
		cache:    cmp.Or(value("action_cache_address"), value("address")),
		cas:      cmp.Or(value("cas_address"), value("address")),
		instance: value("instance_name"),
		tls:      !strings.EqualFold(value("tls"), "false"),
	}
	b.remote.headerNames, b.remote.headerVars = parseHTTPHeaders(config["buck2_re_client.http_headers"])
	b.remote.useProxy(value("tls_client_cert"))
	if !b.cmd.has("--local-only") {
		inv.RemoteExecutor = b.remote.engine
	}
	if !b.cmd.has("--no-remote-cache") {
		inv.RemoteCache = b.remote.cache
	}

	cells := map[string]string{}
	args = append([]string{"audit", "cell", "--json"}, b.cmd.config...)
	if out, err := b.buck2(ctx, nil, args...); err == nil && json.Unmarshal(out, &cells) == nil {
		for name, path := range cells {
			if path == inv.WorkspaceDir {
				b.rootCell = name
			}
		}
	}
}

// buck2 runs the user's buck2 with args, and env added to the environment.
func (b *buck2Build) buck2(ctx context.Context, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, b.cmd.args[0], args...) //nolint:gosec // G204: the user's own buck2
	cmd.WaitDelay = time.Second
	// This command must not use the ID that is meant for the build.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, invocationIDEnv+"=") })
	cmd.Env = append(cmd.Env, env...)
	return cmd.Output()
}

// toolVersion shortens "buck2 2026-12-10-9f6389dc9a5bb5b30eb471ba7a7d665a20ece516"
// to "buck2 2026-12-10-9f6389dc".
func toolVersion(out string) string {
	fields := strings.Fields(out)
	if len(fields) < 2 {
		return "buck2"
	}
	version := fields[1]
	if i := strings.LastIndexByte(version, '-') + 1; len(version)-i == 40 {
		version = version[:i+8]
	}
	return "buck2 " + version
}

// Prepare adds the files that the report is made from, unless the command
// already names its own.
func (b *buck2Build) Prepare(args []string) (newArgs []string, cleanup func()) {
	cleanup = func() {}
	if b.cmd.subcommand == "" {
		log.Printf("only %s are reported in detail", strings.Join(buildSubcommands, ", "))
		return args, cleanup
	}
	b.eventLog, b.buildReport = b.cmd.flag("--event-log"), b.cmd.flag("--build-report")
	if b.eventLog != "" && b.buildReport != "" {
		return args, cleanup
	}
	dir, err := os.MkdirTemp("", "buck2-bep-")
	if err != nil {
		log.Printf("no event log: %v", err)
		return args, cleanup
	}
	var flags []string
	if b.eventLog == "" {
		b.eventLog = filepath.Join(dir, "events.json-lines.gz")
		flags = append(flags, "--event-log="+b.eventLog)
	}
	if b.buildReport == "" {
		b.buildReport = filepath.Join(dir, "report.json")
		flags = append(flags, "--build-report="+b.buildReport)
	}
	return b.cmd.insert(flags...), func() { _ = os.RemoveAll(dir) }
}

// Collect reads the event log and the build report.
func (b *buck2Build) Collect(inv *bep.Invocation) *bep.Report {
	report := &bep.Report{Start: inv.Started}
	if b.eventLog == "" {
		return report
	}
	events, err := readEventLog(b.eventLog)
	switch {
	case err != nil:
		log.Printf("no event log: %v", err)
		return report
	case events.traceID != b.id:
		log.Print("the event log is from another build; skipping it")
		return report
	}
	report.Start = events.start
	build := events.build(b.rootCell)
	build.CAS = bep.NewCASTarget(b.remote.cas, b.remote.instance, !b.remote.tls)
	for _, s := range build.Steps {
		if s.Failure != nil {
			report.Failures = append(report.Failures, s.Failure.Message())
		}
	}
	if len(report.Failures) == 0 {
		report.Failures = events.errors
	}
	if len(report.Failures) == 0 {
		report.TestsFailed = len(events.testFailures) > 0
		report.Failures = events.testFailures
	}
	targets, err := readBuildReport(b.buildReport, b.id)
	if err != nil {
		log.Printf("no build report: %v", err)
	}
	for _, t := range targets {
		if kind := events.kinds[t.Label]; kind != "" {
			t.Kind = kind + " rule"
		}
		t.Label = bazelLabel(t.Label, b.rootCell)
	}
	build.Targets = targets
	report.Build = build
	return report
}

// bazelLabel writes a Buck2 label the way Bazel does, which Hermetiq expects:
// root//a:b is //a:b, and prelude//a:b is @prelude//a:b.
func bazelLabel(label, rootCell string) string {
	cell, rest, ok := strings.Cut(label, "//")
	switch {
	case !ok:
		return label
	case cell == "" || cell == rootCell:
		return "//" + rest
	default:
		return "@" + cell + "//" + rest
	}
}

// useProxy notices when Buck2 talks to Buildbarn through "buck2-bep proxy".
// The proxy's client certificate sits in the proxy's directory, next to its
// configuration, which names the real Buildbarn address. The wrapper reports
// that address, and uploads to it directly with the credential helper: the
// proxy accepts only Buck2's certificate, and Hermetiq accepts profile links
// only to the project's own Buildbarn.
func (r *remoteConfig) useProxy(clientCert string) {
	address := cmp.Or(r.engine, r.cache, r.cas)
	if clientCert == "" || !isLoopback(address) {
		return
	}
	upstream, err := proxy.ReadUpstream(filepath.Dir(clientCert))
	if err != nil {
		return // a local Buildbarn, not the proxy
	}
	r.proxy = remoteHost(address)
	for _, a := range []*string{&r.engine, &r.cache, &r.cas} {
		if isLoopback(*a) {
			*a = upstream
		}
	}
}

func isLoopback(address string) bool {
	host, _, err := net.SplitHostPort(remoteHost(address))
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
