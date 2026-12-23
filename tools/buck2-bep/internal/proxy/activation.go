package proxy

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
)

// activatedListener returns the socket a service manager opened for the
// proxy, so the proxy starts only when Buck2 first connects. It returns nil
// when the proxy was started directly.
//
// systemd passes the socket as file descriptor 3 and names this process in
// LISTEN_PID. launchd, with inetdCompatibility Wait, passes it as stdin.
func activatedListener(stdin *os.File) (net.Listener, error) {
	if os.Getenv("LISTEN_PID") == strconv.Itoa(os.Getpid()) {
		n := os.Getenv("LISTEN_FDS")
		for _, v := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
			_ = os.Unsetenv(v)
		}
		if n != "1" {
			return nil, fmt.Errorf("systemd passed %s sockets, want 1: check the proxy's .socket unit", n)
		}
		return fileListener(os.NewFile(3, "systemd socket"))
	}
	if stdin == nil {
		return nil, nil
	}
	if fi, err := stdin.Stat(); err != nil || fi.Mode()&os.ModeSocket == 0 {
		return nil, nil
	}
	return fileListener(stdin)
}

func fileListener(f *os.File) (net.Listener, error) {
	l, err := net.FileListener(f)
	_ = f.Close() // FileListener holds its own copy
	if err != nil {
		return nil, fmt.Errorf("the socket from the service manager: %w", err)
	}
	if _, ok := l.Addr().(*net.TCPAddr); !ok {
		_ = l.Close()
		return nil, errors.New("the socket from the service manager isn't a TCP socket")
	}
	return l, nil
}

// sameAddress reports whether a listener's address is the configured one.
func sameAddress(got net.Addr, want string) bool {
	w, err := net.ResolveTCPAddr("tcp", want)
	if err != nil {
		return false
	}
	g, ok := got.(*net.TCPAddr)
	return ok && g.IP.Equal(w.IP) && g.Port == w.Port
}
