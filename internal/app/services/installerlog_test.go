package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/app/events"
	"github.com/maeneko/senboost/internal/appdir"
)

// TestMain keeps the temp diagnostic installer log out of the real temp
// directory unless a test overrides appdir.EnvInstallerDiagLog.
func TestMain(m *testing.M) {
	if os.Getenv(appdir.EnvInstallerDiagLog) == "" {
		diagDir, err := os.MkdirTemp("", "senboost-services-test-diag-*")
		if err == nil {
			_ = os.Setenv(appdir.EnvInstallerDiagLog, filepath.Join(diagDir, "diag.log"))
			code := m.Run()
			_ = os.RemoveAll(diagDir)
			os.Exit(code)
		}
	}
	os.Exit(m.Run())
}

// isolateDiagLog points the temp diagnostic log at a fresh file for the test.
func isolateDiagLog(t *testing.T) string {
	t.Helper()
	diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	t.Setenv(appdir.EnvInstallerDiagLog, diag)
	return diag
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func TestAppendInstallerLogCreatesTargetAndMirrorsToTemp(t *testing.T) {
	diag := isolateDiagLog(t)
	target := filepath.Join(t.TempDir(), "nested", "SenBoost")
	appendInstallerLog(target, "setup started: target=%s", target)
	appendInstallerLog(target, "result: ok")

	for name, path := range map[string]string{
		"target": filepath.Join(target, InstallerLogName),
		"temp":   diag,
	} {
		lines := readLines(t, path)
		if len(lines) != 2 {
			t.Fatalf("%s log lines = %d (%q), want 2", name, len(lines), lines)
		}
		stamp, rest, ok := strings.Cut(lines[0], " ")
		if !ok {
			t.Fatalf("%s line %q has no timestamp", name, lines[0])
		}
		if _, err := time.Parse(time.RFC3339, stamp); err != nil {
			t.Fatalf("%s timestamp %q is not RFC3339: %v", name, stamp, err)
		}
		if want := "[app] setup started: target=" + target; rest != want {
			t.Fatalf("%s line 0 body = %q, want %q", name, rest, want)
		}
		if !strings.HasSuffix(lines[1], " [app] result: ok") {
			t.Fatalf("%s line 1 = %q, want [app] result: ok", name, lines[1])
		}
	}
}

func TestAppendInstallerLogWritesTempWhenTargetUnavailable(t *testing.T) {
	diag := isolateDiagLog(t)
	// The target path is a regular file: the target log cannot be created,
	// but the temp diagnostic copy must still receive the line.
	notADir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	appendInstallerLog(notADir, "survives bad target")

	lines := readLines(t, diag)
	if len(lines) != 1 || !strings.HasSuffix(lines[0], " [app] survives bad target") {
		t.Fatalf("temp log = %q, want the mirrored line", lines)
	}
	if data, err := os.ReadFile(notADir); err != nil || string(data) != "x" {
		t.Fatalf("target file changed by logging: %q, %v", data, err)
	}
}

func TestAppendInstallerLogIgnoresInvalidTarget(t *testing.T) {
	diag := isolateDiagLog(t)

	// Empty target still reaches the temp copy.
	appendInstallerLog("", "empty target")

	// Target path is a regular file: MkdirAll fails and is ignored.
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	appendInstallerLog(file, "ignored")

	// installer.log itself is a directory: opening fails and is ignored.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, InstallerLogName), 0o755); err != nil {
		t.Fatal(err)
	}
	appendInstallerLog(dir, "ignored")

	if data, err := os.ReadFile(file); err != nil || string(data) != "x" {
		t.Fatalf("regular file changed by logging: %q, %v", data, err)
	}
	lines := readLines(t, diag)
	if len(lines) != 3 {
		t.Fatalf("temp log lines = %d (%q), want 3", len(lines), lines)
	}
	if !strings.HasSuffix(lines[0], " [app] empty target") || !strings.HasSuffix(lines[2], " [app] ignored") {
		t.Fatalf("temp log = %q", lines)
	}

	// Blocking the temp path too must never panic or fail the caller.
	blocked := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(appdir.EnvInstallerDiagLog, blocked)
	appendInstallerLog(t.TempDir(), "all logs blocked")
}

