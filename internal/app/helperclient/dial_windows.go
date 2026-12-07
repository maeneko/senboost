//go:build windows

package helperclient

import (
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

func dialSocket(addr string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(addr, &timeout)
}
