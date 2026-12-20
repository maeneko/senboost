//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/helper/server"
)

// serveInstalledHelper starts the freshly installed helper and waits until
// its pipe accepts connections. It runs as a child of the elevated setup
// helper, so it inherits the administrator token without a second UAC prompt;
// the GUI connects to it instead of elevating a helper of its own.
func serveInstalledHelper(helperPath string) error {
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
