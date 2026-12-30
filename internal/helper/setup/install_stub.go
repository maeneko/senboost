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

	"github.com/maeneko/senboost/internal/appdir"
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
	started := time.Now()
	rep := opts.Progress
	log := reporterLog(rep)
	log("install start: %s", hostSummary())

	target := opts.Target
	if target == "" {
		target = DefaultTarget()
	}
	source := opts.Source
	if source == "" {
		exe, err := os.Executable()
		if err != nil {
			log("install: locate helper executable failed: %v", err)
			return Manifest{}, fmt.Errorf("locate helper executable: %w", err)
		}
		source = exe
	}
	fail := func(err error) (Manifest, error) {
		log("install failed: %v", err)
		return Manifest{}, err
	}

	prevManifest, manifestErr := readManifest(target)
	log("install target: %s exists=%v", target, dirExists(target))
	log("%s", manifestSummary(prevManifest, manifestErr))
	log("sources: helper=%s app=%s assets=%s", source, orNone(opts.AppSource), orNone(opts.AssetsDir))

	rep.Step("prepare", 5, "проверка каталога установки")
	binDir := filepath.Join(target, "bin")
	for _, dir := range []string{target, binDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fail(fmt.Errorf("create %s: %w", dir, err))
		}
		log("mkdir: %s ok", dir)
	}
	if err := checkWritable(target); err != nil {
		return fail(fmt.Errorf("target is not writable: %w", err))
	}
	log("writable check: %s ok", target)
	if runtime.GOOS == "windows" {
		if err := unregisterService(target, log); err != nil {
			return fail(fmt.Errorf("stop helper service: %w", err))
		}
	}
	rep.Step("stop-processes", 8, "остановка winws, WinDivert и senboost-helper")
	if err := bypassProcessCleanup(log); err != nil {
		return fail(fmt.Errorf("stop bypass processes: %w", err))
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
		written, copyErr := copyFileAtomicCount(opts.AppSource, appPath, 0o755)
		if copyErr != nil {
			log("copy app: %s -> %s failed after bytes=%d: %v", opts.AppSource, appPath, written, copyErr)
			return fail(fmt.Errorf("copy app: %w", copyErr))
		}
		log("copy app: %s -> %s bytes=%d", opts.AppSource, appPath, written)
		logFileDigest(log, "app binary", appPath)
	} else {
		rep.Step("copy-app", 25, "программа не указана — пропуск")
		log("copy app: skipped (no app source)")
	}
	helperPath := filepath.Join(binDir, helperName)

	rep.Step("copy-helper", 40, "копирование senboost-helper")
	written, copyErr := copyFileAtomicCount(source, helperPath, 0o755)
	if copyErr != nil {
		log("copy helper: %s -> %s failed after bytes=%d: %v", source, helperPath, written, copyErr)
		return fail(fmt.Errorf("copy helper: %w", copyErr))
	}
	log("copy helper: %s -> %s bytes=%d", source, helperPath, written)
	logFileDigest(log, "helper binary", helperPath)

	if opts.AssetsDir != "" {
		rep.Step("copy-assets", 55, "копирование ресурсов")
		assetsDst := filepath.Join(target, "assets")
		files, bytes, copyErr := copyTreeStats(opts.AssetsDir, assetsDst)
		if copyErr != nil {
			log("copy assets: %s -> %s failed after files=%d bytes=%d: %v", opts.AssetsDir, assetsDst, files, bytes, copyErr)
			return fail(fmt.Errorf("copy assets: %w", copyErr))
		}
		log("copy assets: %s -> %s files=%d bytes=%d", opts.AssetsDir, assetsDst, files, bytes)
	} else {
		rep.Step("copy-assets", 55, "ресурсы не указаны — пропуск")
		log("copy assets: skipped (no assets dir)")
	}

	// The engine is optional: macOS builds ship without one, Linux carries
	// the nfqws payload (bol-van/zapret + nftables), and Windows uses the
	// winws2 payload.
	zapretLabel := "zapret2"
	var zapretSrc string
	if runtime.GOOS == "linux" {
		zapretLabel = "nfqws"
		zapretSrc = findLinuxEngineSource(opts.AssetsDir)
	} else {
		zapretSrc = findZapret2Source(opts.AssetsDir)
	}
	rep.Step("copy-zapret2", 65, "копирование движка "+zapretLabel)
	if zapretSrc == "" {
		rep.Step("copy-zapret2", 65, "движок "+zapretLabel+" не найден — пропуск")
		log("copy %s: source not found (assets=%s) — skipped", zapretLabel, orNone(opts.AssetsDir))
	} else {
		zapretDst := filepath.Join(target, "zapret2")
		files, bytes, treeErr := copyTreeStats(zapretSrc, zapretDst)
		if treeErr != nil {
			log("copy %s: %s -> %s failed after files=%d bytes=%d: %v", zapretLabel, zapretSrc, zapretDst, files, bytes, treeErr)
			return fail(fmt.Errorf("copy zapret2: %w", treeErr))
		}
		log("copy %s: %s -> %s files=%d bytes=%d", zapretLabel, zapretSrc, zapretDst, files, bytes)
		if runtime.GOOS == "linux" {
			// nfqws is executed by the helper; make sure it stays executable
			// even if the assets were unpacked without the bit.
			nfqwsPath := filepath.Join(target, "zapret2", "nfqws")
			if info, statErr := os.Stat(nfqwsPath); statErr == nil && !info.IsDir() {
				if chmodErr := os.Chmod(nfqwsPath, info.Mode().Perm()|0o755); chmodErr != nil {
					return fail(fmt.Errorf("chmod nfqws: %w", chmodErr))
				}
				log("chmod +x: %s ok", nfqwsPath)
			}
		} else if runtime.GOOS == "windows" {
			listsDir := filepath.Join(target, "zapret2", "lists")
			if err := ensureWindowsUserLists(filepath.Join(target, "zapret2")); err != nil {
				return fail(fmt.Errorf("prepare zapret2 lists: %w", err))
			}
			log("zapret2 user lists ensured: %s (%d files)", listsDir, len(zapretUserLists))
		}
	}

	// Desktop entry and icons for Linux launchers (GTK4 takes the app icon
	// from the .desktop file). Best-effort on Linux; no-op elsewhere.
	if runtime.GOOS == "linux" {
		installDesktopIntegration(target, opts.AssetsDir, log)
	}

	rep.Step("service", 75, "регистрация службы")
	servicePath, live, err := writeServiceStub(target, helperPath, log)
	if err != nil {
		return fail(fmt.Errorf("register service: %w", err))
	}

	shortcuts := false
	if opts.Shortcuts && runtime.GOOS == "windows" {
		if appPath == "" {
			return fail(errors.New("create shortcuts: app binary is not installed"))
		}
		rep.Step("shortcuts", 80, "создание ярлыков")
		links := windowsShortcutLinks(opts.DesktopShortcut)
		log("shortcuts: creating %d link(s): %s", len(links), joinLimited(links, 5))
		if err := createWindowsShortcuts(appPath, filepath.Dir(appPath), opts.DesktopShortcut); err != nil {
			log("shortcuts: create failed: %v", err)
			return fail(fmt.Errorf("create shortcuts: %w", err))
		}
		log("shortcuts: created: %s", joinLimited(links, 5))
		shortcuts = true
	}

	manifest := Manifest{
		Version:     opts.Version,
		InstalledAt: time.Now().UTC(),
		Platform:    runtime.GOOS,
		Target:      target,
		AppPath:     appPath,
		HelperPath:  helperPath,
		ServicePath: servicePath,
		ServiceLive: live,
		Shortcuts:   shortcuts,
	}

	rep.Step("manifest", 92, "запись install.json")
	data, err := jsonMarshalIndent(manifest)
	if err != nil {
		return fail(err)
	}
	manifestPath := filepath.Join(target, ManifestName)
	if err := writeAtomic(manifestPath, data, 0o644); err != nil {
		log("write manifest: %s failed: %v", manifestPath, err)
		return fail(fmt.Errorf("write manifest: %w", err))
	}
	log("manifest: wrote %s version=%s helperPath=%s servicePath=%q serviceLive=%v shortcuts=%v",
		manifestPath, manifest.Version, manifest.HelperPath, manifest.ServicePath, manifest.ServiceLive, manifest.Shortcuts)

	rep.Step("install", 100, "установка завершена")
	log("install finished: target=%s version=%s serviceLive=%v shortcuts=%v elapsed=%s",
		target, manifest.Version, manifest.ServiceLive, manifest.Shortcuts, elapsedSince(started))
	return manifest, nil
}

