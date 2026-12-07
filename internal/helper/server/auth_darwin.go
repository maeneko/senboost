//go:build darwin

package server

import (
	"errors"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// authorize checks the peer's effective uid with LOCAL_PEERCRED. The helper
// only accepts connections from the user that owns the socket (or root).
func authorize(conn net.Conn) error {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("expected unix connection")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Xucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return err
	}
	if sockErr != nil {
		return sockErr
	}
	uid := int(cred.Uid)
	if uid == os.Getuid() {
		return nil
	}
	if os.Geteuid() == 0 {
		if local, ok := conn.LocalAddr().(*net.UnixAddr); ok {
			if info, statErr := os.Stat(local.Name); statErr == nil {
				if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == uid {
					return nil
				}
			}
		}
	}
	return errors.New("peer uid is not authorized")
}
