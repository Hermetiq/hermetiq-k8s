//go:build !linux

package proxy

import (
	"errors"
	"net"
)

// errNoPeerUID means the platform doesn't say who owns a connection. The
// client certificate still decides who may use the proxy.
var errNoPeerUID = errors.New("the caller's user ID isn't available on this platform")

func peerUID(net.Conn) (int, error) { return -1, errNoPeerUID }
