//go:build windows

package appdir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogDirWindowsUsesWritableStateDir(t *testing.T) {
	state := filepath.Join(t.TempDir(), "SenBoost")
	local := filepath.Join(t.TempDir(), "Local")
	t.Setenv(EnvLogDir, "")
	t.Setenv(EnvStateDir, state)
	t.Setenv("LOCALAPPDATA", local)

	want := filepath.Join(state, "logs")
	if got := LogDir(); got != want {
		t.Fatalf("LogDir() = %q, want %q", got, want)
	}
	info, err := os.Stat(want)
	if err != nil || !info.IsDir() {
		t.Fatalf("LogDir() did not create %q: %v", want, err)
	}
}

func TestLogDirWindowsFallsBackToLocalAppData(t *testing.T) {
	state := filepath.Join(t.TempDir(), "SenBoost")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	// A plain file named "logs" blocks creating the log directory under the
	// state dir, which is how a non-admin GUI meets a restricted ProgramData.
	if err := os.WriteFile(filepath.Join(state, "logs"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(t.TempDir(), "Local")
	t.Setenv(EnvLogDir, "")
	t.Setenv(EnvStateDir, state)
	t.Setenv("LOCALAPPDATA", local)

	want := filepath.Join(local, "SenBoost", "logs")
	if got := LogDir(); got != want {
		t.Fatalf("LogDir() = %q, want fallback %q", got, want)
	}
}
