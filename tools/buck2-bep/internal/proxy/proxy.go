package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/Hermetiq/hermetiq-k8s/tools/buck2-bep/internal/bep"
)

// forwardedHeaders is all the request metadata the proxy passes on, besides
// what gRPC itself sets. Everything else a client sends is dropped, including
// any credentials, so upstream sees only the helper's.
var forwardedHeaders = []string{
	"build.bazel.remote.execution.v2.requestmetadata-bin",
}

// upstreamKeepalive matches what Buck2 itself uses on a direct connection:
// a ping every 30 seconds, idle or not. Without it, an idle connection can be
// dropped by a NAT or load balancer, and the next calls on it fail.
var upstreamKeepalive = keepalive.ClientParameters{
	Time:                30 * time.Second,
	Timeout:             10 * time.Second,
	PermitWithoutStream: true,
}

// maxStreamsPerConn limits each of Buck2's connections to the proxy to the
// number of calls Hermetiq's load balancer allows on one connection, so Buck2
// can't start more calls through the proxy than it could directly. The proxy
// holds each forwarded message until upstream takes it, so this also bounds
// its memory.
const maxStreamsPerConn = 100

// frame is one gRPC message, passed on without decoding it.
type frame struct{ data mem.BufferSlice }

// rawCodec passes messages through as bytes. It names itself "proto" so the
// content type stays application/grpc+proto in both directions.
type rawCodec struct{}

func (rawCodec) Marshal(v any) (mem.BufferSlice, error) {
	f, ok := v.(*frame)
	if !ok {
		return nil, fmt.Errorf("rawCodec: unexpected %T", v)
	}
	// gRPC frees what Marshal returns once it is sent.
	data := f.data
	f.data = nil
	return data, nil
}

func (rawCodec) Unmarshal(data mem.BufferSlice, v any) error {
	f, ok := v.(*frame)
	if !ok {
		return fmt.Errorf("rawCodec: unexpected %T", v)
	}
	data.Ref()
	f.data = data
	return nil
}

func (rawCodec) Name() string { return "proto" }

// Proxy forwards gRPC calls from Buck2 to one upstream, with the credential
// helper's headers.
type Proxy struct {
	cfg   *Config
	conns []*grpc.ClientConn
	next  atomic.Uint64
	// Logger gets one line per refused connection and per failed call. It
	// never gets headers, tokens or message contents.
	Logger *log.Logger
}

// New dials the upstream connections. Calls through them get the helper's
// headers, from a helper run whose stderr is discarded: it can echo what it
// was given.
func New(cfg *Config, logger *log.Logger) (*Proxy, error) {
	if err := checkHelper(cfg.CredentialHelper); err != nil {
		return nil, err
	}
	host, err := cfg.UpstreamHost()
	if err != nil {
		return nil, err
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.UpstreamCA != "" {
		pool, err := loadPool(cfg.UpstreamCA)
		if err != nil {
			return nil, err
		}
		tlsCfg.RootCAs = pool
	}
	creds := bep.NewHelperCredentials(cfg.CredentialHelper, "https://"+host, nil)
	p := &Proxy{cfg: cfg, Logger: logger}
	for range cfg.Connections {
		conn, err := grpc.NewClient("dns:///"+host,
			grpc.WithTransportCredentials(credentials.NewTLS(tlsCfg)),
			grpc.WithPerRPCCredentials(creds),
			grpc.WithUserAgent("buck2-bep-proxy"),
			grpc.WithKeepaliveParams(upstreamKeepalive),
			grpc.WithDefaultCallOptions(
				grpc.ForceCodecV2(rawCodec{}),
				grpc.MaxCallRecvMsgSize(cfg.MaxMessageBytes),
				grpc.MaxCallSendMsgSize(cfg.MaxMessageBytes),
			),
		)
		if err != nil {
			p.Close()
			return nil, err
		}
		p.conns = append(p.conns, conn)
	}
	return p, nil
}

// Close closes the upstream connections.
func (p *Proxy) Close() {
	for _, c := range p.conns {
		_ = c.Close()
	}
}

// Server returns the gRPC server Buck2 talks to.
func (p *Proxy) Server(tlsCfg *tls.Config) *grpc.Server {
	return grpc.NewServer(
		grpc.Creds(credentials.NewTLS(tlsCfg)),
		grpc.ForceServerCodecV2(rawCodec{}),
		grpc.UnknownServiceHandler(p.handle),
		grpc.MaxRecvMsgSize(p.cfg.MaxMessageBytes),
		grpc.MaxSendMsgSize(p.cfg.MaxMessageBytes),
		grpc.MaxConcurrentStreams(maxStreamsPerConn),
		// Buck2's client may ping an idle connection; don't close it for that.
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 5 * time.Second, PermitWithoutStream: true}),
	)
}

