//go:build windows

package server

import (
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

func listen(addr string) (net.Listener, error) {
	return winio.ListenPipe(addr, nil)
}

func cleanupSocket(string) {}

func dial(addr string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(addr, &timeout)
}
