//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/helper/server"
	"github.com/maeneko/senboost/internal/helper/setup"
)

// serveInstalledHelper makes the freshly installed helper available to the
// GUI and waits until its pipe accepts connections. The helper runs as the
// registered SenBoostHelper Windows service (started at boot, independent of
// the GUI). Only when no service is registered (e.g. SENBOOST_SETUP_NO_SERVICE
// during tests) it falls back to a hidden child of the elevated setup helper,
// which inherits the administrator token without a second UAC prompt.
func serveInstalledHelper(helperPath string) error {
	if err := setup.StartInstalledService(); err == nil {
		return waitForHelperPipe()
	} else if !errors.Is(err, setup.ErrServiceNotInstalled) {
		return err
	}

	// No service registered: spawn a plain helper process instead.
	if helperPath == "" {
		return fmt.Errorf("installed helper path is empty")
	}
	cmd := exec.Command(helperPath, "serve", "--engine=auto")
	cmd.Env = os.Environ()
	// Never hold the install directory as CWD: a later update or uninstall
	// must be able to remove it.
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()

	return waitForHelperPipe()
}

// waitForHelperPipe polls the helper pipe for a few seconds: the service
// listener is already up when the SCM reports running, a spawned child needs a
// moment longer.
func waitForHelperPipe() error {
	addr := appdir.SocketAddress()
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for {
		conn, err := server.Dial(addr, 300*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		lastErr = err
		if time.Now().After(deadline) {
			return fmt.Errorf("installed helper did not start listening: %w", lastErr)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
