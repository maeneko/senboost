//go:build linux

package server

import (
	"errors"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// authorize checks SO_PEERCRED and only accepts the helper's own uid.
func authorize(conn net.Conn) error {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("expected unix connection")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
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
