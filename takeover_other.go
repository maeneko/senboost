//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/maeneko/senboost/internal/app/services"
)

// closeRunningInstance stops the old release of the installed app on Unix so a
// standalone setup can replace its files and launch the new build after it
// exits. Processes are matched by their resolved executable path: the temporary
// setup binary is also called senboost and must keep running.
func closeRunningInstance() error {
	installed := services.InstalledAppPath()
	if installed == "" {
		return nil
	}
	target, err := filepath.EvalSymlinks(installed)
	if err != nil {
		target = installed
	}
	self := os.Getpid()
	var pids []int
	if entries, err := os.ReadDir("/proc"); err == nil {
		for _, entry := range entries {
			pid, convErr := strconv.Atoi(entry.Name())
			if convErr != nil || pid == self {
				continue
			}
			exe, linkErr := os.Readlink(filepath.Join("/proc", entry.Name(), "exe"))
			if linkErr == nil && exe == target {
				pids = append(pids, pid)
			}
		}
	} else if out, psErr := exec.Command("ps", "-axo", "pid=,comm=").Output(); psErr == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			pid, convErr := strconv.Atoi(fields[0])
			if convErr != nil || pid == self {
				continue
			}
			exe := strings.Join(fields[1:], " ")
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
			if exe == target {
				pids = append(pids, pid)
			}
		}
	}
	if len(pids) == 0 {
		return nil
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		alive := false
		for _, pid := range pids {
			if err := syscall.Kill(pid, 0); err == nil || errors.Is(err, syscall.EPERM) {
				alive = true
				break
			}
		}
		if !alive {
			return nil
		}
		if time.Now().After(deadline) {
			for _, pid := range pids {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
			return fmt.Errorf("запущенный SenBoost не завершился")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
