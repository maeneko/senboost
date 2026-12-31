package logging

import (
	"bytes"
	"errors"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
)

func openTestLogger(t *testing.T, opts Options) (*Logger, string) {
	t.Helper()
	if opts.Dir == "" {
		opts.Dir = t.TempDir()
	}
	if opts.FileName == "" {
		opts.FileName = "app"
	}
	if opts.Warn == nil {
		opts.Warn = &bytes.Buffer{}
	}
	l, err := Open(opts)
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l, l.Path()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func TestOpenWritesFormattedLine(t *testing.T) {
	t.Setenv(EnvLevel, "debug")
	l, path := openTestLogger(t, Options{Component: "app"})

	l.Info("hello world", "count", 2, "err", errors.New("boom bad"))
	l.Component("ui").Warn("careful now", "path", "a b", "ok", true)

	content := readFile(t, path)
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), content)
	}
	ts := `\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3}`
	first := regexp.MustCompile(`^` + ts + ` INFO  \[app\] hello world count=2 err="boom bad"$`)
	if !first.MatchString(lines[0]) {
		t.Errorf("first line = %q, want format %q", lines[0], first.String())
	}
	second := regexp.MustCompile(`^` + ts + ` WARN  \[ui\] careful now path="a b" ok=true$`)
	if !second.MatchString(lines[1]) {
		t.Errorf("second line = %q, want format %q", lines[1], second.String())
	}
}

func TestLineStaysSingleLine(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	l, path := openTestLogger(t, Options{})

	l.Error("first\nsecond", "details", "line1\nline2")

	content := strings.TrimRight(readFile(t, path), "\n")
	if strings.Contains(content, "\n") {
		t.Fatalf("record spans multiple lines:\n%s", content)
	}
	for _, want := range []string{`first\nsecond`, `details="line1\nline2"`} {
		if !strings.Contains(content, want) {
			t.Errorf("line missing %q: %s", want, content)
		}
	}
}

func TestFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("posix permissions")
	}
	dir := filepath.Join(t.TempDir(), "logs")
	l, path := openTestLogger(t, Options{Dir: dir, FileName: "app"})
	l.Info("hello")
	_ = l.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("file perm = %o, want 600", perm)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("dir perm = %o, want 700", perm)
	}
}

func TestLevelsAndEnvOverride(t *testing.T) {
	cases := []struct {
		name      string
		env       string
		option    string
		wantDebug bool
		wantInfo  bool
		wantWarn  bool
		wantError bool
	}{
		{name: "default info", wantInfo: true, wantWarn: true, wantError: true},
		{name: "env debug wins over option error", env: "debug", option: "error", wantDebug: true, wantInfo: true, wantWarn: true, wantError: true},
		{name: "env error", env: "error", option: "debug", wantError: true},
		{name: "option debug", option: "debug", wantDebug: true, wantInfo: true, wantWarn: true, wantError: true},
		{name: "option warn", option: "warn", wantWarn: true, wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvLevel, tc.env)
			l, path := openTestLogger(t, Options{Level: tc.option})
			l.Debug("debug-line")
			l.Info("info-line")
			l.Warn("warn-line")
			l.Error("error-line")
			_ = l.Close()
			content := readFile(t, path)
			for line, want := range map[string]bool{
				"debug-line": tc.wantDebug,
				"info-line":  tc.wantInfo,
				"warn-line":  tc.wantWarn,
				"error-line": tc.wantError,
			} {
				if got := strings.Contains(content, line); got != want {
					t.Errorf("%s present = %v, want %v (content:\n%s)", line, got, want, content)
				}
			}
		})
	}
}

func TestParseLevel(t *testing.T) {
	for in, want := range map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"DEBUG":   slog.LevelDebug,
		"info":    slog.LevelInfo,
		"":        slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
		"verbose": slog.LevelInfo,
	} {
		if got := ParseLevel(in); got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestRotationKeepsThreeFiles(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	l, path := openTestLogger(t, Options{MaxBytes: 200, MaxFiles: 3})
	for i := 1; i <= 8; i++ {
		l.Info("line-0" + string(rune('0'+i)) + "-" + strings.Repeat("x", 50))
	}
	_ = l.Close()

	dir := filepath.Dir(path)
	base := strings.TrimSuffix(path, ".log")
	for _, name := range []string{"app.log", "app.log.1", "app.log.2"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected rotated file %s: %v", name, err)
		}
	}
	if _, err := os.Stat(base + ".log.3"); !os.IsNotExist(err) {
		t.Fatalf("unexpected 4th log file: %v", err)
	}

	active := readFile(t, path)
	first := readFile(t, path+".1")
	second := readFile(t, path+".2")
	if !strings.Contains(active, "line-08") || strings.Contains(active, "line-07") == false {
		t.Errorf("active log should hold the newest two lines:\n%s", active)
	}
	if !strings.Contains(first, "line-06") || !strings.Contains(first, "line-05") {
		t.Errorf("app.log.1 should hold lines 5-6:\n%s", first)
	}
	if !strings.Contains(second, "line-04") || !strings.Contains(second, "line-03") {
		t.Errorf("app.log.2 should hold lines 3-4:\n%s", second)
	}
	all := active + first + second
	if strings.Contains(all, "line-01") || strings.Contains(all, "line-02") {
		t.Errorf("oldest lines must be dropped:\n%s", all)
	}
}

