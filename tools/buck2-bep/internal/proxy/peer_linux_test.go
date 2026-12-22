//go:build linux

package proxy

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestFindSocketUID(t *testing.T) {
	client := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40000}
	proxy := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8981}
	c, p := procAddr(client, "/proc/net/tcp"), procAddr(proxy, "/proc/net/tcp")
	if p != "0100007F:2315" {
		t.Fatalf("procAddr = %s", p) // little-endian hosts only, like the CI runners
	}
	table := func(lines ...string) string {
		path := filepath.Join(t.TempDir(), "tcp")
		data := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
		for _, l := range lines {
			data += l + "\n"
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// Another user's established connection.
	uid, err := findSocketUID(table("   0: "+p+" 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 1", "   1: "+c+" "+p+" 01 00000000:00000000 00:00000000 00000000  1234        0 2"), c, p)
	if err != nil || uid != 1234 {
		t.Fatalf("got %d, %v; want 1234", uid, err)
	}
	// A connection already closed shows user 0 in TIME_WAIT; it is not root's.
	_, err = findSocketUID(table("   1: "+c+" "+p+" 06 00000000:00000000 00:00000000 00000000     0        0 0"), c, p)
	if !errors.Is(err, errNoSocket) {
		t.Fatalf("got %v, want errNoSocket", err)
	}
}
