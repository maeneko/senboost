//go:build linux

package main

import (
	"os"
	"syscall"

	"github.com/maeneko/senboost/internal/appdir"
)

// chownHelperLogToStateDir gives a log file created while the helper ran as
// root (elevated setup via pkexec, with --state-dir pointing at the desktop
// user's state directory) back to that user. Otherwise the installed systemd
// service, which runs as the user, could not append to its own helper.log.
func chownHelperLogToStateDir(logPath string) {
	if logPath == "" || os.Geteuid() != 0 {
		return
	}
	info, err := os.Stat(appdir.StateDir())
	if err != nil {
		return
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return
	}
	_ = os.Chown(logPath, int(st.Uid), int(st.Gid))
	// Rotation may already have left numbered files behind; claim them too.
	for _, suffix := range []string{".1", ".2"} {
		_ = os.Chown(logPath+suffix, int(st.Uid), int(st.Gid))
	}
}
