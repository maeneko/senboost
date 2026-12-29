package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
)

// Existing Install/Remove tests exercise temp directories, not the machine's
// real engine or the SCM; keep the platform cleanup hook inert unless a test
// opts in, and never register/delete real services (Windows CI runs as admin).
func TestMain(m *testing.M) {
	bypassProcessCleanup = func(logFn) error { return nil }
	if os.Getenv(EnvSetupNoService) == "" {
		_ = os.Setenv(EnvSetupNoService, "1")
	}
	// Keep the temp diagnostic installer log out of the real temp directory
	// during tests unless a test overrides it.
	if os.Getenv(appdir.EnvInstallerDiagLog) == "" {
		diagDir, err := os.MkdirTemp("", "senboost-test-diag-*")
		if err == nil {
			_ = os.Setenv(appdir.EnvInstallerDiagLog, filepath.Join(diagDir, "diag.log"))
			code := m.Run()
			_ = os.RemoveAll(diagDir)
			os.Exit(code)
		}
	}
	os.Exit(m.Run())
}

func TestIsBypassProcessName(t *testing.T) {
	matches := []string{
		"winws",
		"winws.exe",
		"WINWS2.EXE",
		`C:\zapret\bin\winws.exe`,
		`C:\Program Files\SenBoost\zapret2\bin\winws2.exe`,
		"winws2-legacy.exe",
		"winws_old.exe",
		"winws2_backup",
		"WinDivert",
		"WinDivert.exe",
		"WinDivert64.exe",
		"WinDivert2.2.exe",
		"windivert-helper.exe",
		"senboost-helper",
		"senboost-helper.exe",
		`"C:\Program Files\SenBoost\bin\senboost-helper.exe"`,
		"/opt/senboost/bin/senboost-helper",
		"sen-helper.exe",
	}
	for _, name := range matches {
		if !isBypassProcessName(name) {
			t.Fatalf("isBypassProcessName(%q) = false, want true", name)
		}
	}
	nonMatches := []string{
		"",
		"   ",
		"senboost.exe",
		"senboost",
		"explorer.exe",
		"electron.exe",
		"awg-helper.exe",
		"SenAWG.exe",
		"senawg-helper.exe",
		"winwsd.exe",
		"winwscript.exe",
		"my-winws.exe",
		"windivertx.exe",
	}
	for _, name := range nonMatches {
		if isBypassProcessName(name) {
			t.Fatalf("isBypassProcessName(%q) = true, want false", name)
		}
	}
}