// Remove undoes Install. Missing artifacts are ignored; unrelated files in
// the target directory are left alone.
func Remove(opts Options) error {
	started := time.Now()
	target := opts.Target
	if target == "" {
		target = DefaultTarget()
	}
	rep := opts.Progress
	log := reporterLog(rep)
	log("remove start: %s", hostSummary())
	log("remove target: %s exists=%v", target, dirExists(target))

	rep.Step("prepare", 5, "проверка каталога установки")
	if err := unregisterService(target, log); err != nil {
		log("remove failed: %v", err)
		return err
	}
	rep.Step("stop-service", 12, "остановка службы")
	if runtime.GOOS == "linux" {
		removeDesktopIntegration(log)
	}
	rep.Step("stop-processes", 14, "остановка winws, WinDivert и senboost-helper")
	if err := bypassProcessCleanup(log); err != nil {
		log("remove failed: %v", err)
		return fmt.Errorf("stop bypass processes: %w", err)
	}

	var previous Manifest
	if data, err := os.ReadFile(filepath.Join(target, ManifestName)); err == nil {
		if unmarshalErr := json.Unmarshal(data, &previous); unmarshalErr == nil {
			log("%s", manifestSummaryLabel("previous manifest", previous, nil))
		} else {
			log("previous manifest unreadable: %v", unmarshalErr)
		}
	} else if errors.Is(err, os.ErrNotExist) {
		log("previous manifest: none")
	} else {
		log("previous manifest: unreadable (%v)", err)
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
		_, statErr := os.Stat(p)
		existed := statErr == nil
		if err := os.RemoveAll(p); err != nil {
			// Windows locks running executables and loaded drivers: the GUI
			// and this helper live in bin, and WinDivert's driver may still be
			// unloading from zapret2. Let a hidden PowerShell script keep
			// retrying the managed paths once those processes exit.
			if runtime.GOOS == "windows" {
				if !cleanupPending {
					if schedErr := scheduleWindowsCleanup(target); schedErr != nil {
						log("remove path %s: failed: %v (cleanup script could not start: %v)", p, err, schedErr)
						return fmt.Errorf("remove %s: %w", p, err)
					}
					cleanupPending = true
				}
				log("remove path %s: failed (%v) — deferred to background cleanup", p, err)
				continue
			}
			log("remove path %s: failed: %v", p, err)
			return fmt.Errorf("remove %s: %w", p, err)
		}
		if existed {
			log("remove path %s: removed", p)
		} else {
			log("remove path %s: not present", p)
		}
	}

	if runtime.GOOS == "windows" && previous.Shortcuts {
		rep.Step("remove-shortcuts", 76, "удаление ярлыков")
		if err := removeWindowsShortcuts(log); err != nil {
			log("remove shortcuts failed: %v", err)
			return fmt.Errorf("remove shortcuts: %w", err)
		}
	}
	if cleanupPending {
		rep.Step("remove-cleanup", 84, "очистка файлов после выхода из программы")
	}
	rep.Step("remove-manifest", 92, "удаление "+ManifestName)
	manifestPath := filepath.Join(target, ManifestName)
	if err := os.RemoveAll(manifestPath); err != nil {
		log("remove manifest %s: failed: %v", manifestPath, err)
		return fmt.Errorf("remove %s: %w", ManifestName, err)
	}
	log("remove manifest %s: removed", manifestPath)
	// Uninstall logging goes to the temp diagnostic copy only, so the old
	// target log from previous installs/updates is stale: delete it so the
	// target folder can be removed cleanly below. Best-effort; a leftover log
	// must not fail the removal.
	oldTargetLog := filepath.Join(target, InstallerLogName)
	if rmErr := os.Remove(oldTargetLog); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		log("old target installer.log %s: delete failed (ignored): %v", oldTargetLog, rmErr)
	} else if rmErr == nil {
		log("old target installer.log %s: removed", oldTargetLog)
	} else {
		log("old target installer.log %s: not present", oldTargetLog)
	}
	if runtime.GOOS == "windows" {
		// The service took this SID from the state dir to admit the desktop
		// user to its pipe; with the service gone it must not linger. User
		// config in the same directory (engine.json, ui.json) stays.
		sidPath := appdir.PipeUserSIDPath()
		if rmErr := os.Remove(sidPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			log("pipe-user.sid %s: delete failed (ignored): %v", sidPath, rmErr)
		} else if rmErr == nil {
			log("pipe-user.sid %s: removed", sidPath)
		} else {
			log("pipe-user.sid %s: not present", sidPath)
		}
		log("kept user config in state dir: engine.json, ui.json")
	}

	// Remove the target only when it is empty: never delete unrelated data.
	if !cleanupPending {
		entries, readErr := os.ReadDir(target)
		if readErr == nil && len(entries) == 0 {
			if rmErr := os.Remove(target); rmErr != nil {
				log("remove target dir %s: failed (ignored): %v", target, rmErr)
			} else {
				log("remove target dir %s: removed (was empty)", target)
			}
		} else if readErr == nil {
			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			log("remove target dir %s: kept (%d entries: %s)", target, len(entries), joinLimited(names, 8))
		} else {
			log("remove target dir %s: not present (%v)", target, readErr)
		}
	} else {
		log("remove target dir %s: deferred to background cleanup", target)
	}
	rep.Step("remove", 100, "удаление завершено")
	log("remove finished: target=%s elapsed=%s", target, elapsedSince(started))
	return nil
}

