//go:build windows

package server

import (
	"fmt"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func listen(addr string) (net.Listener, error) {
	sd, err := pipeSecurityDescriptor()
	if err != nil {
		return winio.ListenPipe(addr, nil)
	}
	return winio.ListenPipe(addr, &winio.PipeConfig{SecurityDescriptor: sd})
}

// pipeSecurityDescriptor grants full control to SYSTEM, Administrators and
// the user running the helper. The UI runs at medium integrity, so the
// elevated helper's pipe must still be reachable for the same user.
func pipeSecurityDescriptor() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;%s)", user.User.Sid.String()), nil
}

func cleanupSocket(string) {}

func dial(addr string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(addr, &timeout)
}
