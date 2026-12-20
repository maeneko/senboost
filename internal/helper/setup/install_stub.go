package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ManifestName is the marker written into the install target.
const ManifestName = "install.json"

// Options controls Install/Remove.
type Options struct {
	// Target is the install directory. Empty means DefaultTarget().
	Target string
	// Source is the helper binary to copy. Empty means os.Executable().
	Source string
	// AppSource is the GUI binary to copy. Empty skips the GUI copy.
	AppSource string
	// AssetsDir is an optional directory copied to <target>/assets.
	AssetsDir string
	// Shortcuts creates shortcuts on Windows (Start Menu, and the desktop
	// when DesktopShortcut is set).
	Shortcuts       bool
	DesktopShortcut bool
	// Version is recorded in install.json.
	Version string
	// Progress receives setup:progress lines.
	Progress *Reporter
}

// Manifest describes an installed helper.
type Manifest struct {
	Version     string    `json:"version"`
	InstalledAt time.Time `json:"installedAt"`
	Platform    string    `json:"platform"`
	Target      string    `json:"target"`
	AppPath     string    `json:"appPath,omitempty"`
	HelperPath  string    `json:"helperPath"`
	ServicePath string    `json:"servicePath,omitempty"`
	ServiceLive bool      `json:"serviceLive"`
	Shortcuts   bool      `json:"shortcuts,omitempty"`
	// PayloadHandoff marks an install whose app understands the setup payload
	// directory passed through the single-instance handoff. Older 1.0.0 builds
	// lack it, so a same-version installer has to take them over as legacy.
	PayloadHandoff bool `json:"payloadHandoff,omitempty"`
}

// DefaultTarget returns the machine-wide install directory. Tests and
// unprivileged runs must pass an explicit Options.Target.
func DefaultTarget() string {
	switch runtime.GOOS {
	case "darwin":
		return "/Library/Application Support/SenBoost"
	case "windows":
		if programData := os.Getenv("ProgramData"); programData != "" {
			return filepath.Join(programData, "SenBoost")
		}
		return `C:\ProgramData\SenBoost`
	default:
		return "/opt/senboost"
	}
}

