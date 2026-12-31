package appdir

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPipeUserSIDPathFollowsStateDir(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	t.Setenv(EnvStateDir, state)
	want := filepath.Join(state, "pipe-user.sid")
	if got := PipeUserSIDPath(); got != want {
		t.Fatalf("PipeUserSIDPath() = %q, want %q", got, want)
	}
}

func TestInstallerDiagLogPathDefaultsToTempRoot(t *testing.T) {
	t.Setenv(EnvInstallerDiagLog, "")
	want := filepath.Join(os.TempDir(), "SenBoost-installer.log")
	if got := InstallerDiagLogPath(); got != want {
		t.Fatalf("InstallerDiagLogPath() = %q, want %q", got, want)
	}
	if filepath.Base(want) != InstallerDiagLogName {
		t.Fatalf("InstallerDiagLogName = %q, want the file name of %q", InstallerDiagLogName, want)
	}
}

func TestInstallerDiagLogPathRespectsOverride(t *testing.T) {
	override := filepath.Join(t.TempDir(), "diag.log")
	t.Setenv(EnvInstallerDiagLog, override)
	if got := InstallerDiagLogPath(); got != override {
		t.Fatalf("InstallerDiagLogPath() = %q, want override %q", got, override)
	}
}

func TestLogDirRespectsOverride(t *testing.T) {
	override := filepath.Join(t.TempDir(), "custom-logs")
	t.Setenv(EnvLogDir, override)
	t.Setenv(EnvStateDir, filepath.Join(t.TempDir(), "state"))
	if got := LogDir(); got != override {
		t.Fatalf("LogDir() = %q, want override %q", got, override)
	}
}

func TestLogDirFollowsStateDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses %ProgramData% or the LocalAppData fallback; covered by appdir_windows_test.go")
	}
	state := filepath.Join(t.TempDir(), "state")
	t.Setenv(EnvLogDir, "")
	t.Setenv(EnvStateDir, state)
	want := filepath.Join(state, "logs")
	if got := LogDir(); got != want {
		t.Fatalf("LogDir() = %q, want %q", got, want)
	}
}