func TestIsWinDivertServiceName(t *testing.T) {
	for _, name := range []string{"WinDivert", "windivert", "WinDivert2.2", "WinDivert1.4", "WinDivert64"} {
		if !isWinDivertServiceName(name) {
			t.Fatalf("isWinDivertServiceName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "SenBoostHelper", "WinDivertX", "Dnscache"} {
		if isWinDivertServiceName(name) {
			t.Fatalf("isWinDivertServiceName(%q) = true, want false", name)
		}
	}
}

func TestMatchingBypassPIDsSkipsSelfAndUnrelated(t *testing.T) {
	entries := []processEntry{
		{PID: 0, Name: "System Idle Process"},
		{PID: 4, Name: "System"},
		{PID: 50, Name: "senboost-helper.exe"}, // self
		{PID: 60, Name: "senboost-helper.exe"},
		{PID: 70, Name: "winws.exe"},
		{PID: 80, Name: "winws2.exe"},
		{PID: 90, Name: "WinDivert64.exe"},
		{PID: 100, Name: "senboost.exe"},
		{PID: 110, Name: "awg-helper.exe"},
	}
	got := matchingBypassPIDs(entries, 50)
	want := []uint32{60, 70, 80, 90}
	if len(got) != len(want) {
		t.Fatalf("matchingBypassPIDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("matchingBypassPIDs = %v, want %v", got, want)
		}
	}
}

func TestRunBypassCleanupTerminatesThenStopsService(t *testing.T) {
	entries := []processEntry{
		{PID: 50, Name: "senboost-helper.exe"},
		{PID: 60, Name: "senboost-helper.exe"},
		{PID: 70, Name: "winws.exe"},
		{PID: 80, Name: "winws2.exe"},
		{PID: 90, Name: "WinDivert.exe"},
		{PID: 100, Name: "senboost.exe"},
	}
	var killed []uint32
	serviceStopped := false
	err := runBypassCleanup(cleanupEnv{
		selfPID: 50,
		list: func() ([]processEntry, error) {
			return append([]processEntry(nil), entries...), nil
		},
		kill: func(pid uint32) error {
			killed = append(killed, pid)
			kept := entries[:0]
			for _, entry := range entries {
				if entry.PID != pid {
					kept = append(kept, entry)
				}
			}
			entries = kept
			return nil
		},
		service: func() error {
			if len(matchingBypassPIDs(entries, 50)) != 0 {
				t.Fatal("service stopped while bypass processes were still alive")
			}
			serviceStopped = true
			return nil
		},
		sleep:   func(time.Duration) {},
		timeout: time.Second,
	})
	if err != nil {
		t.Fatalf("runBypassCleanup() error: %v", err)
	}
	if !serviceStopped {
		t.Fatal("WinDivert service stop was not called")
	}
	if len(killed) != 4 {
		t.Fatalf("killed = %v, want 4 non-self bypass processes", killed)
	}
	for _, pid := range killed {
		if pid == 50 || pid == 100 {
			t.Fatalf("killed forbidden pid %d (killed = %v)", pid, killed)
		}
	}
}

func TestRunBypassCleanupFailsWhenServiceFails(t *testing.T) {
	err := runBypassCleanup(cleanupEnv{
		list:    func() ([]processEntry, error) { return nil, nil },
		kill:    func(uint32) error { return nil },
		service: func() error { return errors.New("driver did not stop") },
	})
	if err == nil {
		t.Fatal("runBypassCleanup() ignored a WinDivert service stop failure")
	}
}

func TestRunBypassCleanupFailsWhenProcessesRemain(t *testing.T) {
	serviceStopped := false
	err := runBypassCleanup(cleanupEnv{
		selfPID: 50,
		list: func() ([]processEntry, error) {
			return []processEntry{{PID: 70, Name: "winws2.exe"}}, nil
		},
		kill:    func(uint32) error { return errors.New("access denied") },
		service: func() error { serviceStopped = true; return nil },
		sleep:   func(time.Duration) {},
		timeout: time.Millisecond,
	})
	if err == nil {
		t.Fatal("runBypassCleanup() succeeded with a surviving process")
	}
	if serviceStopped {
		t.Fatal("WinDivert service stop must not run while a bypass process survives")
	}
}

func TestInstallAndRemoveStopBypassProcesses(t *testing.T) {
	original := bypassProcessCleanup
	t.Cleanup(func() { bypassProcessCleanup = original })

	calls := 0
	bypassProcessCleanup = func(logFn) error {
		calls++
		return nil
	}
	target := t.TempDir()
	if _, err := Install(Options{Target: target, Version: "test"}); err != nil {
		t.Fatalf("Install() error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("cleanup calls after Install = %d, want 1", calls)
	}
	if err := Remove(Options{Target: target}); err != nil {
		t.Fatalf("Remove() error: %v", err)
	}
	if calls != 2 {
		t.Fatalf("cleanup calls after Remove = %d, want 2", calls)
	}
}

func TestInstallStopsBeforeTouchingFiles(t *testing.T) {
	original := bypassProcessCleanup
	t.Cleanup(func() { bypassProcessCleanup = original })

	bypassProcessCleanup = func(logFn) error { return errors.New("helper still running") }
	target := t.TempDir()
	if _, err := Install(Options{Target: target, Version: "test"}); err == nil {
		t.Fatal("Install() succeeded although cleanup failed")
	}
	if _, err := os.Stat(target + "/install.json"); !os.IsNotExist(err) {
		t.Fatalf("manifest written despite cleanup failure: %v", err)
	}
	if err := Remove(Options{Target: target}); err == nil {
		t.Fatal("Remove() succeeded although cleanup failed")
	}
}

func TestRunBypassCleanupLogsDetails(t *testing.T) {
	entries := []processEntry{
		{PID: 50, Name: "senboost-helper.exe"}, // self, never touched
		{PID: 70, Name: "winws.exe"},
		{PID: 80, Name: "winws2.exe"},
	}
	var logs []string
	serviceCalled := false
	err := runBypassCleanup(cleanupEnv{
		selfPID: 50,
		list:    func() ([]processEntry, error) { return append([]processEntry(nil), entries...), nil },
		kill: func(pid uint32) error {
			kept := entries[:0]
			for _, entry := range entries {
				if entry.PID != pid {
					kept = append(kept, entry)
				}
			}
			entries = kept
			return nil
		},
		service: func() error {
			serviceCalled = true
			return nil
		},
		sleep:   func(time.Duration) {},
		timeout: time.Second,
		log:     func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	if err != nil {
		t.Fatalf("runBypassCleanup() error: %v", err)
	}
	if !serviceCalled {
		t.Fatal("service stop was not called")
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{
		"bypass cleanup: terminating 2 process(es): winws.exe(pid=70), winws2.exe(pid=80)",
		"bypass cleanup: processes terminated=2 killFailures=0",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("cleanup log missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "senboost-helper.exe") {
		t.Fatalf("cleanup log mentions the helper itself (self PID):\n%s", joined)
	}
}

func TestRunBypassCleanupLogsFailureDetails(t *testing.T) {
	var logs []string
	err := runBypassCleanup(cleanupEnv{
		selfPID: 50,
		list:    func() ([]processEntry, error) { return []processEntry{{PID: 70, Name: "winws2.exe"}}, nil },
		kill:    func(uint32) error { return errors.New("access denied") },
		service: func() error {
			t.Fatal("service stop must not run while a bypass process survives")
			return nil
		},
		sleep:   func(time.Duration) {},
		timeout: time.Millisecond,
		log:     func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	if err == nil {
		t.Fatal("runBypassCleanup() succeeded with a surviving process")
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{
		"bypass cleanup: terminating 1 process(es): winws2.exe(pid=70)",
		"bypass cleanup: terminate winws2.exe(pid=70) failed: access denied",
		"bypass cleanup: processes still running after",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("failure cleanup log missing %q:\n%s", want, joined)
		}
	}
}