// Install copies the helper and writes the service stub + manifest. It is
// idempotent: rerunning overwrites the binary and refreshes the manifest.
func Install(opts Options) (Manifest, error) {
	target := opts.Target
	if target == "" {
		target = DefaultTarget()
	}
	source := opts.Source
	if source == "" {
		exe, err := os.Executable()
		if err != nil {
			return Manifest{}, fmt.Errorf("locate helper executable: %w", err)
		}
		source = exe
	}

	rep := opts.Progress
	rep.Step("prepare", 5, "проверка каталога установки")
	binDir := filepath.Join(target, "bin")
	for _, dir := range []string{target, binDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Manifest{}, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if err := checkWritable(target); err != nil {
		return Manifest{}, fmt.Errorf("target is not writable: %w", err)
	}
	if runtime.GOOS == "windows" {
		if err := unregisterService(target); err != nil {
			return Manifest{}, fmt.Errorf("stop helper service: %w", err)
		}
	}
	rep.Step("stop-processes", 8, "остановка winws, WinDivert и senboost-helper")
	if err := bypassProcessCleanup(); err != nil {
		return Manifest{}, fmt.Errorf("stop bypass processes: %w", err)
	}

	appName := "senboost"
	helperName := "senboost-helper"
	if runtime.GOOS == "windows" {
		appName += ".exe"
		helperName += ".exe"
	}
	appPath := ""
	if opts.AppSource != "" {
		appPath = filepath.Join(binDir, appName)
		rep.Step("copy-app", 25, "копирование SenBoost")
		if err := copyFileAtomic(opts.AppSource, appPath, 0o755); err != nil {
			return Manifest{}, fmt.Errorf("copy app: %w", err)
		}
	} else {
		rep.Step("copy-app", 25, "программа не указана — пропуск")
	}
	helperPath := filepath.Join(binDir, helperName)

	rep.Step("copy-helper", 40, "копирование senboost-helper")
	if err := copyFileAtomic(source, helperPath, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("copy helper: %w", err)
	}

	if opts.AssetsDir != "" {
		rep.Step("copy-assets", 55, "копирование ресурсов")
		if err := copyTree(opts.AssetsDir, filepath.Join(target, "assets")); err != nil {
			return Manifest{}, fmt.Errorf("copy assets: %w", err)
		}
	} else {
		rep.Step("copy-assets", 55, "ресурсы не указаны — пропуск")
	}

	// The engine is optional: macOS builds ship without one, Linux carries
	// zapret-rust, and Windows uses the winws2 payload.
	zapretLabel := "zapret2"
	var zapretSrc string
	if runtime.GOOS == "linux" {
		zapretLabel = "zapret-rust"
		zapretSrc = findZapretRustSource(opts.AssetsDir)
	} else {
		zapretSrc = findZapret2Source(opts.AssetsDir)
	}
	rep.Step("copy-zapret2", 65, "копирование движка "+zapretLabel)
	if zapretSrc == "" {
		rep.Step("copy-zapret2", 65, "движок "+zapretLabel+" не найден — пропуск")
	} else if err := copyTree(zapretSrc, filepath.Join(target, "zapret2")); err != nil {
		return Manifest{}, fmt.Errorf("copy zapret2: %w", err)
	} else if runtime.GOOS == "linux" {
		for _, rel := range []string{
			"zapret-rust",
			filepath.Join("cache", "bin2", "nfqws2"),
			filepath.Join("cache", "bin", "nfqws"),
		} {
			p := filepath.Join(target, "zapret2", rel)
			if info, statErr := os.Stat(p); statErr == nil && !info.IsDir() {
				if chmodErr := os.Chmod(p, info.Mode().Perm()|0o755); chmodErr != nil {
					return Manifest{}, fmt.Errorf("chmod %s: %w", rel, chmodErr)
				}
			}
		}
	} else if runtime.GOOS == "windows" {
		if err := ensureWindowsUserLists(filepath.Join(target, "zapret2")); err != nil {
			return Manifest{}, fmt.Errorf("prepare zapret2 lists: %w", err)
		}
	}

	rep.Step("service", 75, "регистрация заглушки службы")
	servicePath, live, err := writeServiceStub(target, helperPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("write service stub: %w", err)
	}

	shortcuts := false
	if opts.Shortcuts && runtime.GOOS == "windows" {
		if appPath == "" {
			return Manifest{}, errors.New("create shortcuts: app binary is not installed")
		}
		rep.Step("shortcuts", 80, "создание ярлыков")
		if err := createWindowsShortcuts(appPath, filepath.Dir(appPath), opts.DesktopShortcut); err != nil {
			return Manifest{}, fmt.Errorf("create shortcuts: %w", err)
		}
		shortcuts = true
	}

	manifest := Manifest{
		Version:        opts.Version,
		InstalledAt:    time.Now().UTC(),
		Platform:       runtime.GOOS,
		Target:         target,
		AppPath:        appPath,
		HelperPath:     helperPath,
		ServicePath:    servicePath,
		ServiceLive:    live,
		Shortcuts:      shortcuts,
		PayloadHandoff: true,
	}

	rep.Step("manifest", 92, "запись install.json")
	data, err := jsonMarshalIndent(manifest)
	if err != nil {
		return Manifest{}, err
	}
	if err := writeAtomic(filepath.Join(target, ManifestName), data, 0o644); err != nil {
		return Manifest{}, fmt.Errorf("write manifest: %w", err)
	}

	rep.Step("install", 100, "установка завершена")
	return manifest, nil
}

// Remove undoes Install. Missing artifacts are ignored; unrelated files in
// the target directory are left alone.
func Remove(opts Options) error {
	target := opts.Target
	if target == "" {
		target = DefaultTarget()
	}
	rep := opts.Progress
	rep.Step("prepare", 5, "проверка каталога установки")
	if err := unregisterService(target); err != nil {
		return err
	}
	rep.Step("stop-service", 12, "остановка службы")
	rep.Step("stop-processes", 14, "остановка winws, WinDivert и senboost-helper")
	if err := bypassProcessCleanup(); err != nil {
		return fmt.Errorf("stop bypass processes: %w", err)
	}

	var previous Manifest
	if data, err := os.ReadFile(filepath.Join(target, ManifestName)); err == nil {
		_ = json.Unmarshal(data, &previous)
	}

	// The installer copies the GUI, helper, assets, engine and service stub;
	// removal runs through the same artifacts and leaves shortcuts and the
	// manifest for the end — the setup screen in reverse.
	paths := []string{
		filepath.Join(target, "bin"),
		filepath.Join(target, "assets"),
		filepath.Join(target, "zapret2"),
		filepath.Join(target, "launchd"),
		filepath.Join(target, "systemd"),
		filepath.Join(target, "service"),
	}
	cleanupPending := false
	for i, p := range paths {
		rep.Step("remove-files", 20+i*9, "удаление "+filepath.Base(p))
		if err := os.RemoveAll(p); err != nil {
			// Windows locks running executables and loaded drivers: the GUI
			// and this helper live in bin, and WinDivert's driver may still be
			// unloading from zapret2. Let a hidden PowerShell script keep
			// retrying the managed paths once those processes exit.
			if runtime.GOOS == "windows" {
				if !cleanupPending {
					if schedErr := scheduleWindowsCleanup(target); schedErr != nil {
						return fmt.Errorf("remove %s: %w", p, err)
					}
					cleanupPending = true
				}
				continue
			}
			return fmt.Errorf("remove %s: %w", p, err)
		}
	}

	if runtime.GOOS == "windows" && previous.Shortcuts {
		rep.Step("remove-shortcuts", 76, "удаление ярлыков")
		if err := removeWindowsShortcuts(); err != nil {
			return fmt.Errorf("remove shortcuts: %w", err)
		}
	}
	if cleanupPending {
		rep.Step("remove-cleanup", 84, "очистка файлов после выхода из программы")
	}
	rep.Step("remove-manifest", 92, "удаление "+ManifestName)
	if err := os.RemoveAll(filepath.Join(target, ManifestName)); err != nil {
		return fmt.Errorf("remove %s: %w", ManifestName, err)
	}

	// Remove the target only when it is empty: never delete unrelated data.
	if !cleanupPending {
		if entries, err := os.ReadDir(target); err == nil && len(entries) == 0 {
			_ = os.Remove(target)
		}
	}
	rep.Step("remove", 100, "удаление завершено")
	return nil
}

// writeServiceStub writes a platform service definition into the target and
// optionally activates it when an explicit env flag is set. Activation is
// deliberately off by default: the skeleton must be testable without root.
func writeServiceStub(target, helperPath string) (path string, live bool, err error) {
	switch runtime.GOOS {
	case "darwin":
		dir := filepath.Join(target, "launchd")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, err
		}
		path = filepath.Join(dir, "com.senboost.helper.plist")
		content := launchDaemonPlist(helperPath)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", false, err
		}
		if os.Getenv("SENBOOST_ENABLE_LAUNCHD") == "1" {
			if err := activateDarwinService(path); err != nil {
				return path, false, err
			}
			return path, true, nil
		}
		return path, false, nil

	case "windows":
		dir := filepath.Join(target, "service")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, err
		}
		path = filepath.Join(dir, "install-service.cmd")
		content := fmt.Sprintf("@echo off\r\nsc create SenBoostHelper binPath= \"\\\"%s\\\" serve --engine=auto\" start= auto\r\nsc start SenBoostHelper\r\n", helperPath)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", false, err
		}
		if os.Getenv("SENBOOST_ENABLE_SERVICE") == "1" {
			cmd := exec.Command("cmd", "/C", path)
			hideConsole(cmd)
			if err := cmd.Run(); err != nil {
				return path, false, err
			}
			return path, true, nil
		}
		return path, false, nil

	default:
		dir := filepath.Join(target, "systemd")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, err
		}
		path = filepath.Join(dir, "senboost-helper.service")
		content := fmt.Sprintf(`[Unit]
Description=SenBoost privileged helper
After=network.target

[Service]
Type=simple
ExecStart=%s serve --engine=auto
Restart=on-failure
RestartSec=2

[Install]
WantedBy=multi-user.target
`, helperPath)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", false, err
		}
		if os.Getenv("SENBOOST_ENABLE_SYSTEMD") == "1" {
			dst := "/etc/systemd/system/senboost-helper.service"
			if err := copyFileAtomic(path, dst, 0o644); err != nil {
				return path, false, err
			}
			if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
				return path, false, err
			}
			if err := exec.Command("systemctl", "enable", "--now", "senboost-helper.service").Run(); err != nil {
				return path, false, err
			}
			return path, true, nil
		}
		return path, false, nil
	}
}

