package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/setup"
	"github.com/maeneko/senboost/internal/logging"
)

// TestMain keeps the temp diagnostic installer log out of the real temp
// directory unless a test overrides appdir.EnvInstallerDiagLog.
func TestMain(m *testing.M) {
	if os.Getenv(appdir.EnvInstallerDiagLog) == "" {
		diagDir, err := os.MkdirTemp("", "senboost-cmd-test-diag-*")
		if err == nil {
			_ = os.Setenv(appdir.EnvInstallerDiagLog, filepath.Join(diagDir, "diag.log"))
			code := m.Run()
			_ = os.RemoveAll(diagDir)
			os.Exit(code)
		}
	}
	os.Exit(m.Run())
}

func TestInstallerReporterWritesInstallerLogForCommand(t *testing.T) {
	diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	t.Setenv(appdir.EnvInstallerDiagLog, diag)
	target := t.TempDir()
	progress := filepath.Join(t.TempDir(), "progress.jsonl")
	rep, err := newInstallerReporter(progress, target, target, "service-remove", false)
	if err != nil {
		t.Fatalf("newInstallerReporter() error: %v", err)
	}
	rep.Step("stop-service", 20, "остановка службы")
	rep.FinishWith(nil, "служба удалена")
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(target, setup.InstallerLogName))
	if err != nil {
		t.Fatalf("installer.log was not written: %v", err)
	}
	content := string(data)
	wantHeader := "===== senboost-helper service-remove " + contract.HelperVersion + " (" + runtime.GOOS + "/" + runtime.GOARCH + ") target=" + target + " ====="
	for _, want := range []string{
		wantHeader,
		"step 20% stop-service: остановка службы",
		"done 100%: служба удалена",
		"result: ok",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("installer.log missing %q:\n%s", want, content)
		}
	}

	// Every line is mirrored to the temp diagnostic log too.
	diagData, err := os.ReadFile(diag)
	if err != nil {
		t.Fatalf("temp diagnostic log was not written: %v", err)
	}
	diagContent := string(diagData)
	for _, want := range []string{
		wantHeader,
		"step 20% stop-service: остановка службы",
		"done 100%: служба удалена",
		"result: ok",
	} {
		if !strings.Contains(diagContent, want) {
			t.Fatalf("temp diagnostic log missing %q:\n%s", want, diagContent)
		}
	}
}

func TestHelperLoggerWritesToTempDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(appdir.EnvLogDir, dir)
	t.Setenv(logging.EnvLevel, "info")
	logger, closeLog := openHelperLogger("serve")
	logger.Info("hello helper", "mode", "console")
	closeLog()

	data, err := os.ReadFile(filepath.Join(dir, "helper.log"))
	if err != nil {
		t.Fatalf("helper.log was not written: %v", err)
	}
	content := string(data)
	for _, want := range []string{"INFO  [helper] hello helper mode=console"} {
		if !strings.Contains(content, want) {
			t.Errorf("helper.log missing %q:\n%s", want, content)
		}
	}
}

