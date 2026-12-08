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
	// AssetsDir is an optional directory copied to <target>/assets.
	AssetsDir string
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
	HelperPath  string    `json:"helperPath"`
	ServicePath string    `json:"servicePath,omitempty"`
	ServiceLive bool      `json:"serviceLive"`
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

	helperName := "senboost-helper"
	if runtime.GOOS == "windows" {
		helperName += ".exe"
	}
	helperPath := filepath.Join(binDir, helperName)

	rep.Step("copy-helper", 35, "копирование senboost-helper")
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

	// The winws2 engine is optional: the macOS/Linux builds ship without it,
	// so a missing source is a skip, not a failure.
	rep.Step("copy-zapret2", 65, "копирование движка zapret2")
	if src := findZapret2Source(opts.AssetsDir); src == "" {
		rep.Step("copy-zapret2", 65, "движок zapret2 не найден — пропуск")
	} else if err := copyTree(src, filepath.Join(target, "zapret2")); err != nil {
		return Manifest{}, fmt.Errorf("copy zapret2: %w", err)
	}

	rep.Step("service", 75, "регистрация заглушки службы")
	servicePath, live, err := writeServiceStub(target, helperPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("write service stub: %w", err)
	}

	manifest := Manifest{
		Version:     opts.Version,
		InstalledAt: time.Now().UTC(),
		Platform:    runtime.GOOS,
		Target:      target,
		HelperPath:  helperPath,
		ServicePath: servicePath,
		ServiceLive: live,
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

	paths := []string{
		filepath.Join(target, "bin"),
		filepath.Join(target, "assets"),
		filepath.Join(target, "zapret2"),
		filepath.Join(target, "launchd"),
		filepath.Join(target, "systemd"),
		filepath.Join(target, "service"),
		filepath.Join(target, ManifestName),
	}
	for i, p := range paths {
		rep.Step("remove", 20+i*10, "удаление "+filepath.Base(p))
		if err := os.RemoveAll(p); err != nil {
			return fmt.Errorf("remove %s: %w", p, err)
		}
	}

	// Remove the target only when it is empty: never delete unrelated data.
	if entries, err := os.ReadDir(target); err == nil && len(entries) == 0 {
		_ = os.Remove(target)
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
			if err := exec.Command("cmd", "/C", path).Run(); err != nil {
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
ExecStart=%s serve --engine=fake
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
		_ = exec.Command("sc", "stop", "SenBoostHelper").Run()
		_ = exec.Command("sc", "delete", "SenBoostHelper").Run()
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
		return copyFileAtomic(path, target, 0o644)
	})
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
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
	if err := os.Rename(name, dst); err != nil {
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