func TestInstallFailureBeforeElevationLogsResult(t *testing.T) {
	t.Run("first install logs to installer dir, not target", func(t *testing.T) {
		diag := isolateDiagLog(t)
		installerDir := filepath.Join(t.TempDir(), "Downloads")
		if err := os.MkdirAll(installerDir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "ProgramData", "SenBoost")
		t.Setenv("SENBOOST_INSTALL_TARGET", target)
		t.Setenv("SENBOOST_HELPER", filepath.Join(t.TempDir(), "missing-senboost-helper"))
		t.Setenv("SENBOOST_SETUP_NO_ELEVATE", "1")

		service := NewSetupService(Deps{Bus: events.New(), InstallerDir: installerDir})
		if _, err := service.Install(target, false); err == nil {
			t.Fatal("Install() with a missing helper binary returned nil error")
		}

		wants := []string{
			"[app] setup started: target=" + target,
			"[app] resolve: requested target=",
			"[app] mode: first install (no existing installation detected)",
			"[app] installer dir: " + installerDir,
			"[app] installer log: " + filepath.Join(installerDir, InstallerLogName),
			"[app] progress file: ",
			"[app] launching: ",
			"--installer-dir " + installerDir,
			"[app] elevation: skipped (SENBOOST_SETUP_NO_ELEVATE=1)",
			"[app] helper exec failed:",
			"[app] elapsed: ",
			"[app] result: error:",
		}
		for name, path := range map[string]string{
			"installer dir": filepath.Join(installerDir, InstallerLogName),
			"temp":          diag,
		} {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s installer.log not written by the GUI: %v", name, err)
			}
			content := string(data)
			for _, want := range wants {
				if !strings.Contains(content, want) {
					t.Fatalf("%s installer.log missing %q:\n%s", name, want, content)
				}
			}
			if !strings.Contains(content, "firstInstall=true") {
				t.Fatalf("%s installer.log missing firstInstall=true:\n%s", name, content)
			}
		}
		if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
			t.Fatalf("first install wrote installer.log into the fresh target: %v", err)
		}
	})

	t.Run("first install without installer dir logs to temp only", func(t *testing.T) {
		diag := isolateDiagLog(t)
		target := filepath.Join(t.TempDir(), "ProgramData", "SenBoost")
		t.Setenv("SENBOOST_INSTALL_TARGET", target)
		t.Setenv("SENBOOST_HELPER", filepath.Join(t.TempDir(), "missing-senboost-helper"))
		t.Setenv("SENBOOST_SETUP_NO_ELEVATE", "1")

		service := NewSetupService(Deps{Bus: events.New()})
		if _, err := service.Install(target, false); err == nil {
			t.Fatal("Install() with a missing helper binary returned nil error")
		}

		data, err := os.ReadFile(diag)
		if err != nil {
			t.Fatalf("temp installer.log not written by the GUI: %v", err)
		}
		content := string(data)
		for _, want := range []string{
			"[app] setup started: target=" + target,
			"[app] mode: first install",
			"[app] installer dir: none",
			"[app] installer log: temp diagnostic log only",
			"[app] progress file: ",
			"[app] launching: ",
			"[app] elevation: skipped (SENBOOST_SETUP_NO_ELEVATE=1)",
			"[app] elapsed: ",
			"[app] result: error:",
		} {
			if !strings.Contains(content, want) {
				t.Fatalf("temp installer.log missing %q:\n%s", want, content)
			}
		}
		if strings.Contains(content, "--installer-dir") {
			t.Fatalf("helper args contain --installer-dir without an installer dir:\n%s", content)
		}
		if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
			t.Fatalf("first install wrote installer.log into the fresh target: %v", err)
		}
	})

	t.Run("existing install logs to target", func(t *testing.T) {
		diag := isolateDiagLog(t)
		installerDir := filepath.Join(t.TempDir(), "Downloads")
		if err := os.MkdirAll(installerDir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "SenBoost")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "install.json"), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SENBOOST_INSTALL_TARGET", target)
		t.Setenv("SENBOOST_HELPER", filepath.Join(t.TempDir(), "missing-senboost-helper"))
		t.Setenv("SENBOOST_SETUP_NO_ELEVATE", "1")

		service := NewSetupService(Deps{Bus: events.New(), InstallerDir: installerDir})
		if _, err := service.Install(target, false); err == nil {
			t.Fatal("Install() with a missing helper binary returned nil error")
		}

		wants := []string{
			"[app] setup started: target=" + target,
			"firstInstall=false",
			"[app] mode: update/reinstall (existing installation at " + target + ")",
			"[app] installer log: " + filepath.Join(target, InstallerLogName),
			"[app] launching: ",
			"[app] elevation: skipped (SENBOOST_SETUP_NO_ELEVATE=1)",
			"[app] elapsed: ",
			"[app] result: error:",
		}
		for name, path := range map[string]string{
			"target": filepath.Join(target, InstallerLogName),
			"temp":   diag,
		} {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%s installer.log not written by the GUI: %v", name, err)
			}
			content := string(data)
			for _, want := range wants {
				if !strings.Contains(content, want) {
					t.Fatalf("%s installer.log missing %q:\n%s", name, want, content)
				}
			}
			if strings.Contains(content, "--installer-dir") {
				t.Fatalf("existing install passed --installer-dir to the helper:\n%s", content)
			}
		}
		if _, err := os.Stat(filepath.Join(installerDir, InstallerLogName)); !os.IsNotExist(err) {
			t.Fatalf("existing install wrote installer.log into the installer dir: %v", err)
		}
	})
}

