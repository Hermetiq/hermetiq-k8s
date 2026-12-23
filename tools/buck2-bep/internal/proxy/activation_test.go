package proxy

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// socketFile opens a loopback listener and returns a copy of its socket, as
// a service manager would pass it, and its address.
func socketFile(t *testing.T) (*os.File, string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	f, err := l.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	return f, l.Addr().String()
}

func TestUsesTheServiceManagersSocket(t *testing.T) {
	t.Parallel()
	f, addr := socketFile(t)
	l, err := listen(&Config{Listen: addr}, nil, f)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, ok := l.(*uidListener); !ok {
		t.Fatalf("got %T, want the user ID check in front of the socket", l)
	}
	accepted := make(chan error, 1)
	go func() {
		c, err := l.Accept()
		if err == nil {
			_ = c.Close()
		}
		accepted <- err
	}()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := <-accepted; err != nil {
		t.Fatalf("accept on the inherited socket: %v", err)
	}
}

func TestRefusesASocketOnTheWrongAddress(t *testing.T) {
	t.Parallel()
	f, addr := socketFile(t)
	_, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	other := net.JoinHostPort("127.0.0.1", strconv.Itoa(p+1))
	_, err := listen(&Config{Listen: other}, nil, f)
	if err == nil || !strings.Contains(err.Error(), "service manager's socket is on "+addr) {
		t.Fatalf("got %v, want a mismatch error", err)
	}
}

func TestListensItselfWithoutAServiceManager(t *testing.T) {
	t.Parallel()
	notSocket, err := os.Create(filepath.Join(t.TempDir(), "stdin"))
	if err != nil {
		t.Fatal(err)
	}
	defer notSocket.Close()
	l, err := listen(&Config{Listen: "127.0.0.1:0"}, nil, notSocket)
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
}

// TestRefusesSeveralSystemdSockets sets LISTEN_* for this process, so it
// doesn't run in parallel.
func TestRefusesSeveralSystemdSockets(t *testing.T) {
	t.Setenv("LISTEN_PID", strconv.Itoa(os.Getpid()))
	t.Setenv("LISTEN_FDS", "2")
	_, err := listen(&Config{Listen: "127.0.0.1:8981"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "systemd passed 2 sockets") {
		t.Fatalf("got %v, want an error about the socket count", err)
	}
	if os.Getenv("LISTEN_PID") != "" {
		t.Error("LISTEN_PID was left set for child processes")
	}
}
