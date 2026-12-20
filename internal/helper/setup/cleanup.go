package setup

import (
	"fmt"
	"strings"
	"time"
)

// bypassProcessCleanup is called by Install and Remove before installed files
// are touched. Only Windows has processes and a WinDivert driver service to
// stop; tests replace this hook so they never touch real processes.
var bypassProcessCleanup = cleanupBypassProcesses

// processEntry is one process-table row (Windows Toolhelp32 snapshot).
type processEntry struct {
	PID  uint32
	Name string
}

// isBypassProcessName matches processes that must not survive an update,
// reinstall or removal: winws/winws2, WinDivert-related binaries and the
// SenBoost helper. Paths and the .exe suffix are stripped first.
func isBypassProcessName(name string) bool {
	name = strings.Trim(strings.TrimSpace(name), `"`)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimSuffix(name, ".exe")
	if name == "" {
		return false
	}
	switch name {
	case "winws", "winws2", "windivert", "senboost-helper", "sen-helper":
		return true
	}
	return isNameTokenPrefixed(name, "winws") || isNameTokenPrefixed(name, "windivert")
}

// isWinDivertServiceName matches the WinDivert kernel driver service and
// versioned variants such as WinDivert2.2 or WinDivert1.4.
func isWinDivertServiceName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return name == "windivert" || isNameTokenPrefixed(name, "windivert")
}

// isNameTokenPrefixed reports whether name is prefix plus a version or
// variant suffix (digit, dash, underscore or space), never a plain word.
func isNameTokenPrefixed(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) || len(name) == len(prefix) {
		return false
	}
	c := name[len(prefix)]
	return c == ' ' || c == '-' || c == '_' || (c >= '0' && c <= '9')
}

// matchingBypassPIDs returns running process IDs that cleanup must terminate,
// never including the helper executing setup/remove itself.
func matchingBypassPIDs(entries []processEntry, selfPID uint32) []uint32 {
	var pids []uint32
	for _, entry := range entries {
		if entry.PID == 0 || entry.PID == selfPID {
			continue
		}
		if isBypassProcessName(entry.Name) {
			pids = append(pids, entry.PID)
		}
	}
	return pids
}

type cleanupEnv struct {
	selfPID uint32
	list    func() ([]processEntry, error)
	kill    func(pid uint32) error
	service func() error
	sleep   func(time.Duration)
	timeout time.Duration
}

// runBypassCleanup terminates matching processes, retries until they disappear
// (so Windows releases executable and DLL locks), then stops WinDivert's
// driver service. A leftover process or a driver that refuses to stop is an
// error: copying or deleting the installed files would fail anyway.
func runBypassCleanup(env cleanupEnv) error {
	if env.list == nil || env.kill == nil {
		return nil
	}
	sleep := env.sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	timeout := env.timeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		entries, err := env.list()
		if err != nil {
			return fmt.Errorf("list processes: %w", err)
		}
		pids := matchingBypassPIDs(entries, env.selfPID)
		if len(pids) == 0 {
			break
		}
		for _, pid := range pids {
			_ = env.kill(pid)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("не удалось остановить процессы обхода (осталось %d)", len(pids))
		}
		sleep(100 * time.Millisecond)
	}
	if env.service != nil {
		if err := env.service(); err != nil {
			return fmt.Errorf("stop WinDivert service: %w", err)
		}
	}
	return nil
}