// writeServiceStub and unregisterService are platform-specific: Windows
// registers the real SenBoostHelper service through the SCM (service_windows.go),
// while darwin and linux keep writing the launchd/systemd definitions behind
// explicit env flags (service_other.go).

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

// windowsShortcutLinks returns the shortcut paths setup manages: the Start
// Menu link and, when desktop is set, the public desktop link.
func windowsShortcutLinks(desktop bool) []string {
	var links []string
	if programData := os.Getenv("ProgramData"); programData != "" {
		links = append(links, filepath.Join(programData, "Microsoft", "Windows", "Start Menu", "Programs", "SenBoost.lnk"))
	}
	if desktop {
		if public := os.Getenv("PUBLIC"); public != "" {
			links = append(links, filepath.Join(public, "Desktop", "SenBoost.lnk"))
		}
	}
	return links
}

func createWindowsShortcuts(appPath, workingDir string, desktop bool) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	links := windowsShortcutLinks(desktop)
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

func removeWindowsShortcuts(log logFn) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	if log == nil {
		log = noLogf
	}
	for _, link := range windowsShortcutLinks(true) {
		if err := os.Remove(link); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				log("remove shortcut %s: failed: %v", link, err)
				return err
			}
			log("remove shortcut %s: not present", link)
			continue
		}
		log("remove shortcut %s: removed", link)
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

