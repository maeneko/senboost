//go:build windows

package helperclient

import (
	"os/exec"
	"syscall"
)

// configureSpawn hides the helper console window on Windows.
func configureSpawn(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