func TestUninstallFailureBeforeElevationLogsResult(t *testing.T) {
	diag := isolateDiagLog(t)
	target := filepath.Join(t.TempDir(), "SenBoost")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "install.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTargetLog := filepath.Join(target, InstallerLogName)
	if err := os.WriteFile(oldTargetLog, []byte("old session\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SENBOOST_INSTALL_TARGET", target)
	t.Setenv("SENBOOST_HELPER", filepath.Join(t.TempDir(), "missing-senboost-helper"))
	t.Setenv("SENBOOST_SETUP_NO_ELEVATE", "1")

	service := NewSetupService(Deps{Bus: events.New()})
	if _, err := service.Uninstall(); err == nil {
		t.Fatal("Uninstall() with a missing helper binary returned nil error")
	}

	// Uninstall logs only to temp: the old target log is untouched.
	if data, err := os.ReadFile(oldTargetLog); err != nil || string(data) != "old session\n" {
		t.Fatalf("target installer.log changed by uninstall logging: %q, %v", data, err)
	}
	data, err := os.ReadFile(diag)
	if err != nil {
		t.Fatalf("temp installer.log not written by the GUI: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"[app] remove started: target=" + target,
		"[app] installer log: temp diagnostic log only",
		"[app] helper path: ",
		"[app] progress file: ",
		"[app] launching: ",
		"[app] elevation: skipped (SENBOOST_SETUP_NO_ELEVATE=1)",
		"[app] elapsed: ",
		"[app] result: error:",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("temp installer.log missing %q:\n%s", want, content)
		}
	}
}

func TestSetInstallerDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	service := NewSetupService(Deps{})
	service.SetInstallerDir(dir)
	want, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := service.currentInstallerDir(); got != want {
		t.Fatalf("currentInstallerDir() = %q, want %q", got, want)
	}
	service.SetInstallerDir("")
	if got := service.currentInstallerDir(); got != "" {
		t.Fatalf("currentInstallerDir() after clear = %q, want empty", got)
	}
}
