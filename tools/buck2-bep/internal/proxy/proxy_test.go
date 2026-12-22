package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/http2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// upstream is a fake Buildbarn. It echoes every message back, and records
// the metadata and authority of each call.
type upstream struct {
	addr  string
	caPEM string

	// hold blocks calls to a method ending in /Hold until it is closed.
	hold chan struct{}

	mu    sync.Mutex
	calls []metadata.MD
}

func (u *upstream) seen() []metadata.MD {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]metadata.MD(nil), u.calls...)
}

// upstreamCert returns a server certificate for 127.0.0.1 and the file
// holding the CA that issued it.
func upstreamCert(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	caCert, caKey, err := newCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	server := &x509.Certificate{IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if err := issue(filepath.Join(dir, "up.pem"), server, caCert, caKey); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "up.pem"), filepath.Join(dir, "up.pem"))
	if err != nil {
		t.Fatal(err)
	}
	return pair, filepath.Join(dir, CACertFile)
}

func startUpstream(t *testing.T) *upstream {
	t.Helper()
	pair, caPEM := upstreamCert(t)
	u := &upstream{caPEM: caPEM, hold: make(chan struct{})}
	srv := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})),
		grpc.ForceServerCodecV2(rawCodec{}),
		grpc.MaxRecvMsgSize(DefaultMaxMessageBytes),
		grpc.MaxSendMsgSize(DefaultMaxMessageBytes),
		grpc.UnknownServiceHandler(func(_ any, ss grpc.ServerStream) error {
			md, _ := metadata.FromIncomingContext(ss.Context())
			u.mu.Lock()
			u.calls = append(u.calls, md)
			u.mu.Unlock()
			method, _ := grpc.MethodFromServerStream(ss)
			if strings.HasSuffix(method, "/Missing") {
				ss.SetTrailer(metadata.Pairs("x-detail", "gone"))
				return status.Error(codes.NotFound, "no such blob")
			}
			if strings.HasSuffix(method, "/Hold") {
				select {
				case <-u.hold:
				case <-ss.Context().Done():
				}
				return nil
			}
			_ = ss.SendHeader(metadata.Pairs("x-upstream", "yes"))
			for {
				f := &frame{}
				if err := ss.RecvMsg(f); err != nil {
					if errors.Is(err, io.EOF) {
						return nil
					}
					return err
				}
				if err := ss.SendMsg(f); err != nil {
					return err
				}
			}
		}),
	)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	u.addr = l.Addr().String()
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(srv.Stop)
	return u
}

// writeHelper writes a credential helper that answers with token-<n>, n
// counting its runs, and an expiry expiresIn from now. With fail, it exits 1
// after writing a "secret" to stderr.
func writeHelper(t *testing.T, dir string, expiresIn time.Duration, fail bool) (helper, runs string) {
	t.Helper()
	runs = filepath.Join(dir, "runs")
	script := fmt.Sprintf(`#!/bin/sh
cat >/dev/null
echo run >> %q
n=$(wc -l < %q | tr -d ' ')
`, runs, runs)
	if fail {
		script += "echo 'helper-secret' >&2\nexit 1\n"
	} else {
		script += fmt.Sprintf(`exp=$(date -u -d "@$(( $(date +%%s) + %d ))" +%%Y-%%m-%%dT%%H:%%M:%%SZ 2>/dev/null || date -u -r "$(( $(date +%%s) + %d ))" +%%Y-%%m-%%dT%%H:%%M:%%SZ)
printf '{"headers":{"x-hermetiq-m2m-access-token":["token-%%s"]},"expires":"%%s"}' "$n" "$exp"
`, int(expiresIn.Seconds()), int(expiresIn.Seconds()))
	}
	helper = filepath.Join(dir, "helper.sh")
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return helper, runs
}

type running struct {
	dir  string
	addr string
	logs *bytes.Buffer
}

