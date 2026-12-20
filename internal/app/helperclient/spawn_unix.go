//go:build !windows

package helperclient

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// configureSpawn detaches the development helper into its own session so it
// survives a terminal Ctrl-C and can be reattached on the next run.
func configureSpawn(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

const helperSpawnWait = 3 * time.Second

func startHelper(ctx context.Context, path string, args []string) error {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = os.Environ()
	configureSpawn(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
