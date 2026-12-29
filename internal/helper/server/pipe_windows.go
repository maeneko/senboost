//go:build windows

package server

import (
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/maeneko/senboost/internal/appdir"
)

func listen(addr string) (net.Listener, error) {
	return winio.ListenPipe(addr, &winio.PipeConfig{SecurityDescriptor: pipeSecurityDescriptor()})
}

// pipeSecurityDescriptor grants full control to SYSTEM, Administrators, the
// user running the helper and — for the LocalSystem service — the desktop
// user that installed it. The UI runs at medium integrity, so the elevated
// helper's pipe must still be reachable for the same user.
func pipeSecurityDescriptor() string {
	var b strings.Builder
	b.WriteString("D:P(A;;GA;;;SY)(A;;GA;;;BA)")

	seen := make(map[string]bool, 2)
	add := func(sid string) {
		if sid == "" || seen[sid] {
			return
		}
		seen[sid] = true
		fmt.Fprintf(&b, "(A;;GA;;;%s)", sid)
	}

	if user, err := windows.GetCurrentProcessToken().GetTokenUser(); err == nil && user.User.Sid != nil {
		add(user.User.Sid.String())
	}
	// The service runs as LocalSystem, so its own token SID is SYSTEM; the
	// installing desktop user's SID is recorded by setup before the service
	// starts. A missing or malformed file is ignored: the base ACL stays.
	add(pipeUserSID())
	return b.String()
}

// pipeUserSID reads the SID setup recorded for the service pipe ACL.
func pipeUserSID() string {
	data, err := os.ReadFile(appdir.PipeUserSIDPath())
	if err != nil {
		return ""
	}
	sid, err := windows.StringToSid(strings.TrimSpace(string(data)))
	if err != nil {
		return ""
	}
	return sid.String()
}

func cleanupSocket(string) {}

func dial(addr string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(addr, &timeout)
}
