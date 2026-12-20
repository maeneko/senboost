//go:build !windows

package services

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// launchDetached starts the installed GUI in its own session so it outlives
// the setup window (and the SFX wrapper waiting on it).
func launchDetached(path string) error {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// LaunchAfterExit starts appPath once the old process pid has exited, so the
// single-instance lock is free and the freshly replaced GUI binary loads.
func LaunchAfterExit(pid int, appPath string) error {
	script := `i=0; while kill -0 "$1" 2>/dev/null && [ "$i" -lt 150 ]; do sleep 0.1; i=$((i+1)); done; exec "$2"`
	cmd := exec.Command("/bin/sh", "-c", script, "senboost-restart", strconv.Itoa(pid), appPath)
	cmd.Dir = filepath.Dir(appPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
