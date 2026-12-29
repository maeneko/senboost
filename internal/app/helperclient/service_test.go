package helperclient

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// useServiceGate swaps the Windows service-ownership hook for the test.
func useServiceGate(t *testing.T, blocked bool) {
	t.Helper()
	original := consoleHelperBlockedByService
	consoleHelperBlockedByService = func() bool { return blocked }
	t.Cleanup(func() { consoleHelperBlockedByService = original })
}

// missingHelperAddr returns a socket / pipe address nobody is listening on.
func missingHelperAddr() string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\senboost-test-missing-%d`, time.Now().UnixNano())
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("senboost-test-missing-%d.sock", time.Now().UnixNano()))
}

func TestMaybeSpawnBlockedByWindowsService(t *testing.T) {
	t.Setenv("SENBOOST_NO_SPAWN", "")
	useServiceGate(t, true)

	c := New(missingHelperAddr())
	err := c.maybeSpawn(context.Background())
	if err == nil || !strings.Contains(err.Error(), "helper service is managed by Windows") {
		t.Fatalf("maybeSpawn() = %v, want managed-by-Windows refusal", err)
	}

	c.spawnMu.Lock()
	last := c.lastSpawn
	c.spawnMu.Unlock()
	if !last.IsZero() {
		t.Fatalf("lastSpawn = %v after a blocked spawn, want zero (throttle must not start)", last)
	}
}

func TestMaybeSpawnProceedsWhenServiceGateAllows(t *testing.T) {
	t.Setenv("SENBOOST_NO_SPAWN", "")
	useServiceGate(t, false)

	c := New(missingHelperAddr())
	// Pretend a spawn just happened so the call stops at the throttle check:
	// reaching it proves the gate allowed the attempt without launching a
	// real elevated process.
	c.spawnMu.Lock()
	c.lastSpawn = time.Now()
	c.spawnMu.Unlock()

	err := c.maybeSpawn(context.Background())
	if err == nil || !strings.Contains(err.Error(), "throttled") {
		t.Fatalf("maybeSpawn() = %v, want throttle error after passing the gate", err)
	}
}

func TestConnectKeepsDialErrorWhileServiceOwnsPipe(t *testing.T) {
	t.Setenv("SENBOOST_NO_SPAWN", "")
	useServiceGate(t, true)

	c := New(missingHelperAddr())
	defer c.Close()

	err := c.connect(context.Background())
	if err == nil {
		t.Fatal("connect() = nil without a helper on the other end")
	}
	if strings.Contains(err.Error(), "managed by Windows") {
		t.Fatalf("connect() surfaced the spawn-gate error instead of the dial error: %v", err)
	}
	if !strings.Contains(err.Error(), "dial helper") {
		t.Fatalf("connect() = %v, want the original dial error", err)
	}

	c.spawnMu.Lock()
	last := c.lastSpawn
	c.spawnMu.Unlock()
	if !last.IsZero() {
		t.Fatalf("lastSpawn = %v after blocked connect, want zero", last)
	}
}

func TestServiceOwnsPipeOutsideWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows SCM probe")
	}
	if serviceOwnsPipe() {
		t.Fatal("serviceOwnsPipe() = true on a platform without an SCM")
	}
}
