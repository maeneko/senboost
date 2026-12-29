//go:build windows

package engine

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type lockedLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *lockedLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, string(p))
	return len(p), nil
}

func (l *lockedLines) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "")
}

func TestWinws2StartupInfoLayout(t *testing.T) {
	var si winws2StartupInfo
	// STARTUPINFOEXW must end with the attribute list pointer, right after
	// STARTUPINFOW.
	if got, want := unsafe.Offsetof(si.attributeList), unsafe.Sizeof(si.StartupInfo); got != want {
		t.Fatalf("attribute list offset = %d, want %d", got, want)
	}
}

// TestStartWinws2PipesOutput starts a harmless console program through the
// same launcher winws2 uses and checks that stdout reaches the log and the
// exit code is 0. The second run passes the service desktop explicitly, which
// from an interactive test process is its own winsta0\default.
func TestStartWinws2PipesOutput(t *testing.T) {
	comspec := os.Getenv("ComSpec")
	if comspec == "" {
		t.Skip("ComSpec is not set")
	}
	for _, service := range []bool{false, true} {
		out := &lockedLines{}
		proc, err := startWinws2(comspec, []string{"/c", "echo z2-pipe-ok"}, os.TempDir(), out, service)
		if err != nil {
			t.Fatalf("service=%v: start: %v", service, err)
		}
		code, err := waitForSingle(proc)
		if err != nil || code != 0 {
			t.Fatalf("service=%v: wait: code=%d err=%v", service, code, err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for !strings.Contains(out.text(), "z2-pipe-ok") && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !strings.Contains(out.text(), "z2-pipe-ok") {
			t.Fatalf("service=%v: stdout = %q, want marker", service, out.text())
		}
	}
}

func waitForSingle(proc *winws2Process) (uint32, error) {
	if _, err := windows.WaitForSingleObject(proc.proc, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	err := windows.GetExitCodeProcess(proc.proc, &code)
	_ = windows.CloseHandle(proc.proc)
	return code, err
}