// findLinuxEngineSource locates the bundled Linux nfqws payload: the nfqws
// binary (bol-van/zapret v72.9) plus bin/ (fake payloads) and lists/
// directories. Returns "" when the payload is absent, which makes setup skip
// the engine.
func findLinuxEngineSource(assetsDir string) string {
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
		bin, binErr := os.Stat(filepath.Join(candidate, "nfqws"))
		binDir, binDirErr := os.Stat(filepath.Join(candidate, "bin"))
		listsDir, listsDirErr := os.Stat(filepath.Join(candidate, "lists"))
		if binErr == nil && !bin.IsDir() &&
			binDirErr == nil && binDir.IsDir() &&
			listsDirErr == nil && listsDir.IsDir() {
			return candidate
		}
	}
	return ""
}

func copyTree(src, dst string) error {
	_, _, err := copyTreeStats(src, dst)
	return err
}

// copyTreeStats copies src to dst and reports how many files and bytes were
// written, for the bounded installer.log summary (never a per-file dump).
func copyTreeStats(src, dst string) (files int, bytes int64, err error) {
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	if !info.IsDir() {
		return 0, 0, fmt.Errorf("%s is not a directory", src)
	}
	err = filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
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
		written, copyErr := copyFileAtomicCount(path, target, perm)
		if copyErr != nil {
			return copyErr
		}
		files++
		bytes += written
		return nil
	})
	return files, bytes, err
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	_, err := copyFileAtomicCount(src, dst, perm)
	return err
}

// copyFileAtomicCount copies like copyFileAtomic and reports the bytes written
// (0 when src and dst are the same file).
func copyFileAtomicCount(src, dst string, perm os.FileMode) (int64, error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return 0, err
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
		return 0, nil
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return 0, err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	written, err := io.Copy(tmp, in)
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return written, err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return written, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return written, err
	}
	if err := replaceFile(name, dst); err != nil {
		cleanup()
		return written, err
	}
	return written, nil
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
