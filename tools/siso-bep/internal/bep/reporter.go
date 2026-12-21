package bep

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	buildpb "google.golang.org/genproto/googleapis/devtools/build/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"

	bes "github.com/Hermetiq/hermetiq-k8s/tools/siso-bep/pb/build_event_stream"
)

// reporter turns one build into BEP.
type reporter struct {
	opts     *Options
	conn     *grpc.ClientConn
	pub      *publisher
	tool     Tool
	console  *Console
	preamble sync.Once
	progress int32
	stop     chan struct{}
	stopped  chan struct{}
}

func newReporter(ctx context.Context, opts *Options, tool Tool, inv *Invocation) (*reporter, error) {
	target, creds := opts.BESBackend, credentials.NewTLS(nil)
	switch {
	case strings.HasPrefix(target, "grpc://"):
		target, creds = strings.TrimPrefix(target, "grpc://"), insecure.NewCredentials()
	case strings.HasPrefix(target, "grpcs://"):
		target = strings.TrimPrefix(target, "grpcs://")
	}
	dialOpts := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 60 * time.Second, Timeout: 20 * time.Second}),
	}
	if opts.CredentialHelper != "" {
		if strings.HasPrefix(opts.BESBackend, "grpc://") {
			log.Print("not sending credential helper headers over a plaintext grpc:// connection")
		} else {
			dialOpts = append(dialOpts, grpc.WithPerRPCCredentials(newHelperCredentials(opts.CredentialHelper, opts.BESBackend)))
		}
	}
	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, err
	}
	md, err := requestMetadata(opts)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	pub := newPublisher(buildpb.NewPublishBuildEventClient(conn), md, opts.ProjectID, inv.BuildID, inv.ID)
	// The invocation row must exist before the build's first remote action reaches
	// BB CAL or the cache proxy; bep-nats writes it before this returns.
	if err := pub.lifecycle(ctx, 1, inv.Started, invocationStarted()); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("publish InvocationAttemptStarted: %w", err)
	}
	pub.start(ctx)
	return &reporter{opts: opts, tool: tool, conn: conn, pub: pub, stop: make(chan struct{}), stopped: make(chan struct{})}, nil
}

// requestMetadata is the fixed headers on every BES call. Credential helper
// headers are added per call by helperCredentials.
func requestMetadata(opts *Options) (metadata.MD, error) {
	md := metadata.MD{}
	if opts.ProjectID != "" {
		md.Set("x-hermetiq-project-id", opts.ProjectID)
	}
	if opts.User != "" {
		md.Set("x-forwarded-user", opts.User)
	}
	for _, h := range opts.Headers {
		k, v, ok := strings.Cut(h, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("--bes_header %q is not NAME=VALUE", h)
		}
		md.Append(strings.ToLower(k), v)
	}
	return md, nil
}

func (r *reporter) send(event *bes.BuildEvent, at time.Time) {
	if err := r.pub.send(event, at); err != nil {
		log.Printf("%v", err)
	}
}

// startStreaming waits until the tool has described this build, so the Started
// event carries the real version, targets and flags, then reports console
// output every second.
func (r *reporter) startStreaming(inv *Invocation, c *Console) {
	r.console = c
	go func() {
		defer close(r.stopped)
		deadline := time.After(30 * time.Second)
		poll := time.NewTicker(100 * time.Millisecond)
		defer poll.Stop()
	wait:
		for !r.tool.Describe(inv) {
			select {
			case <-r.stop:
				return
			case <-deadline:
				break wait
			case <-poll.C:
			}
		}
		r.sendPreamble(inv)
		flush := time.NewTicker(time.Second)
		defer flush.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-flush.C:
				r.flushConsole()
			}
		}
	}()
}

func (r *reporter) sendPreamble(inv *Invocation) {
	r.preamble.Do(func() {
		r.send(startedEvent(inv), inv.Started)
		r.send(unstructuredCommandLineEvent(inv), inv.Started)
		r.send(commandLineEvent(inv), inv.Started)
		r.send(optionsParsedEvent(inv), inv.Started)
		r.send(buildMetadataEvent(inv), inv.Started)
		r.send(workspaceStatusEvent(inv), inv.Started)
		r.send(configurationEvent(inv), inv.Started)
	})
}

