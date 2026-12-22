//go:build linux

package proxy

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// peerUID returns the user ID that owns the client end of a loopback TCP
// connection, from /proc/net/tcp and /proc/net/tcp6. The client's socket has
// our listen address as its remote end.
func peerUID(conn net.Conn) (int, error) {
	local, ok1 := conn.LocalAddr().(*net.TCPAddr)
	remote, ok2 := conn.RemoteAddr().(*net.TCPAddr)
	if !ok1 || !ok2 {
		return -1, fmt.Errorf("not a TCP connection: %T", conn.RemoteAddr())
	}
	for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		uid, err := findSocketUID(file, procAddr(remote, file), procAddr(local, file))
		if err == nil {
			return uid, nil
		}
		if !os.IsNotExist(err) && !errors.Is(err, errNoSocket) {
			return -1, err
		}
	}
	return -1, errNoSocket
}

// errNoSocket usually means the client closed the connection before it could
// be checked.
var errNoSocket = errors.New("the connection closed before its user could be checked")

const tcpEstablished = "01"

// procAddr formats an address the way /proc/net/tcp{,6} prints it: the
// address as 32-bit words in host byte order, then the port, all in hex.
func procAddr(a *net.TCPAddr, file string) string {
	var b strings.Builder
	ip := a.IP.To4()
	if strings.HasSuffix(file, "6") {
		ip = a.IP.To16()
	}
	if ip == nil {
		return ""
	}
	for i := 0; i < len(ip); i += 4 {
		fmt.Fprintf(&b, "%08X", binary.NativeEndian.Uint32(ip[i:i+4]))
	}
	fmt.Fprintf(&b, ":%04X", a.Port)
	return b.String()
}

func findSocketUID(file, local, remote string) (int, error) {
	if local == "" || remote == "" {
		return -1, errNoSocket
	}
	f, err := os.Open(file) //nolint:gosec // G304: fixed /proc paths
	if err != nil {
		return -1, err
	}
	defer func() { _ = f.Close() }()
	s := bufio.NewScanner(f)
	for s.Scan() {
		// sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid ...
		// Only an established socket has its owner's user ID: a closed one
		// waiting out TIME_WAIT shows 0.
		fields := strings.Fields(s.Text())
		if len(fields) < 8 || fields[1] != local || fields[2] != remote || fields[3] != tcpEstablished {
			continue
		}
		return strconv.Atoi(fields[7])
	}
	if err := s.Err(); err != nil {
		return -1, err
	}
	return -1, errNoSocket
}