func TestInstallerReporterSkipsLogWhenTargetMissing(t *testing.T) {
	diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	t.Setenv(appdir.EnvInstallerDiagLog, diag)
	missing := filepath.Join(t.TempDir(), "SenBoost")
	rep, err := newInstallerReporter("", missing, missing, "service-disable", false)
	if err != nil {
		t.Fatalf("newInstallerReporter() error: %v", err)
	}
	rep.Step("stop-service", 25, "остановка службы")
	rep.Finish(nil)
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if _, statErr := os.Stat(missing); !os.IsNotExist(statErr) {
		t.Fatalf("missing target was created by logging: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(missing, setup.InstallerLogName)); !os.IsNotExist(statErr) {
		t.Fatalf("installer.log was created in a missing target: %v", statErr)
	}
	// The temp diagnostic log still captured the session.
	diagData, err := os.ReadFile(diag)
	if err != nil {
		t.Fatalf("temp diagnostic log not written for a missing target: %v", err)
	}
	if content := string(diagData); !strings.Contains(content, "senboost-helper service-disable") || !strings.Contains(content, "result: ok") {
		t.Fatalf("temp diagnostic log incomplete:\n%s", content)
	}
}

func TestInstallerReporterLogFailureDoesNotFailCommand(t *testing.T) {
	t.Run("target log unavailable, temp mirror works", func(t *testing.T) {
		diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
		t.Setenv(appdir.EnvInstallerDiagLog, diag)
		target := t.TempDir()
		// An existing directory at the log path makes opening installer.log fail.
		if err := os.MkdirAll(filepath.Join(target, setup.InstallerLogName), 0o755); err != nil {
			t.Fatal(err)
		}
		progress := filepath.Join(t.TempDir(), "progress.jsonl")
		rep, err := newInstallerReporter(progress, target, target, "setup", false)
		if err != nil {
			t.Fatalf("newInstallerReporter() error = %v, want logger disabled instead of failure", err)
		}
		rep.Step("prepare", 5, "проверка каталога установки")
		rep.Finish(nil)
		if err := rep.Close(); err != nil {
			t.Fatalf("Close() error: %v", err)
		}
		data, err := os.ReadFile(progress)
		if err != nil {
			t.Fatalf("progress file missing: %v", err)
		}
		if !strings.Contains(string(data), `"step":"prepare"`) || !strings.Contains(string(data), `"done":true`) {
			t.Fatalf("progress reporting broke when the target log could not be opened: %s", data)
		}
		diagData, err := os.ReadFile(diag)
		if err != nil {
			t.Fatalf("temp diagnostic log missing: %v", err)
		}
		if content := string(diagData); !strings.Contains(content, "target installer.log unavailable") || !strings.Contains(content, "step 5% prepare") {
			t.Fatalf("temp diagnostic log incomplete:\n%s", content)
		}
	})

	t.Run("all logs unavailable", func(t *testing.T) {
		// Block the temp diagnostic log with a directory too.
		blocked := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
		if err := os.MkdirAll(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv(appdir.EnvInstallerDiagLog, blocked)
		target := t.TempDir()
		if err := os.MkdirAll(filepath.Join(target, setup.InstallerLogName), 0o755); err != nil {
			t.Fatal(err)
		}
		progress := filepath.Join(t.TempDir(), "progress.jsonl")
		rep, err := newInstallerReporter(progress, target, target, "setup", false)
		if err != nil {
			t.Fatalf("newInstallerReporter() error = %v, want logger disabled instead of failure", err)
		}
		rep.Step("prepare", 5, "проверка каталога установки")
		rep.Finish(nil)
		if err := rep.Close(); err != nil {
			t.Fatalf("Close() error: %v", err)
		}
		data, err := os.ReadFile(progress)
		if err != nil {
			t.Fatalf("progress file missing: %v", err)
		}
		if !strings.Contains(string(data), `"step":"prepare"`) || !strings.Contains(string(data), `"done":true`) {
			t.Fatalf("progress reporting broke when no log could be opened: %s", data)
		}
	})
}

func TestResolvedTargetDefaultsToPlatformTarget(t *testing.T) {
	if got := resolvedTarget(""); got != setup.DefaultTarget() {
		t.Fatalf("resolvedTarget(\"\") = %q, want %q", got, setup.DefaultTarget())
	}
	custom := filepath.Join(t.TempDir(), "SenBoost")
	if got := resolvedTarget(custom); got != custom {
		t.Fatalf("resolvedTarget(%q) = %q, want itself", custom, got)
	}
}

func TestSetupLogDirPolicy(t *testing.T) {
	installerDir := filepath.Join(t.TempDir(), "Downloads")
	if err := os.MkdirAll(installerDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// First install (no install.json in the target): the setup file's folder.
	fresh := filepath.Join(t.TempDir(), "ProgramData", "SenBoost")
	if got := setupLogDir(fresh, installerDir); got != installerDir {
		t.Fatalf("setupLogDir(first install) = %q, want installer dir %q", got, installerDir)
	}
	// No --installer-dir: current behavior, the target.
	if got := setupLogDir(fresh, ""); got != fresh {
		t.Fatalf("setupLogDir(no installer dir) = %q, want target %q", got, fresh)
	}

	// Existing installation (install.json present): the target wins.
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fresh, setup.ManifestName), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := setupLogDir(fresh, installerDir); got != fresh {
		t.Fatalf("setupLogDir(existing install) = %q, want target %q", got, fresh)
	}
}

func TestInstallerReporterSetupFirstInstallUsesInstallerDir(t *testing.T) {
	diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	t.Setenv(appdir.EnvInstallerDiagLog, diag)
	installerDir := filepath.Join(t.TempDir(), "Downloads")
	if err := os.MkdirAll(installerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "ProgramData", "SenBoost")

	rep, err := newInstallerReporter("", setupLogDir(target, installerDir), target, "setup", true)
	if err != nil {
		t.Fatalf("newInstallerReporter() error: %v", err)
	}
	rep.Step("copy-helper", 40, "копирование senboost-helper")
	rep.FinishWith(nil, "установка завершена")
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(installerDir, setup.InstallerLogName))
	if err != nil {
		t.Fatalf("installer-dir installer.log was not written: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"===== senboost-helper setup ",
		"target=" + target,
		"step 40% copy-helper: копирование senboost-helper",
		"result: ok",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("installer-dir installer.log missing %q:\n%s", want, content)
		}
	}
	if _, err := os.Stat(filepath.Join(target, setup.InstallerLogName)); !os.IsNotExist(err) {
		t.Fatalf("first install wrote installer.log into the target: %v", err)
	}
	diagData, err := os.ReadFile(diag)
	if err != nil {
		t.Fatalf("temp diagnostic log was not written: %v", err)
	}
	if content := string(diagData); !strings.Contains(content, "step 40% copy-helper") || !strings.Contains(content, "result: ok") {
		t.Fatalf("temp diagnostic log incomplete:\n%s", content)
	}
}

func TestInstallerReporterRemoveModeIsTempOnly(t *testing.T) {
	diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	t.Setenv(appdir.EnvInstallerDiagLog, diag)
	target := t.TempDir()
	oldLog := filepath.Join(target, setup.InstallerLogName)
	if err := os.WriteFile(oldLog, []byte("old session\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := newInstallerReporter("", "", target, "remove", false)
	if err != nil {
		t.Fatalf("newInstallerReporter() error: %v", err)
	}
	rep.Step("stop-service", 20, "остановка службы")
	rep.FinishWith(nil, "удаление завершено")
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	if data, err := os.ReadFile(oldLog); err != nil || string(data) != "old session\n" {
		t.Fatalf("target installer.log changed by temp-only remove logging: %q, %v", data, err)
	}
	diagData, err := os.ReadFile(diag)
	if err != nil {
		t.Fatalf("temp diagnostic log was not written: %v", err)
	}
	content := string(diagData)
	for _, want := range []string{
		"===== senboost-helper remove ",
		"target=" + target,
		"step 20% stop-service: остановка службы",
		"done 100%: удаление завершено",
		"result: ok",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("temp diagnostic log missing %q:\n%s", want, content)
		}
	}
}
