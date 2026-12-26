//go:build !windows

package updater

import (
	"os/exec"
	"syscall"
)

// launchInstaller starts the Linux .run installer in its own session. The
// script unpacks the payload and starts `senboost --setup`, which hands over to
// the running window; this process must not wait for it.
func launchInstaller(path string) error {
	cmd := exec.Command("bash", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