func unregisterService(target string) error {
	switch runtime.GOOS {
	case "darwin":
		if os.Getenv("SENBOOST_ENABLE_LAUNCHD") != "1" {
			return nil
		}
		_ = exec.Command("launchctl", "bootout", "system/com.senboost.helper").Run()
		return os.Remove("/Library/LaunchDaemons/com.senboost.helper.plist")
	case "windows":
		if os.Getenv("SENBOOST_ENABLE_SERVICE") != "1" {
			return nil
		}
		stop := exec.Command("sc", "stop", "SenBoostHelper")
		hideConsole(stop)
		_ = stop.Run()
		remove := exec.Command("sc", "delete", "SenBoostHelper")
		hideConsole(remove)
		_ = remove.Run()
		return nil
	default:
		if os.Getenv("SENBOOST_ENABLE_SYSTEMD") != "1" {
			return nil
		}
		_ = exec.Command("systemctl", "disable", "--now", "senboost-helper.service").Run()
		_ = os.Remove("/etc/systemd/system/senboost-helper.service")
		_ = exec.Command("systemctl", "daemon-reload").Run()
		return nil
	}
}

func activateDarwinService(plist string) error {
	const dst = "/Library/LaunchDaemons/com.senboost.helper.plist"
	if err := copyFileAtomic(plist, dst, 0o644); err != nil {
		return err
	}
	_ = exec.Command("launchctl", "bootout", "system/com.senboost.helper").Run()
	return exec.Command("launchctl", "bootstrap", "system", dst).Run()
}