// handle forwards one call, whatever its method, as a bidirectional stream.
func (p *Proxy) handle(_ any, ss grpc.ServerStream) error {
	method, ok := grpc.MethodFromServerStream(ss)
	if !ok {
		return status.Error(codes.Internal, "no method")
	}
	started := time.Now()
	in, _ := metadata.FromIncomingContext(ss.Context())
	out := metadata.MD{}
	for _, k := range forwardedHeaders {
		if v := in.Get(k); len(v) > 0 {
			out[k] = v
		}
	}
	// The server stream's context carries the client's deadline, and ends
	// when the client goes away.
	ctx, cancel := context.WithCancel(ss.Context())
	defer cancel()
	ctx = metadata.NewOutgoingContext(ctx, out)
	conn := p.conns[p.next.Add(1)%uint64(len(p.conns))]
	cs, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, method)
	if err != nil {
		p.logf("%s: %v (%s)", method, status.Code(err), time.Since(started).Round(time.Millisecond))
		return err
	}

	go func() {
		for {
			f := &frame{}
			if err := ss.RecvMsg(f); err != nil {
				if errors.Is(err, io.EOF) {
					_ = cs.CloseSend()
				} else {
					cancel() // the client is gone
				}
				return
			}
			if err := cs.SendMsg(f); err != nil {
				f.data.Free()
				// The upstream's status comes from RecvMsg below.
				return
			}
		}
	}()

	sentHeader := false
	for {
		f := &frame{}
		err := cs.RecvMsg(f)
		if !sentHeader {
			if md, herr := cs.Header(); herr == nil && len(md) > 0 {
				if err != nil {
					_ = ss.SetHeader(md)
				} else {
					_ = ss.SendHeader(md)
				}
			}
			sentHeader = true
		}
		if err != nil {
			ss.SetTrailer(cs.Trailer())
			if errors.Is(err, io.EOF) {
				return nil
			}
			if c := status.Code(err); c != codes.NotFound && c != codes.Canceled {
				p.logf("%s: %v (%s)", method, c, time.Since(started).Round(time.Millisecond))
			}
			return err
		}
		if err := ss.SendMsg(f); err != nil {
			f.data.Free()
			return err
		}
	}
}

func (p *Proxy) logf(format string, args ...any) {
	if p.Logger != nil {
		p.Logger.Printf(format, args...)
	}
}

// Listen opens the proxy's loopback port, or takes the socket a service
// manager opened on it. A port that is taken is an error: Buck2's
// configuration names it, so the proxy never picks another.
func Listen(cfg *Config, logger *log.Logger) (net.Listener, error) {
	return listen(cfg, logger, os.Stdin)
}

func listen(cfg *Config, logger *log.Logger, stdin *os.File) (net.Listener, error) {
	if err := checkLoopback(cfg.Listen); err != nil {
		return nil, err
	}
	l, err := activatedListener(stdin)
	if err != nil {
		return nil, err
	}
	if l != nil {
		if !sameAddress(l.Addr(), cfg.Listen) {
			_ = l.Close()
			return nil, fmt.Errorf("the service manager's socket is on %s, but the proxy is set up for %s: run \"buck2-bep proxy service\" again", l.Addr(), cfg.Listen)
		}
	} else if l, err = net.Listen("tcp", cfg.Listen); err != nil {
		return nil, fmt.Errorf("listen on %s: %w (is another proxy running?)", cfg.Listen, err)
	}
	return &uidListener{Listener: l, uid: os.Getuid(), logger: logger}, nil
}

// errNoSocket usually means the client closed the connection before it could
// be checked.
var errNoSocket = errors.New("the connection closed before its user could be checked")

// uidListener drops connections from other users before any TLS, where the
// platform says who owns them.
type uidListener struct {
	net.Listener
	uid    int
	logger *log.Logger
}

func (l *uidListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, err := peerUID(conn)
		switch {
		case err != nil && runtime.GOOS != "linux":
			return conn, nil // the client certificate still applies
		case errors.Is(err, errNoSocket):
			// Nothing to report: a client checking that the port is open.
		case err != nil:
			l.logger.Printf("dropped a connection from %s: %v", conn.RemoteAddr(), err)
		case uid != l.uid:
			l.logger.Printf("refused a connection from user ID %d", uid)
		default:
			return conn, nil
		}
		_ = conn.Close()
	}
}

// Run serves the proxy in dir until ctx ends.
func Run(ctx context.Context, dir string, logger *log.Logger) error {
	cfg, err := LoadConfig(dir)
	if err != nil {
		return err
	}
	tlsCfg, expires, err := serverTLS(dir)
	if err != nil {
		return err
	}
	if time.Until(expires) < RenewBefore {
		logger.Printf("the proxy's certificates expire %s: run \"buck2-bep proxy init\" again to renew them", expires.Format(time.DateOnly))
	}
	p, err := New(cfg, logger)
	if err != nil {
		return err
	}
	defer p.Close()
	l, err := Listen(cfg, logger)
	if err != nil {
		return err
	}
	srv := p.Server(tlsCfg)
	go func() {
		<-ctx.Done()
		srv.GracefulStop()
	}()
	host, _ := cfg.UpstreamHost()
	logger.Printf("forwarding %s to %s over %d connections", cfg.Listen, host, cfg.Connections)
	return srv.Serve(l)
}
