//go:build !windows

package helperclient

import (
	"os/exec"
	"syscall"
)

// configureSpawn detaches the development helper into its own session so it
// survives a terminal Ctrl-C and can be reattached on the next run.
func configureSpawn(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