func (r *reporter) flushConsole() {
	r.flushConsoleOutput(false)
}

func (r *reporter) flushConsoleOutput(final bool) {
	if r.console == nil {
		return
	}
	var stdout, stderr string
	if final {
		stdout, stderr = r.console.drain()
	} else {
		stdout, stderr = r.console.take()
	}
	if stdout == "" && stderr == "" {
		return
	}
	r.send(progressEvent(r.progress, stdout, stderr), time.Time{})
	r.progress++
}

// finishBuild reports the result and everything the tool recorded about the build.
// --flush_timeout bounds all of it: the profile upload, draining the tool
// stream and the final lifecycle event.
func (r *reporter) finishBuild(ctx context.Context, inv *Invocation, result Result) {
	finishedAt := time.Now()
	ctx, cancel := context.WithTimeout(ctx, r.opts.FlushTimeout)
	defer cancel()
	select {
	case <-r.stop:
	default:
		close(r.stop)
	}
	if r.console != nil {
		<-r.stopped
	}
	r.tool.Describe(inv)
	r.sendPreamble(inv)
	r.flushConsoleOutput(true)

	report := r.tool.Collect(inv, result)
	if report.Built {
		// Like "bazel run", report the build and not the program's exit code.
		result.ExitCode = 0
		result.TestsFailed = report.TestsFailed
	}
	if b := report.Build; b != nil {
		uploadCtx, uploadCancel := context.WithTimeout(ctx, max(r.opts.FlushTimeout/2, time.Millisecond))
		defer uploadCancel()
		logURIs := r.uploadTestLogs(uploadCtx, b)
		for _, t := range summarizeTargets(report.Start, b) {
			r.send(targetConfiguredEvent(t, inv.Tool), t.first)
			r.send(targetCompletedEvent(t, inv.Tool), t.last)
			for i, test := range t.tests {
				//nolint:gosec // G115: a count of test runs
				r.send(testResultEvent(report.Start, test, inv.Tool, int32(i+1), logURIs[test]), report.Start.Add(test.End))
			}
			if len(t.tests) > 0 {
				r.send(testSummaryEvent(report.Start, t, inv.Tool, logURIs), finishedAt)
			}
		}
		for _, s := range b.Steps {
			if s.Failed || r.opts.AllActions {
				_, end := s.times(report.Start)
				r.send(actionEvent(report.Start, s, inv.Tool), end)
			}
		}
		r.send(buildMetricsEvent(report.Start, b), finishedAt)
		profileURI := r.uploadProfile(uploadCtx, inv, report.Start, b)
		r.send(buildToolLogsEvent(b, profileURI), finishedAt)
	}
	r.send(finishedEvent(finishedAt, inv.Tool, result, report.Failures), finishedAt)
	streamCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		if reserve := r.opts.FlushTimeout / 5; time.Until(deadline) > reserve {
			var streamCancel context.CancelFunc
			streamCtx, streamCancel = context.WithDeadline(ctx, deadline.Add(-reserve))
			defer streamCancel()
		}
	}
	if err := r.pub.finish(streamCtx); err != nil {
		log.Printf("BES upload incomplete: %v", err)
	}
	if err := r.pub.lifecycle(ctx, 2, finishedAt, invocationFinished(result)); err != nil {
		log.Printf("publish InvocationAttemptFinished: %v", err)
	}
}

// uploadProfile stores a Bazel-format trace of the build in the build's CAS, as
// Bazel does for --profile, and returns its bytestream URI. It returns "" when
// the profile is disabled or the upload fails.
func (r *reporter) uploadProfile(ctx context.Context, inv *Invocation, start time.Time, b *Build) string {
	if r.opts.NoProfile || b.CAS == nil {
		return ""
	}
	profile, err := buildProfile(inv, start, b)
	if err != nil {
		log.Printf("build profile: %v", err)
		return ""
	}
	uri, err := uploadBlob(ctx, *b.CAS, r.opts.CredentialHelper, profile)
	if err != nil {
		log.Printf("upload profile: %v", err)
		return ""
	}
	return uri
}

func (r *reporter) close() { _ = r.conn.Close() }
