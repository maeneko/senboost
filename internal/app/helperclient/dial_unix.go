//go:build !windows

package helperclient

import (
	"net"
	"time"
)

func dialSocket(addr string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", addr, timeout)
}
