package setup

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
)

// isolateDiagLog points the temp diagnostic log at a fresh temp file so a
// test can inspect it without touching the shared per-run log from TestMain.
func isolateDiagLog(t *testing.T) string {
	t.Helper()
	diag := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
	t.Setenv(appdir.EnvInstallerDiagLog, diag)
	return diag
}

func readLogLines(t *testing.T, path string) []string {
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

func lineEndingWith(lines []string, suffix string) (string, bool) {
	for _, line := range lines {
		if strings.HasSuffix(line, suffix) {
			return line, true
		}
	}
	return "", false
}

func TestOpenInstallerLogMissingTargetWithoutCreate(t *testing.T) {
	diag := isolateDiagLog(t)
	target := filepath.Join(t.TempDir(), "SenBoost")
	log, err := OpenInstallerLog(target, false)
	if err != nil || log == nil {
		t.Fatalf("OpenInstallerLog(missing, false) = (%v, %v), want the temp diagnostic log", log, err)
	}
	if log.Path() != "" {
		t.Fatalf("Path() = %q, want empty without a target log", log.Path())
	}
	if log.DiagPath() != diag {
		t.Fatalf("DiagPath() = %q, want %q", log.DiagPath(), diag)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("missing target was created just for logging: %v", statErr)
	}
	log.Info("diag only %d", 1)
	if err := log.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(statErr) {
		t.Fatalf("target installer.log was created for a missing target: %v", statErr)
	}
	if lines := readLogLines(t, diag); len(lines) != 1 || !strings.HasSuffix(lines[0], " diag only 1") {
		t.Fatalf("diag log = %q, want one mirrored line", lines)
	}
}

func TestOpenInstallerLogMissingTargetAndDiagUnavailable(t *testing.T) {
	// A directory where the diag log file should be makes opening it fail.
	diagDir := t.TempDir()
	blocked := filepath.Join(diagDir, appdir.InstallerDiagLogName)
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(appdir.EnvInstallerDiagLog, blocked)

	target := filepath.Join(t.TempDir(), "SenBoost")
	log, err := OpenInstallerLog(target, false)
	if err != nil || log != nil {
		t.Fatalf("OpenInstallerLog(missing, false) with no diag = (%v, %v), want (nil, nil)", log, err)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("missing target was created just for logging: %v", statErr)
	}

	// A nil log is safe to use everywhere.
	var nilLog *InstallerLog
	nilLog.Info("ignored %d", 1)
	nilLog.Logf("ignored")
	if err := nilLog.Close(); err != nil {
		t.Fatalf("nil Close() = %v, want nil", err)
	}
	if nilLog.Path() != "" || nilLog.DiagPath() != "" {
		t.Fatalf("nil Path()/DiagPath() = %q/%q, want empty", nilLog.Path(), nilLog.DiagPath())
	}
}

func TestOpenInstallerLogFallsBackToTempWhenTargetUnwritable(t *testing.T) {
	diag := isolateDiagLog(t)
	// The target path is a regular file, so creating the target directory and
	// its installer.log fails; the temp diagnostic log must still work.
	targetFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(targetFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	log, err := OpenInstallerLog(targetFile, true)
	if err != nil {
		t.Fatalf("OpenInstallerLog(unwritable target) error: %v, want the temp mirror", err)
	}
	if log == nil || log.Path() != "" || log.DiagPath() != diag {
		t.Fatalf("log = %+v, want temp-only log at %s", log, diag)
	}
	log.Info("still logged %d", 7)
	if err := log.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	lines := readLogLines(t, diag)
	if len(lines) < 2 {
		t.Fatalf("diag log too short: %q", lines)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "target installer.log unavailable") {
		t.Fatalf("diag log does not explain the missing target log:\n%s", joined)
	}
	if _, ok := lineEndingWith(lines, " still logged 7"); !ok {
		t.Fatalf("diag log missing the written line:\n%s", joined)
	}
	if data, err := os.ReadFile(targetFile); err != nil || string(data) != "x" {
		t.Fatalf("target file changed by logging: %q, %v", data, err)
	}
}

func TestOpenInstallerLogCreateTrueCreatesTargetAndAppends(t *testing.T) {
	diag := isolateDiagLog(t)
	target := filepath.Join(t.TempDir(), "nested", "SenBoost")
	log, err := OpenInstallerLog(target, true)
	if err != nil {
		t.Fatalf("OpenInstallerLog(create=true) error: %v", err)
	}
	logPath := filepath.Join(target, InstallerLogName)
	if log.Path() != logPath {
		t.Fatalf("Path() = %q, want %q", log.Path(), logPath)
	}
	if log.DiagPath() != diag {
		t.Fatalf("DiagPath() = %q, want %q", log.DiagPath(), diag)
	}
	log.Info("first %d", 1)
	if err := log.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// A second session on the same target appends instead of truncating.
	log2, err := OpenInstallerLog(target, true)
	if err != nil {
		t.Fatalf("second OpenInstallerLog error: %v", err)
	}
	log2.Logf("second")
	if err := log2.Close(); err != nil {
		t.Fatalf("second Close() error: %v", err)
	}

	// Every line is mirrored to the temp diagnostic log as well.
	diagLines := readLogLines(t, diag)
	if len(diagLines) != 2 {
		t.Fatalf("diag log lines = %d (%q), want 2", len(diagLines), diagLines)
	}
	if !strings.HasSuffix(diagLines[0], " first 1") || !strings.HasSuffix(diagLines[1], " second") {
		t.Fatalf("diag log = %q, want mirrored target lines", diagLines)
	}

	lines := readLogLines(t, logPath)
	if len(lines) != 2 {
		t.Fatalf("log lines = %d (%q), want 2", len(lines), lines)
	}
	for i, line := range lines {
		stamp, _, ok := strings.Cut(line, " ")
		if !ok {
			t.Fatalf("line %d %q has no timestamp", i, line)
		}
		if _, err := time.Parse(time.RFC3339, stamp); err != nil {
			t.Fatalf("line %d timestamp %q: %v", i, stamp, err)
		}
	}
	if !strings.HasSuffix(lines[0], " first 1") {
		t.Fatalf("line 0 = %q, want suffix %q", lines[0], " first 1")
	}
	if !strings.HasSuffix(lines[1], " second") {
		t.Fatalf("line 1 = %q, want suffix %q", lines[1], " second")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Fatalf("log mode = %o, want user-only (0600)", perm)
		}
	}
}

func TestReporterInstallerLogSession(t *testing.T) {
	diag := isolateDiagLog(t)
	target := t.TempDir()
	progressPath := filepath.Join(t.TempDir(), "progress.jsonl")
	rep, err := NewReporter(progressPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLog(target, "setup", false); err != nil {
		t.Fatalf("EnableInstallerLog() error: %v", err)
	}
	rep.Step("prepare", 5, "проверка каталога установки")
	rep.Step("copy-helper", 40, "копирование senboost-helper")
	rep.Finish(nil)
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	lines := readLogLines(t, filepath.Join(target, InstallerLogName))
	if len(lines) < 5 {
		t.Fatalf("log too short (%d lines):\n%s", len(lines), strings.Join(lines, "\n"))
	}
	header := lines[0]
	for _, want := range []string{
		"=====",
		"senboost-helper setup",
		contract.HelperVersion,
		runtime.GOOS + "/" + runtime.GOARCH,
		"target=" + target,
	} {
		if !strings.Contains(header, want) {
			t.Fatalf("session header %q missing %q", header, want)
		}
	}
	for _, want := range []string{
		" step 5% prepare: проверка каталога установки",
		" step 40% copy-helper: копирование senboost-helper",
		" done 100%: установка завершена",
	} {
		if line, ok := lineEndingWith(lines, want); !ok {
			t.Fatalf("installer.log missing line ending with %q:\n%s", want, strings.Join(lines, "\n"))
		} else if _, err := time.Parse(time.RFC3339, strings.SplitN(line, " ", 2)[0]); err != nil {
			t.Fatalf("line %q has no RFC3339 timestamp: %v", line, err)
		}
	}
	if _, ok := lineEndingWith(lines, " result: ok"); !ok {
		t.Fatalf("installer.log missing result line:\n%s", strings.Join(lines, "\n"))
	}

	// The JSONL progress file keeps working next to the log.
	progressData, err := os.ReadFile(progressPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(progressData), `"step":"prepare"`) {
		t.Fatalf("progress file lost the step line: %s", progressData)
	}

	// The temp diagnostic mirror carries the same session lines.
	diagContent := strings.Join(readLogLines(t, diag), "\n")
	for _, want := range []string{
		"senboost-helper setup",
		"step 5% prepare: проверка каталога установки",
		"done 100%: установка завершена",
		"result: ok",
	} {
		if !strings.Contains(diagContent, want) {
			t.Fatalf("diag log missing %q:\n%s", want, diagContent)
		}
	}
}

func TestReporterInstallerLogFinishWith(t *testing.T) {
	t.Run("success message", func(t *testing.T) {
		target := t.TempDir()
		rep, err := NewReporter("")
		if err != nil {
			t.Fatal(err)
		}
		if err := rep.EnableInstallerLog(target, "service-remove", false); err != nil {
			t.Fatal(err)
		}
		rep.Step("stop-service", 20, "остановка службы")
		rep.FinishWith(nil, "служба удалена")
		if err := rep.Close(); err != nil {
			t.Fatal(err)
		}
		lines := readLogLines(t, filepath.Join(target, InstallerLogName))
		if _, ok := lineEndingWith(lines, " done 100%: служба удалена"); !ok {
			t.Fatalf("missing task-specific done line:\n%s", strings.Join(lines, "\n"))
		}
		if _, ok := lineEndingWith(lines, " result: ok"); !ok {
			t.Fatalf("missing result ok line:\n%s", strings.Join(lines, "\n"))
		}
	})

	t.Run("error", func(t *testing.T) {
		target := t.TempDir()
		rep, err := NewReporter("")
		if err != nil {
			t.Fatal(err)
		}
		if err := rep.EnableInstallerLog(target, "service-enable", false); err != nil {
			t.Fatal(err)
		}
		rep.Step("prepare", 10, "проверка установки")
		rep.FinishWith(errors.New("Служба не установлена"), "служба включена")
		if err := rep.Close(); err != nil {
			t.Fatal(err)
		}
		lines := readLogLines(t, filepath.Join(target, InstallerLogName))
		if line, ok := lineEndingWith(lines, " error: Служба не установлена"); !ok {
			t.Fatalf("missing done error line:\n%s", strings.Join(lines, "\n"))
		} else if !strings.Contains(line, " done 100%: ") {
			t.Fatalf("done error line = %q", line)
		}
		if _, ok := lineEndingWith(lines, " result: error: Служба не установлена"); !ok {
			t.Fatalf("missing result error line:\n%s", strings.Join(lines, "\n"))
		}
		if _, ok := lineEndingWith(lines, " result: ok"); ok {
			t.Fatalf("failed session logged result: ok:\n%s", strings.Join(lines, "\n"))
		}
	})
}

func TestReporterInstallerLogAppendsAcrossSessions(t *testing.T) {
	target := t.TempDir()
	first, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := first.EnableInstallerLog(target, "setup", false); err != nil {
		t.Fatal(err)
	}
	first.Step("install", 100, "установка завершена")
	first.Finish(nil)
	_ = first.Close()

	second, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := second.EnableInstallerLog(target, "service-disable", false); err != nil {
		t.Fatal(err)
	}
	second.Step("stop-service", 25, "остановка службы")
	second.FinishWith(nil, "служба выключена")
	_ = second.Close()

	lines := readLogLines(t, filepath.Join(target, InstallerLogName))
	headers := []string{}
	for _, line := range lines {
		if strings.Contains(line, "===== senboost-helper ") {
			headers = append(headers, line)
		}
	}
	if len(headers) != 2 {
		t.Fatalf("session headers = %d (%q), want 2", len(headers), headers)
	}
	if !strings.Contains(headers[0], "senboost-helper setup ") || !strings.Contains(headers[1], "senboost-helper service-disable ") {
		t.Fatalf("session headers out of order: %q", headers)
	}
	content := strings.Join(lines, "\n")
	for _, want := range []string{
		"step 100% install: установка завершена",
		"result: ok",
		"step 25% stop-service: остановка службы",
		"done 100%: служба выключена",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("log missing %q:\n%s", want, content)
		}
	}
	// The first session ends before the second starts.
	if strings.Index(content, "senboost-helper setup ") > strings.Index(content, "senboost-helper service-disable ") {
		t.Fatalf("sessions are not appended in order:\n%s", content)
	}
}

func TestEnableInstallerLogFailureKeepsReporterWorking(t *testing.T) {
	t.Run("target log unavailable, temp mirror works", func(t *testing.T) {
		diag := isolateDiagLog(t)
		progressPath := filepath.Join(t.TempDir(), "progress.jsonl")
		rep, err := NewReporter(progressPath)
		if err != nil {
			t.Fatal(err)
		}
		// An existing directory at the target log path makes the target log
		// fail, but the temp diagnostic mirror still receives every line.
		target := t.TempDir()
		if err := os.MkdirAll(filepath.Join(target, InstallerLogName), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := rep.EnableInstallerLog(target, "setup", false); err != nil {
			t.Fatalf("EnableInstallerLog() error = %v, want the temp mirror to work", err)
		}
		rep.mu.Lock()
		log := rep.log
		rep.mu.Unlock()
		if log == nil || log.Path() != "" || log.DiagPath() != diag {
			t.Fatalf("log = %+v, want a temp-only log at %s", log, diag)
		}

		rep.Step("prepare", 5, "проверка каталога установки")
		rep.Logf("free-form line")
		rep.Finish(nil)
		if err := rep.Close(); err != nil {
			t.Fatalf("Close() error: %v", err)
		}
		content := strings.Join(readLogLines(t, diag), "\n")
		for _, want := range []string{
			"target installer.log unavailable",
			"senboost-helper setup",
			"step 5% prepare: проверка каталога установки",
			"free-form line",
			"result: ok",
		} {
			if !strings.Contains(content, want) {
				t.Fatalf("diag log missing %q:\n%s", want, content)
			}
		}
		data, err := os.ReadFile(progressPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"step":"prepare"`) || !strings.Contains(string(data), `"done":true`) {
			t.Fatalf("progress file incomplete: %s", data)
		}
	})

	t.Run("all logs unavailable", func(t *testing.T) {
		// Block the diagnostic log with a directory too.
		blocked := filepath.Join(t.TempDir(), appdir.InstallerDiagLogName)
		if err := os.MkdirAll(blocked, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv(appdir.EnvInstallerDiagLog, blocked)

		progressPath := filepath.Join(t.TempDir(), "progress.jsonl")
		rep, err := NewReporter(progressPath)
		if err != nil {
			t.Fatal(err)
		}
		target := t.TempDir()
		if err := os.MkdirAll(filepath.Join(target, InstallerLogName), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := rep.EnableInstallerLog(target, "setup", false); err == nil {
			t.Fatal("EnableInstallerLog() = nil although both logs are unavailable")
		}

		// The operation keeps reporting as if nothing happened.
		rep.Step("prepare", 5, "проверка каталога установки")
		rep.Logf("free-form line without a log")
		rep.Finish(nil)
		if err := rep.Close(); err != nil {
			t.Fatalf("Close() error: %v", err)
		}
		data, err := os.ReadFile(progressPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"step":"prepare"`) || !strings.Contains(string(data), `"done":true`) {
			t.Fatalf("progress file incomplete after log failure: %s", data)
		}
	})
}

func TestReporterInstallerLogWriteFailureWarnsOnceAndContinues(t *testing.T) {
	target := t.TempDir()
	progressPath := filepath.Join(t.TempDir(), "progress.jsonl")
	rep, err := NewReporter(progressPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLog(target, "setup", false); err != nil {
		t.Fatal(err)
	}
	// Break the log under the reporter: swap the backing file for an already
	// closed one so writes fail with os.ErrClosed.
	rep.mu.Lock()
	log := rep.log
	rep.mu.Unlock()
	closed, err := os.OpenFile(filepath.Join(target, "closed.tmp"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	log.mu.Lock()
	if err := log.file.Close(); err != nil {
		log.mu.Unlock()
		t.Fatal(err)
	}
	log.file = closed
	log.mu.Unlock()

	rep.Step("first", 10, "a")
	rep.Step("second", 20, "b")
	rep.Finish(nil)

	rep.mu.Lock()
	warned := rep.logWarned
	rep.mu.Unlock()
	if !warned {
		t.Fatal("write failure was not flagged for the one-time warning")
	}
	// Close may report the already-closed file; it must not panic.
	_ = rep.Close()
	data, err := os.ReadFile(progressPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"step":"second"`) || !strings.Contains(string(data), `"done":true`) {
		t.Fatalf("progress reporting broke after log write failure: %s", data)
	}
}

func TestRemoveDeletesTargetInstallerLog(t *testing.T) {
	t.Run("empty after remove: target folder gone", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "SenBoost")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, ManifestName), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, InstallerLogName), []byte("old session\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Remove(Options{Target: target}); err != nil {
			t.Fatalf("Remove() error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
			t.Fatalf("target installer.log survived Remove: %v", err)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("target folder survived Remove with only installer.log left: %v", err)
		}
	})

	t.Run("unrelated files stay, log goes", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "SenBoost")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, ManifestName), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, InstallerLogName), []byte("old session\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		keep := filepath.Join(target, "keep.txt")
		if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Remove(Options{Target: target}); err != nil {
			t.Fatalf("Remove() error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
			t.Fatalf("target installer.log survived Remove: %v", err)
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("unrelated file was removed: %v", err)
		}
	})
}

func TestEnableInstallerLogAtFirstInstallUsesInstallerDirNotTarget(t *testing.T) {
	diag := isolateDiagLog(t)
	installerDir := filepath.Join(t.TempDir(), "Downloads")
	if err := os.MkdirAll(installerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "ProgramData", "SenBoost")

	rep, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLogAt(installerDir, target, "setup", true); err != nil {
		t.Fatalf("EnableInstallerLogAt() error: %v", err)
	}
	rep.Step("copy-helper", 40, "копирование senboost-helper")
	rep.Finish(nil)
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	lines := readLogLines(t, filepath.Join(installerDir, InstallerLogName))
	if !strings.Contains(lines[0], "===== senboost-helper setup ") || !strings.Contains(lines[0], "target="+target) {
		t.Fatalf("installer-dir header = %q, want setup session for target %s", lines[0], target)
	}
	if _, ok := lineEndingWith(lines, " step 40% copy-helper: копирование senboost-helper"); !ok {
		t.Fatalf("installer-dir log missing step:\n%s", strings.Join(lines, "\n"))
	}
	if _, ok := lineEndingWith(lines, " result: ok"); !ok {
		t.Fatalf("installer-dir log missing result:\n%s", strings.Join(lines, "\n"))
	}

	// First install never writes installer.log into the fresh target.
	if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
		t.Fatalf("target installer.log exists on a first install: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("fresh target was created by logging: %v", err)
	}
	diagContent := strings.Join(readLogLines(t, diag), "\n")
	for _, want := range []string{"senboost-helper setup", "step 40% copy-helper", "result: ok"} {
		if !strings.Contains(diagContent, want) {
			t.Fatalf("temp diagnostic log missing %q:\n%s", want, diagContent)
		}
	}
}

func TestEnableInstallerLogAtTempOnlyForRemove(t *testing.T) {
	diag := isolateDiagLog(t)
	target := t.TempDir()
	oldLog := filepath.Join(target, InstallerLogName)
	if err := os.WriteFile(oldLog, []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLogAt("", target, "remove", false); err != nil {
		t.Fatalf("EnableInstallerLogAt(temp only) error: %v", err)
	}
	rep.Step("stop-service", 20, "остановка службы")
	rep.FinishWith(nil, "удаление завершено")
	if err := rep.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// The old target log is untouched: uninstall logs only to temp.
	if data, err := os.ReadFile(oldLog); err != nil || string(data) != "old line\n" {
		t.Fatalf("target installer.log changed by a temp-only session: %q, %v", data, err)
	}
	lines := readLogLines(t, diag)
	if !strings.Contains(lines[0], "===== senboost-helper remove ") || !strings.Contains(lines[0], "target="+target) {
		t.Fatalf("temp-only header = %q, want remove session for target %s", lines[0], target)
	}
	diagContent := strings.Join(lines, "\n")
	for _, want := range []string{
		"step 20% stop-service: остановка службы",
		"done 100%: удаление завершено",
		"result: ok",
	} {
		if !strings.Contains(diagContent, want) {
			t.Fatalf("temp diagnostic log missing %q:\n%s", want, diagContent)
		}
	}

	// A missing target is not created in temp-only mode either.
	missing := filepath.Join(t.TempDir(), "NoSuchTarget")
	rep2, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := rep2.EnableInstallerLogAt("", missing, "remove", false); err != nil {
		t.Fatalf("EnableInstallerLogAt(temp only, missing target) error: %v", err)
	}
	rep2.Step("remove", 100, "удаление завершено")
	_ = rep2.Close()
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing target was created by temp-only logging: %v", err)
	}
}

func TestFormatProgressLine(t *testing.T) {
	tests := []struct {
		name string
		in   contract.SetupProgress
		want string
	}{
		{
			name: "step with message",
			in:   contract.SetupProgress{Step: "prepare", Percent: 5, Message: "проверка каталога установки"},
			want: "step 5% prepare: проверка каталога установки",
		},
		{
			name: "step without message",
			in:   contract.SetupProgress{Step: "copy-helper", Percent: 40},
			want: "step 40% copy-helper",
		},
		{
			name: "step without step name",
			in:   contract.SetupProgress{Percent: 7, Message: "x"},
			want: "step 7%: x",
		},
		{
			name: "done success",
			in:   contract.SetupProgress{Step: "done", Percent: 100, Done: true, Message: "установка завершена"},
			want: "done 100%: установка завершена",
		},
		{
			name: "done error",
			in:   contract.SetupProgress{Step: "done", Percent: 100, Done: true, Message: "установка не завершена", Error: "boom"},
			want: "done 100%: установка не завершена error: boom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatProgressLine(tt.in); got != tt.want {
				t.Fatalf("formatProgressLine(%+v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