func launchDaemonPlist(helperPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>com.senboost.helper</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>serve</string>
    <string>--engine=fake</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict>
</plist>
`, xmlEscape(helperPath))
}

func createWindowsShortcuts(appPath, workingDir string, desktop bool) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	var links []string
	if programData := os.Getenv("ProgramData"); programData != "" {
		links = append(links, filepath.Join(programData, "Microsoft", "Windows", "Start Menu", "Programs", "SenBoost.lnk"))
	}
	if desktop {
		if public := os.Getenv("PUBLIC"); public != "" {
			links = append(links, filepath.Join(public, "Desktop", "SenBoost.lnk"))
		}
	}
	if len(links) == 0 {
		return errors.New("no shortcut directories in environment")
	}

	tmp, err := os.CreateTemp("", "senboost-shortcuts-*.ps1")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	// Windows PowerShell 5.1 reads a script without a BOM as ANSI, which breaks
	// non-ASCII installation paths.
	if _, err := tmp.WriteString("\ufeff" + windowsShortcutScript(appPath, workingDir, links)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}

	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-File", name,
	)
	hideConsole(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("powershell: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func windowsShortcutScript(appPath, workingDir string, links []string) string {
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\r\n")
	b.WriteString("$shell = New-Object -ComObject WScript.Shell\r\n")
	for _, link := range links {
		fmt.Fprintf(&b, "$shortcut = $shell.CreateShortcut(%s)\r\n", psQuote(link))
		fmt.Fprintf(&b, "$shortcut.TargetPath = %s\r\n", psQuote(appPath))
		fmt.Fprintf(&b, "$shortcut.WorkingDirectory = %s\r\n", psQuote(workingDir))
		b.WriteString("$shortcut.Description = 'SenBoost'\r\n")
		b.WriteString("$shortcut.Save()\r\n")
	}
	return b.String()
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func removeWindowsShortcuts() error {
	if runtime.GOOS != "windows" {
		return nil
	}
	var links []string
	if programData := os.Getenv("ProgramData"); programData != "" {
		links = append(links, filepath.Join(programData, "Microsoft", "Windows", "Start Menu", "Programs", "SenBoost.lnk"))
	}
	if public := os.Getenv("PUBLIC"); public != "" {
		links = append(links, filepath.Join(public, "Desktop", "SenBoost.lnk"))
	}
	for _, link := range links {
		if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func scheduleWindowsCleanup(target string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	tmp, err := os.CreateTemp("", "senboost-cleanup-*.ps1")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.WriteString("\ufeff" + windowsCleanupScript(target)); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-ExecutionPolicy", "Bypass",
		"-File", name,
	)
	// Never start the retry loop with its working directory inside the target:
	// Windows refuses to delete a directory that any process still has as its
	// current directory, which would leave bin behind even after the GUI exits.
	cmd.Dir = os.TempDir()
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(name)
		return err
	}
	go func() {
		_ = cmd.Wait()
		_ = os.Remove(name)
	}()
	return nil
}

func windowsCleanupScript(target string) string {
	sep := `\`
	if strings.Contains(target, "/") && !strings.Contains(target, `\`) {
		sep = "/"
	}
	root := strings.TrimRight(target, `\/`) + sep
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'SilentlyContinue'\r\n")
	b.WriteString("Set-Location -LiteralPath $env:TEMP\r\n")
	fmt.Fprintf(&b, "$target = %s\r\n", psQuote(target))
	b.WriteString("$paths = @(\r\n")
	for _, name := range []string{"bin", "assets", "zapret2", "launchd", "systemd", "service"} {
		fmt.Fprintf(&b, "  %s\r\n", psQuote(root+name))
	}
	b.WriteString(")\r\n")
	b.WriteString("for ($i = 0; $i -lt 600; $i++) {\r\n")
	b.WriteString("  $left = 0\r\n")
	b.WriteString("  foreach ($p in $paths) {\r\n")
	b.WriteString("    if (Test-Path -LiteralPath $p) { Remove-Item -LiteralPath $p -Recurse -Force }\r\n")
	b.WriteString("    if (Test-Path -LiteralPath $p) { $left++ }\r\n")
	b.WriteString("  }\r\n")
	b.WriteString("  if ($left -eq 0) { break }\r\n")
	b.WriteString("  Start-Sleep -Milliseconds 500\r\n")
	b.WriteString("}\r\n")
	b.WriteString("if (Test-Path -LiteralPath $target) {\r\n")
	b.WriteString("  try { [System.IO.Directory]::Delete($target, $false) } catch {}\r\n")
	b.WriteString("}\r\n")
	b.WriteString("Remove-Item -LiteralPath $PSCommandPath -Force\r\n")
	return b.String()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

func checkWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".senboost-write-test-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// zapretUserLists are the optional user override lists referenced by every
// shipped strategy. winws2 refuses to start when any of them is missing, so
// setup creates them empty when absent and never overwrites existing edits.
var zapretUserLists = []string{
	"ipset-exclude-user.txt",
	"list-exclude-user.txt",
	"list-general-user.txt",
}

func ensureWindowsUserLists(zapretDir string) error {
	listsDir := filepath.Join(zapretDir, "lists")
	if err := os.MkdirAll(listsDir, 0o755); err != nil {
		return err
	}
	for _, name := range zapretUserLists {
		file, err := os.OpenFile(filepath.Join(listsDir, name), os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return nil
}

// findZapret2Source locates the zapret2 payload. Packaged builds keep it in
// the assets tree; a development checkout keeps it in resources/zapret2/win.
// It returns "" when no winws2.exe is available, which makes setup skip the
// engine instead of failing on platforms that do not ship it.
func findZapret2Source(assetsDir string) string {
	var candidates []string
	if assetsDir != "" {
		candidates = append(candidates,
			filepath.Join(assetsDir, "zapret2", "win"),
			filepath.Join(assetsDir, "zapret2"),
			assetsDir,
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "resources", "zapret2", "win"))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "resources", "zapret2", "win"),
			filepath.Join(dir, "..", "resources", "zapret2", "win"),
		)
	}
	for _, candidate := range candidates {
		info, err := os.Stat(filepath.Join(candidate, "bin", "winws2.exe"))
		if err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// findZapretRustSource locates the bundled Linux engine: the zapret-rust
// binary and its preloaded cache (nfqws2 + strategies).
func findZapretRustSource(assetsDir string) string {
	var candidates []string
	if assetsDir != "" {
		candidates = append(candidates,
			filepath.Join(assetsDir, "zapret2", "linux"),
			filepath.Join(assetsDir, "zapret2"),
			assetsDir,
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "resources", "zapret2", "linux"))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "resources", "zapret2", "linux"),
			filepath.Join(dir, "..", "resources", "zapret2", "linux"),
		)
	}
	for _, candidate := range candidates {
		bin, binErr := os.Stat(filepath.Join(candidate, "zapret-rust"))
		cache, cacheErr := os.Stat(filepath.Join(candidate, "cache"))
		if binErr == nil && !bin.IsDir() && cacheErr == nil && cache.IsDir() {
			return candidate
		}
	}
	return ""
}

func copyTree(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := dst
		if rel != "." {
			target = filepath.Join(dst, rel)
		}
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		perm := os.FileMode(0o644)
		if info, infoErr := entry.Info(); infoErr == nil {
			perm = info.Mode().Perm()
			if perm&0o111 != 0 {
				perm |= 0o111
			}
		}
		return copyFileAtomic(path, target, perm)
	})
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := replaceFile(name, dst); err != nil {
		cleanup()
		return err
	}
	return nil
}

func jsonMarshalIndent(v any) ([]byte, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
