package setup

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
)

func TestInstallIsIdempotentAndRemovable(t *testing.T) {
	target := filepath.Join(t.TempDir(), "SenBoost")
	assets := filepath.Join(t.TempDir(), "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	assetFile := filepath.Join(assets, "lists.example.json")
	if err := os.WriteFile(assetFile, []byte(`{"id":"youtube"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	progressPath := filepath.Join(t.TempDir(), "progress.jsonl")
	reporter, err := NewReporter(progressPath)
	if err != nil {
		t.Fatal(err)
	}

	appSource := filepath.Join(t.TempDir(), "senboost")
	if err := os.WriteFile(appSource, []byte("gui-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	opts := Options{
		Target:    target,
		AppSource: appSource,
		AssetsDir: assets,
		Version:   "test",
		Progress:  reporter,
	}
	manifest, err := Install(opts)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Version != "test" || manifest.Target != target {
		t.Fatalf("manifest = %+v", manifest)
	}
	if !manifest.PayloadHandoff {
		t.Fatal("manifest missing payloadHandoff marker")
	}
	if manifest.AppPath == "" {
		t.Fatal("manifest missing appPath")
	}
	appBytes, err := os.ReadFile(manifest.AppPath)
	if err != nil {
		t.Fatalf("app not installed: %v", err)
	}
	if string(appBytes) != "gui-binary" {
		t.Fatalf("installed app = %q, want gui-binary", appBytes)
	}
	if _, err := os.Stat(manifest.HelperPath); err != nil {
		t.Fatalf("helper not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "assets", "lists.example.json")); err != nil {
		t.Fatalf("assets not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, ManifestName)); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}

	// Re-running must not fail and must keep a single valid manifest.
	if _, err := Install(opts); err != nil {
		t.Fatalf("second install: %v", err)
	}
	// Reinstalling from the already-installed GUI (same source and target)
	// must be a no-op instead of renaming over a running executable.
	if _, err := Install(Options{Target: target, AppSource: manifest.AppPath, Version: "test"}); err != nil {
		t.Fatalf("reinstall from installed app: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(target, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var reread Manifest
	if err := json.Unmarshal(data, &reread); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}

	reporter.Finish(nil)
	_ = reporter.Close()

	lines := readProgress(t, progressPath)
	if len(lines) == 0 {
		t.Fatal("no progress lines")
	}
	if !lines[len(lines)-1].Done {
		t.Fatalf("last progress line not done: %+v", lines[len(lines)-1])
	}

	if err := Remove(Options{Target: target}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "bin")); !os.IsNotExist(err) {
		t.Fatalf("bin survived remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, ManifestName)); !os.IsNotExist(err) {
		t.Fatalf("manifest survived remove: %v", err)
	}
}

func readProgress(t *testing.T, path string) []contract.SetupProgress {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var out []contract.SetupProgress
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var p contract.SetupProgress
		if err := json.Unmarshal(scanner.Bytes(), &p); err != nil {
			continue
		}
		out = append(out, p)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWindowsShortcutScriptQuotesPaths(t *testing.T) {
	script := windowsShortcutScript(
		`C:\Program Files\Sen's Boost\bin\senboost.exe`,
		`C:\Program Files\Sen's Boost\bin`,
		[]string{`C:\ProgramData\Microsoft\Windows\Start Menu\Programs\SenBoost.lnk`},
	)
	for _, want := range []string{
		`$ErrorActionPreference = 'Stop'`,
		`$shell.CreateShortcut('C:\ProgramData\Microsoft\Windows\Start Menu\Programs\SenBoost.lnk')`,
		`$shortcut.TargetPath = 'C:\Program Files\Sen''s Boost\bin\senboost.exe'`,
		`$shortcut.WorkingDirectory = 'C:\Program Files\Sen''s Boost\bin'`,
		`$shortcut.Save()`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}

func TestWindowsCleanupScriptRetriesLockedBin(t *testing.T) {
	script := windowsCleanupScript(`C:\Program Files\Sen's Boost\SenBoost`)
	for _, want := range []string{
		`$ErrorActionPreference = 'SilentlyContinue'`,
		`Set-Location -LiteralPath $env:TEMP`,
		`$target = 'C:\Program Files\Sen''s Boost\SenBoost'`,
		`'C:\Program Files\Sen''s Boost\SenBoost\bin'`,
		`'C:\Program Files\Sen''s Boost\SenBoost\assets'`,
		`'C:\Program Files\Sen''s Boost\SenBoost\zapret2'`,
		`'C:\Program Files\Sen''s Boost\SenBoost\service'`,
		`$i -lt 600`,
		`Remove-Item -LiteralPath $p -Recurse -Force`,
		`Start-Sleep -Milliseconds 500`,
		`[System.IO.Directory]::Delete($target, $false)`,
		`Remove-Item -LiteralPath $PSCommandPath -Force`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("cleanup script missing %q:\n%s", want, script)
		}
	}
}

func TestCopyTreePreservesExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix file modes")
	}
	src := filepath.Join(t.TempDir(), "src")
	dst := filepath.Join(t.TempDir(), "dst")
	if err := os.MkdirAll(filepath.Join(src, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "engine"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "cache", "list.txt"), []byte("list"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	engine, err := os.Stat(filepath.Join(dst, "engine"))
	if err != nil {
		t.Fatal(err)
	}
	if engine.Mode().Perm()&0o111 == 0 {
		t.Fatalf("engine mode = %v, want executable", engine.Mode().Perm())
	}
	list, err := os.Stat(filepath.Join(dst, "cache", "list.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if list.Mode().Perm()&0o111 != 0 {
		t.Fatalf("list mode = %v, want non-executable", list.Mode().Perm())
	}
}

func TestLinuxInstallCopiesZapretRustAndRemovesIt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux install layout")
	}
	target := filepath.Join(t.TempDir(), "SenBoost")
	assets := filepath.Join(t.TempDir(), "assets")
	linuxDir := filepath.Join(assets, "zapret2", "linux")
	for _, dir := range []string{
		linuxDir,
		filepath.Join(linuxDir, "cache", "bin2"),
		filepath.Join(linuxDir, "cache", "zapret-discord-youtube-linux"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(linuxDir, "zapret-rust"), []byte("rust-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linuxDir, "cache", "bin2", "nfqws2"), []byte("nfqws2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linuxDir, "cache", "zapret-discord-youtube-linux", "general.bat"), []byte("strategy"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(Options{Target: target, AssetsDir: assets, Version: "test"}); err != nil {
		t.Fatal(err)
	}
	engineDir := filepath.Join(target, "zapret2")
	for _, name := range []string{
		"zapret-rust",
		filepath.Join("cache", "bin2", "nfqws2"),
		filepath.Join("cache", "zapret-discord-youtube-linux", "general.bat"),
	} {
		info, err := os.Stat(filepath.Join(engineDir, name))
		if err != nil {
			t.Fatalf("%s not installed: %v", name, err)
		}
		if name != filepath.Join("cache", "zapret-discord-youtube-linux", "general.bat") && info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("%s mode = %v, want executable", name, info.Mode().Perm())
		}
	}

	if err := Remove(Options{Target: target}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(engineDir); !os.IsNotExist(err) {
		t.Fatalf("zapret-rust assets survived remove: %v", err)
	}
}

func TestInstallCopiesZapret2AndRemovesIt(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("Windows zapret2 payload is installed by the Windows setup path")
	}
	target := filepath.Join(t.TempDir(), "SenBoost")
	assets := filepath.Join(t.TempDir(), "assets")
	win := filepath.Join(assets, "zapret2", "win")
	if err := os.MkdirAll(filepath.Join(win, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(win, "lists"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(win, "bin", "winws2.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(win, "lists", "ipset-all.txt"), []byte("1.1.1.0/24\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(Options{Target: target, AssetsDir: assets, Version: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "zapret2", "bin", "winws2.exe")); err != nil {
		t.Fatalf("zapret2 engine not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "zapret2", "lists", "ipset-all.txt")); err != nil {
		t.Fatalf("zapret2 lists not installed: %v", err)
	}

	if err := Remove(Options{Target: target}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "zapret2")); !os.IsNotExist(err) {
		t.Fatalf("zapret2 survived remove: %v", err)
	}
}

func TestEnsureWindowsUserListsCreatesMissingAndKeepsEdits(t *testing.T) {
	zapretDir := filepath.Join(t.TempDir(), "zapret2")
	if err := ensureWindowsUserLists(zapretDir); err != nil {
		t.Fatalf("ensureWindowsUserLists() error: %v", err)
	}
	for _, name := range zapretUserLists {
		info, err := os.Stat(filepath.Join(zapretDir, "lists", name))
		if err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
		if info.Size() != 0 {
			t.Fatalf("%s size = %d, want empty placeholder", name, info.Size())
		}
	}

	edited := filepath.Join(zapretDir, "lists", "list-general-user.txt")
	if err := os.WriteFile(edited, []byte("example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureWindowsUserLists(zapretDir); err != nil {
		t.Fatalf("second ensureWindowsUserLists() error: %v", err)
	}
	data, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "example.com\n" {
		t.Fatalf("existing user list overwritten: %q", data)
	}
}