// startProxy runs init and the proxy against u, on a free port.
func startProxy(t *testing.T, u *upstream, expiresIn time.Duration, fail bool) *running {
	t.Helper()
	base := t.TempDir()
	helper, _ := writeHelper(t, base, expiresIn, fail)
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "proxy")
	cfg := &Config{Listen: "127.0.0.1:0", Upstream: "grpcs://" + u.addr, CredentialHelper: helper, UpstreamCA: u.caPEM, Connections: 3}
	if err := Init(dir, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg, _, err := serverTLS(dir)
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	logger := log.New(&lockedWriter{w: logs}, "", 0)
	p, err := New(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	l, err := Listen(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	srv := p.Server(tlsCfg)
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Stop(); p.Close() })
	return &running{dir: dir, addr: l.Addr().String(), logs: logs}
}

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// buck2Client connects the way Buck2 does: trusting the proxy's CA, with the
// client certificate from clientPEM ("" for none).
func buck2Client(t *testing.T, r *running, clientPEM string, opts ...grpc.DialOption) *grpc.ClientConn {
	t.Helper()
	pool, err := loadPool(filepath.Join(r.dir, CACertFile))
	if err != nil {
		t.Fatal(err)
	}
	// Check the certificate for localhost ourselves, so a test can send any
	// :authority.
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // G402: verified below
		VerifyConnection: func(cs tls.ConnectionState) error {
			inter := x509.NewCertPool()
			for _, c := range cs.PeerCertificates[1:] {
				inter.AddCert(c)
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: pool, Intermediates: inter, DNSName: "localhost"})
			return err
		},
	}
	if clientPEM != "" {
		pair, err := tls.LoadX509KeyPair(clientPEM, clientPEM)
		if err != nil {
			t.Fatal(err)
		}
		tlsCfg.Certificates = []tls.Certificate{pair}
	}
	opts = append(opts,
		grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)),
		grpc.WithDefaultCallOptions(grpc.ForceCodecV2(rawCodec{}), grpc.MaxCallRecvMsgSize(DefaultMaxMessageBytes), grpc.MaxCallSendMsgSize(DefaultMaxMessageBytes)),
	)
	conn, err := grpc.NewClient("passthrough:///"+r.addr, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func msg(b []byte) *frame { return &frame{data: mem.BufferSlice{mem.SliceBuffer(b)}} }

// call sends msgs on one stream and returns what comes back.
func call(ctx context.Context, conn *grpc.ClientConn, method string, msgs ...[]byte) ([][]byte, metadata.MD, error) {
	cs, err := conn.NewStream(ctx, &grpc.StreamDesc{ClientStreams: true, ServerStreams: true}, method)
	if err != nil {
		return nil, nil, err
	}
	for _, m := range msgs {
		if err := cs.SendMsg(msg(m)); err != nil {
			break
		}
	}
	_ = cs.CloseSend()
	var got [][]byte
	for {
		f := &frame{}
		if err := cs.RecvMsg(f); err != nil {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			header, _ := cs.Header()
			return got, header, err
		}
		got = append(got, f.data.Materialize())
		f.data.Free()
	}
}

func TestForwardsWithHelperHeadersOnly(t *testing.T) {
	u := startUpstream(t)
	r := startProxy(t, u, time.Hour, false)
	conn := buck2Client(t, r, filepath.Join(r.dir, ClientFile), grpc.WithAuthority("elsewhere.example:443"))

	ctx := metadata.AppendToOutgoingContext(context.Background(),
		"authorization", "Bearer client-token",
		"x-hermetiq-m2m-access-token", "client-token",
		"x-hermetiq-project-id", "other-project",
		"x-forwarded-user", "admin",
		"cookie", "session=1",
		"build.bazel.remote.execution.v2.requestmetadata-bin", "\x0a\x03abc",
	)
	big := bytes.Repeat([]byte("x"), 10<<20)
	got, header, err := call(ctx, conn, "/build.bazel.remote.execution.v2.ContentAddressableStorage/BatchUpdateBlobs", []byte("one"), big, []byte("three"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || string(got[0]) != "one" || !bytes.Equal(got[1], big) || string(got[2]) != "three" {
		t.Fatalf("echo came back as %d messages", len(got))
	}
	if header.Get("x-upstream")[0] != "yes" {
		t.Errorf("upstream response header not passed back: %v", header)
	}

	calls := u.seen()
	if len(calls) != 1 {
		t.Fatalf("upstream saw %d calls", len(calls))
	}
	md := calls[0]
	if v := md.Get("x-hermetiq-m2m-access-token"); len(v) != 1 || v[0] != "token-1" {
		t.Errorf("token = %q, want only the helper's", v)
	}
	for _, k := range []string{"authorization", "x-hermetiq-project-id", "x-forwarded-user", "cookie"} {
		if v := md.Get(k); len(v) > 0 {
			t.Errorf("client's %s reached upstream: %q", k, v)
		}
	}
	if v := md.Get("build.bazel.remote.execution.v2.requestmetadata-bin"); len(v) != 1 || v[0] != "\x0a\x03abc" {
		t.Errorf("request metadata = %q", v)
	}
	if v := md.Get(":authority"); len(v) != 1 || v[0] != u.addr {
		t.Errorf(":authority = %q, want the configured upstream %s", v, u.addr)
	}
}

func TestStatusAndTrailersPassBack(t *testing.T) {
	u := startUpstream(t)
	r := startProxy(t, u, time.Hour, false)
	conn := buck2Client(t, r, filepath.Join(r.dir, ClientFile))
	_, _, err := call(context.Background(), conn, "/build.bazel.remote.execution.v2.ActionCache/Missing", []byte("x"))
	if s, _ := status.FromError(err); s.Code() != codes.NotFound || s.Message() != "no such blob" {
		t.Fatalf("got %v, want upstream's NotFound", err)
	}
}

func TestRefusesClientsWithoutBuck2sCertificate(t *testing.T) {
	u := startUpstream(t)
	r := startProxy(t, u, time.Hour, false)
	other := startProxy(t, u, time.Hour, false) // a different CA

	for name, cert := range map[string]string{
		"no certificate":              "",
		"another proxy's client":      filepath.Join(other.dir, ClientFile),
		"the proxy's own server cert": filepath.Join(r.dir, ServerFile),
	} {
		t.Run(name, func(t *testing.T) {
			conn := buck2Client(t, r, cert)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, _, err := call(ctx, conn, "/build.bazel.remote.execution.v2.Capabilities/GetCapabilities", []byte("x")); err == nil {
				t.Fatal("call went through")
			}
		})
	}
	if n := len(u.seen()); n != 0 {
		t.Fatalf("upstream saw %d calls from refused clients", n)
	}
}

func TestBuck2RefusesAnImpostor(t *testing.T) {
	// Another process holds the port, with a certificate from a CA of its
	// own. A client trusting only the proxy's CA must not talk to it.
	u := startUpstream(t)
	r := startProxy(t, u, time.Hour, false)
	impostor := startProxy(t, u, time.Hour, false)
	fake := &running{dir: r.dir, addr: impostor.addr}
	conn := buck2Client(t, fake, filepath.Join(r.dir, ClientFile))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := call(ctx, conn, "/build.bazel.remote.execution.v2.Capabilities/GetCapabilities", []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("got %v, want a certificate error", err)
	}
	if n := len(u.seen()); n != 0 {
		t.Fatalf("upstream saw %d calls", n)
	}
}

func TestRenewsTokenPerCall(t *testing.T) {
	u := startUpstream(t)
	// Headers that expire within the refresh slack are renewed on the next call.
	r := startProxy(t, u, 10*time.Second, false)
	conn := buck2Client(t, r, filepath.Join(r.dir, ClientFile))
	for range 2 {
		if _, _, err := call(context.Background(), conn, "/x.Y/Z", []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	calls := u.seen()
	if a, b := calls[0].Get("x-hermetiq-m2m-access-token"), calls[1].Get("x-hermetiq-m2m-access-token"); a[0] == b[0] {
		t.Fatalf("both calls used %q", a)
	}
}

func TestFailingHelperBacksOffAndStaysQuiet(t *testing.T) {
	u := startUpstream(t)
	r := startProxy(t, u, time.Hour, true)
	conn := buck2Client(t, r, filepath.Join(r.dir, ClientFile))
	for range 5 {
		_, _, err := call(context.Background(), conn, "/x.Y/Z", []byte("x"))
		if status.Code(err) != codes.Unavailable && status.Code(err) != codes.Unauthenticated {
			t.Fatalf("got %v", err)
		}
		if strings.Contains(err.Error(), "helper-secret") {
			t.Fatalf("helper's stderr reached the client: %v", err)
		}
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(r.dir), "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "run"); n != 1 {
		t.Fatalf("helper ran %d times for 5 calls within the back-off", n)
	}
	if strings.Contains(r.logs.String(), "helper-secret") {
		t.Fatal("helper's stderr was logged")
	}
}

func TestPeerUID(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux only")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		c, err := net.Dial("tcp", l.Addr().String())
		if err == nil {
			time.Sleep(time.Second)
			_ = c.Close()
		}
	}()
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	uid, err := peerUID(conn)
	if err != nil || uid != os.Getuid() {
		t.Fatalf("peerUID = %d, %v; want %d", uid, err, os.Getuid())
	}
}

func TestConfigChecks(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	helper, _ := writeHelper(t, base, time.Hour, false)
	good := func() *Config {
		return &Config{Upstream: "grpcs://bb.example.com:443", CredentialHelper: helper}
	}
	for name, change := range map[string]func(*Config){
		"plaintext upstream":      func(c *Config) { c.Upstream = "grpc://bb.example.com:443" },
		"upstream without scheme": func(c *Config) { c.Upstream = "bb.example.com:443" },
		"upstream with a path":    func(c *Config) { c.Upstream = "grpcs://bb.example.com:443/x" },
		"listen on all addresses": func(c *Config) { c.Listen = "0.0.0.0:8981" },
		"listen on a LAN address": func(c *Config) { c.Listen = "192.168.1.2:8981" },
		"no helper":               func(c *Config) { c.CredentialHelper = "" },
		"relative helper":         func(c *Config) { c.CredentialHelper = "helper.sh" },
	} {
		t.Run(name, func(t *testing.T) {
			c := good()
			change(c)
			if err := Init(filepath.Join(base, "p"), c); err == nil {
				t.Fatal("accepted")
			}
		})
	}

	dir := filepath.Join(base, "ok")
	if err := Init(dir, good()); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{ConfigFile, CACertFile, CAKeyFile, ServerFile, ClientFile} {
		info, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %04o, want 0600", f, info.Mode().Perm())
		}
	}
	if _, err := LoadConfig(dir); err != nil {
		t.Fatal(err)
	}

	// Running init again keeps the CA, so Buck2's tls_ca_certs stays valid.
	ca1, _ := os.ReadFile(filepath.Join(dir, CACertFile))
	client1, _ := os.ReadFile(filepath.Join(dir, ClientFile))
	if err := Init(dir, good()); err != nil {
		t.Fatal(err)
	}
	ca2, _ := os.ReadFile(filepath.Join(dir, CACertFile))
	client2, _ := os.ReadFile(filepath.Join(dir, ClientFile))
	if !bytes.Equal(ca1, ca2) || bytes.Equal(client1, client2) {
		t.Fatal("init again should keep the CA and renew the client certificate")
	}

	refused := func(what string, chmod func() error, undo func() error) {
		t.Helper()
		if err := chmod(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = undo() }()
		_, err := LoadConfig(dir)
		if err == nil {
			_, _, err = serverTLS(dir)
		}
		if err == nil {
			err = checkHelper(helper)
		}
		if err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	refused("group-writable config",
		func() error { return os.Chmod(filepath.Join(dir, ConfigFile), 0o620) },
		func() error { return os.Chmod(filepath.Join(dir, ConfigFile), 0o600) })
	refused("directory open to others",
		func() error { return os.Chmod(dir, 0o755) },
		func() error { return os.Chmod(dir, 0o700) })
	refused("readable client key",
		func() error { return os.Chmod(filepath.Join(dir, ClientFile), 0o644) },
		func() error { return os.Chmod(filepath.Join(dir, ClientFile), 0o600) })
	refused("group-writable helper",
		func() error { return os.Chmod(helper, 0o770) },
		func() error { return os.Chmod(helper, 0o700) })
	refused("helper in a world-writable directory",
		func() error { return os.Chmod(base, 0o777) },
		func() error { return os.Chmod(base, 0o700) })
}

func TestListenRefusesATakenPort(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if _, err := Listen(&Config{Listen: l.Addr().String()}, log.New(io.Discard, "", 0)); err == nil {
		t.Fatal("listened on a taken port")
	}
}

func TestLimitsCallsPerConnection(t *testing.T) {
	t.Parallel()
	u := startUpstream(t)
	r := startProxy(t, u, time.Hour, false)
	conn := buck2Client(t, r, filepath.Join(r.dir, ClientFile))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Upstream accepts every call, so only the proxy can hold some back.
	const calls = maxStreamsPerConn + 50
	for range calls {
		go func() {
			s, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, "/test.Svc/Hold")
			if err == nil {
				_ = s.SendMsg(msg([]byte("x")))
			}
		}()
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(u.seen()) < maxStreamsPerConn && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if got := len(u.seen()); got != maxStreamsPerConn {
		t.Fatalf("upstream got %d of %d calls at once, want %d", got, calls, maxStreamsPerConn)
	}
	close(u.hold)
	deadline = time.Now().Add(10 * time.Second)
	for len(u.seen()) < calls && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := len(u.seen()); got != calls {
		t.Fatalf("upstream got %d calls once the first finished, want %d", got, calls)
	}
}

// TestPingsAnIdleUpstream changes upstreamKeepalive, so it doesn't run in
// parallel.
func TestPingsAnIdleUpstream(t *testing.T) {
	saved := upstreamKeepalive
	t.Cleanup(func() { upstreamKeepalive = saved })
	upstreamKeepalive.Time = 10 * time.Second // gRPC's minimum

	pair, caPEM := upstreamCert(t)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}, NextProtos: []string{"h2"}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	pinged := make(chan struct{}, 1)
	// A bare HTTP/2 server that answers SETTINGS and PING, and nothing else.
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		preface := make([]byte, len(http2.ClientPreface))
		if _, err := io.ReadFull(c, preface); err != nil {
			return
		}
		fr := http2.NewFramer(c, c)
		_ = fr.WriteSettings()
		for {
			f, err := fr.ReadFrame()
			if err != nil {
				return
			}
			switch f := f.(type) {
			case *http2.SettingsFrame:
				if !f.IsAck() {
					_ = fr.WriteSettingsAck()
				}
			case *http2.PingFrame:
				if !f.IsAck() {
					_ = fr.WritePing(true, f.Data)
					select {
					case pinged <- struct{}{}:
					default:
					}
				}
			}
		}
	}()

	base := t.TempDir()
	helper, _ := writeHelper(t, base, time.Hour, false)
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := New(&Config{Upstream: "grpcs://" + l.Addr().String(), CredentialHelper: helper, UpstreamCA: caPEM, Connections: 1, MaxMessageBytes: DefaultMaxMessageBytes}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	p.conns[0].Connect()
	select {
	case <-pinged:
	case <-time.After(upstreamKeepalive.Time + 10*time.Second):
		t.Fatal("the proxy never pinged its idle upstream connection")
	}
}
