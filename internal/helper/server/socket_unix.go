//go:build !windows

package server

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func listen(addr string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(addr), 0o700); err != nil {
		return nil, err
	}
	// A stale socket from a crashed helper must not block startup, but a live
	// one must: probe before removing.
	if _, err := os.Stat(addr); err == nil {
		conn, dialErr := net.DialTimeout("unix", addr, 200*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("helper is already listening on %s", addr)
		}
		_ = os.Remove(addr)
	}
	ln, err := net.Listen("unix", addr)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(addr, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	// A root helper serves a user-owned state directory: hand the socket to
	// that user so the unprivileged GUI can connect (auth checks the socket
	// owner as well as the helper's uid).
	if os.Geteuid() == 0 {
		if info, statErr := os.Stat(filepath.Dir(addr)); statErr == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				_ = os.Chown(addr, int(st.Uid), int(st.Gid))
			}
		}
	}
	return ln, nil
}

func cleanupSocket(addr string) {
	_ = os.Remove(addr)
}

func dial(addr string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", addr, timeout)
}