func TestWriteFailureWarnsOnceAndNeverPanics(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	var warn bytes.Buffer
	var mirror bytes.Buffer
	l, _ := openTestLogger(t, Options{Warn: &warn, Mirror: &mirror})

	// Break the file handle behind the sink's back: writes now fail.
	l.sink.mu.Lock()
	file := l.sink.file
	l.sink.mu.Unlock()
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	l.Info("first lost line")
	l.Info("second lost line")

	if got := strings.Count(warn.String(), "log write"); got != 1 {
		t.Errorf("write warnings = %d, want 1 (warn: %q)", got, warn.String())
	}
	if got := strings.Count(mirror.String(), "lost line"); got != 2 {
		t.Errorf("mirror lines = %d, want 2 (mirror: %q)", got, mirror.String())
	}
}

func TestOpenFailureFallsBackToMirror(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var warn bytes.Buffer
	var mirror bytes.Buffer
	l, err := Open(Options{
		Dir:       filepath.Join(blocker, "logs"),
		FileName:  "app",
		Component: "app",
		Mirror:    &mirror,
		Warn:      &warn,
	})
	if err == nil {
		t.Fatal("Open() error = nil, want failure for unwritable dir")
	}
	if l == nil || l.Logger == nil {
		t.Fatal("Open() returned nil logger; it must always be usable")
	}
	if got := strings.Count(warn.String(), "log open"); got != 1 {
		t.Errorf("open warnings = %d, want 1 (warn: %q)", got, warn.String())
	}
	l.Warn("fallback line", "n", 1)
	if !strings.Contains(mirror.String(), "WARN  [app] fallback line n=1") {
		t.Errorf("mirror missing fallback record: %q", mirror.String())
	}
	_ = l.Close()
}

func TestRecoverLogsPanicAndStack(t *testing.T) {
	t.Setenv(EnvLevel, "debug")
	l, path := openTestLogger(t, Options{Component: "app"})

	func() {
		defer Recover("app", l.Logger)
		panic("boom-recover")
	}()

	content := readFile(t, path)
	if !strings.Contains(content, "ERROR [app] PANIC boom-recover") {
		t.Errorf("recovered panic not logged:\n%s", content)
	}
	if !strings.Contains(content, "stack=") || !strings.Contains(content, "goroutine") {
		t.Errorf("stack trace missing:\n%s", content)
	}
	if strings.Count(content, "\n") != 1 {
		t.Errorf("panic record should stay on one line:\n%s", content)
	}
}

func TestGoLogsPanicInGoroutine(t *testing.T) {
	t.Setenv(EnvLevel, "debug")
	l, path := openTestLogger(t, Options{Component: "helperclient"})

	done := make(chan struct{})
	Go(l.Logger, "readLoop", func() {
		defer close(done)
		panic("boom-go")
	})
	<-done

	deadline := time.Now().Add(2 * time.Second)
	for {
		content := readFile(t, path)
		if strings.Contains(content, "PANIC in readLoop: boom-go") &&
			strings.Contains(content, "ERROR [helperclient]") &&
			strings.Contains(content, "goroutine=readLoop") &&
			strings.Contains(content, "stack=") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutine panic not logged properly:\n%s", content)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRecoverFatalRepanicsAfterLogging(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	l, path := openTestLogger(t, Options{Component: "app"})

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		defer RecoverFatal("app", l.Logger)
		panic("boom-fatal")
	}()
	if recovered != "boom-fatal" {
		t.Fatalf("recovered = %v, want boom-fatal", recovered)
	}
	if content := readFile(t, path); !strings.Contains(content, "ERROR [app] PANIC boom-fatal") {
		t.Errorf("fatal panic not logged:\n%s", content)
	}
}

func TestInstallStdLog(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	l, path := openTestLogger(t, Options{Component: "app"})

	oldWriter := log.Writer()
	oldFlags := log.Flags()
	t.Cleanup(func() {
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
	})
	InstallStdLog(l.Logger)
	log.Printf("std hello %d", 7)
	_ = l.Close()

	content := readFile(t, path)
	if !strings.Contains(content, "INFO  [app] std hello 7") {
		t.Errorf("std log line missing:\n%s", content)
	}
}

func TestSessionHeader(t *testing.T) {
	t.Setenv(EnvLevel, "info")
	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv(appdir.EnvStateDir, stateDir)
	l, path := openTestLogger(t, Options{Component: "app"})

	SessionHeader(l.Logger, "9.9.9", "setup", "args", "--setup", "extra", "abc")
	_ = l.Close()

	content := readFile(t, path)
	for _, want := range []string{
		"INFO  [app] session header",
		"version=9.9.9",
		"platform=" + runtime.GOOS + "/" + runtime.GOARCH,
		"pid=",
		"mode=setup",
		"stateDir=" + stateDir,
		"args=--setup",
		"extra=abc",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("session header missing %q:\n%s", want, content)
		}
	}
}

func TestDiscardDropsRecords(t *testing.T) {
	if Discard() == nil {
		t.Fatal("Discard() = nil")
	}
	if OrDiscard(nil) == nil {
		t.Fatal("OrDiscard(nil) = nil")
	}
	Discard().Error("dropped")
}
