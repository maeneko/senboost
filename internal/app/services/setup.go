package services

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/maeneko/senboost/internal/app/elevate"
	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// SetupService drives the first-run installer.
type SetupService struct {
	deps Deps

	mu         sync.Mutex
	lastTarget string
	// payloadDir is the unpacked folder of the installer that asked this
	// running window to switch to maintenance mode; empty when maintained
	// from a standalone setup window or Settings without a fresh payload.
	payloadDir string
}

// NewSetupService creates the setup service.
func NewSetupService(deps Deps) *SetupService { return &SetupService{deps: deps} }

// InstalledRelease reports the installed helper version, whether an older
// installation is present (for example when this setup window runs next to a
// previously installed app), and whether that install understands the setup
// payload handoff. The version may be empty for very old installs, and old
// 1.0.0 builds have no payloadHandoff marker in install.json, so a same-version
// installer still treats them as legacy and takes them over.
func InstalledRelease() (version string, installed, payloadHandoff bool) {
	target := installedTarget()
	if target == "" {
		return "", false, false
	}
	data, err := os.ReadFile(filepath.Join(target, "install.json"))
	if err != nil {
		return "", true, false
	}
	var manifest struct {
		Version        string `json:"version"`
		PayloadHandoff bool   `json:"payloadHandoff"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return "", true, false
	}
	return strings.TrimSpace(manifest.Version), true, manifest.PayloadHandoff
}

// SetPayloadDir points maintenance installs at the folder unpacked by the
// standalone installer that launched while this app was already running.
func (s *SetupService) SetPayloadDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("не указана папка установщика")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if !isRegularFile(filepath.Join(abs, helperBinaryName())) || !isRegularFile(filepath.Join(abs, appBinaryName())) {
		return fmt.Errorf("в папке установщика нет senboost и senboost-helper: %s", abs)
	}
	s.mu.Lock()
	s.payloadDir = abs
	s.mu.Unlock()
	return nil
}

func (s *SetupService) currentPayloadDir() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.payloadDir
}

func (s *SetupService) clearPayloadDir(dir string) {
	s.mu.Lock()
	if s.payloadDir == dir {
		s.payloadDir = ""
	}
	s.mu.Unlock()
}

// resolveInstallSources picks the new binaries and assets from a setup payload
// folder when one is available. Missing entries stay empty so the caller can
// fall back to the installed copy or the running executable.
func resolveInstallSources(payloadDir string) (helperPath, appSource, assets string) {
	if payloadDir == "" {
		return "", "", ""
	}
	if candidate := filepath.Join(payloadDir, helperBinaryName()); isRegularFile(candidate) {
		helperPath = candidate
	}
	if candidate := filepath.Join(payloadDir, appBinaryName()); isRegularFile(candidate) {
		appSource = candidate
	}
	if candidate := filepath.Join(payloadDir, "assets"); isDirectory(candidate) {
		assets = candidate
	}
	return helperPath, appSource, assets
}

// cleanupPayloadTemp removes the installer's unpacked payload after a
// successful maintenance install. Only folders under the system temp dir are
// touched; the helper may need a moment to exit and release its executable.
func cleanupPayloadTemp(dir string) {
	if !isUnderTempDir(dir) {
		return
	}
	go func() {
		for i := 0; i < 40; i++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(150 * time.Millisecond)
		}
	}()
}

func isUnderTempDir(dir string) bool {
	if dir == "" {
		return false
	}
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return false
	}
	target, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(tmp, target)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// SetupModeInfo describes the current installer context.
type SetupModeInfo struct {
	Mode          string `json:"mode"`
	Platform      string `json:"platform"`
	Target        string `json:"target"`
	HelperPath    string `json:"helperPath"`
	TrayAvailable bool   `json:"trayAvailable"`
}

// Mode reports whether this window is the standalone setup screen.
func (s *SetupService) Mode() SetupModeInfo {
	setupMode := s.deps.SetupMode
	if s.deps.SetupModeLive != nil {
		setupMode = s.deps.SetupModeLive()
	}
	trayAvailable := s.deps.TrayAvailable
	if s.deps.TrayAvailableLive != nil {
		trayAvailable = s.deps.TrayAvailableLive()
	}
	mode := "home"
	if setupMode {
		mode = "setup"
	}
	return SetupModeInfo{
		Mode:          mode,
		Platform:      runtime.GOOS,
		Target:        installTarget(),
		HelperPath:    helperclient.FindHelperBinary(),
		TrayAvailable: trayAvailable,
	}
}

// PickFolder opens the native directory chooser for the setup target. An empty
// string means the user dismissed the dialog.
func (s *SetupService) PickFolder(current string) (string, error) {
	app := application.Get()
	if app == nil || app.Dialog == nil {
		return "", errors.New("выбор папки недоступен")
	}
	picked, err := app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("Куда установить?").
		SetDirectory(dialogStartDir(current)).
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	return picked, nil
}

// Install runs `senboost-helper setup` elevated, tails its progress file and
// re-emits every line as setup:progress. It returns the final progress line.
// An empty target means the platform default; any other value is normalized
// the same way as the screen preview (see resolveInstallTarget).
func (s *SetupService) Install(target string, desktopShortcut bool) (contract.SetupProgress, error) {
	// Keep the window above other apps for the whole install/update/reinstall
	// so progress (and any UAC prompt) cannot get buried behind another window.
	s.setAlwaysOnTop(true)
	defer s.setAlwaysOnTop(false)

	resolved, err := resolveInstallTarget(target)
	if err != nil {
		progress := contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}
		s.deps.Bus.EmitSetup(progress)
		return progress, err
	}
	target = resolved
	payloadDir := s.currentPayloadDir()
	helperPath, appSource, payloadAssets := resolveInstallSources(payloadDir)
	if helperPath == "" {
		helperPath = helperclient.FindHelperBinary()
	}
	if helperPath == "" {
		err := errors.New("senboost-helper не найден рядом с приложением")
		s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()})
		return contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}, err
	}

	progressFile, err := os.CreateTemp("", "senboost-setup-*.jsonl")
	if err != nil {
		return contract.SetupProgress{}, err
	}
	progressPath := progressFile.Name()
	_ = progressFile.Close()
	defer os.Remove(progressPath)

	args := []string{"setup", "--target", target, "--progress", progressPath}
	if appSource == "" {
		if app, exeErr := os.Executable(); exeErr == nil {
			appSource = app
		}
	}
	if appSource != "" {
		args = append(args, "--app", appSource)
	}
	if runtime.GOOS == "windows" {
		args = append(args, "--shortcuts", "--serve")
		if desktopShortcut {
			args = append(args, "--desktop-shortcut")
		}
	}
	assets := payloadAssets
	if assets == "" {
		assets = assetsDir()
	}
	if assets != "" {
		args = append(args, "--assets", assets)
	}

	// In legacy takeover mode a newer standalone setup runs next to an older
	// installed app. Close that old process before replacing files and
	// starting the new helper; the old app does not understand the new
	// payload handoff and would otherwise keep its client respawning helper
	// or UAC-prompting mid-install.
	if s.deps.CloseRunningApp != nil {
		if err := s.deps.CloseRunningApp(); err != nil {
			err = fmt.Errorf("закрытие запущенного SenBoost: %w", err)
			s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()})
			return contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}, err
		}
	}

	// The setup helper stops winws, WinDivert and other senboost-helper
	// processes while it replaces files. Disconnect and stop this window's
	// helper first, and keep the reconnect loop from spawning the old helper
	// from the installer's temporary folder again mid-install.
	if s.deps.Client != nil {
		s.deps.Client.SetSpawnEnabled(false)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.deps.Client.Shutdown(ctx)
		cancel()
		s.deps.Client.Close()
	}

	s.deps.Bus.EmitSetup(contract.SetupProgress{
		Step:    "elevate",
		Percent: 1,
		Message: "запрос прав администратора",
	})

	runDone := make(chan error, 1)
	go func() {
		if os.Getenv("SENBOOST_SETUP_NO_ELEVATE") == "1" {
			cmd := exec.Command(helperPath, args...)
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				runDone <- fmt.Errorf("%w: %s", runErr, strings.TrimSpace(string(output)))
				return
			}
			runDone <- nil
			return
		}
		runDone <- elevate.Run(helperPath, args)
	}()

	final, err := s.tailProgress(progressPath, runDone)
	if err == nil && final.Done && final.Error == "" {
		s.mu.Lock()
		s.lastTarget = target
		s.mu.Unlock()
		// Point future helper spawns at the installed copy, not the temporary
		// installer folder that the SFX removes once this process exits.
		if helper := installedHelperPath(target); isRegularFile(helper) {
			_ = os.Setenv("SENBOOST_HELPER", helper)
		}
		if payloadDir != "" {
			s.clearPayloadDir(payloadDir)
			cleanupPayloadTemp(payloadDir)
		}
	}
	// Restore auto-spawn in both outcomes; on success this runs after
	// SENBOOST_HELPER points at the installed copy, so EnterApp starts it.
	if s.deps.Client != nil {
		s.deps.Client.SetSpawnEnabled(true)
	}
	return final, err
}

// setAlwaysOnTop raises or lowers the window for the duration of an install.
func (s *SetupService) setAlwaysOnTop(on bool) {
	if s.deps.SetAlwaysOnTop != nil {
		s.deps.SetAlwaysOnTop(on)
	}
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (s *SetupService) tailProgress(path string, runDone <-chan error) (contract.SetupProgress, error) {
	file, err := os.Open(path)
	if err != nil {
		return contract.SetupProgress{}, err
	}
	defer file.Close()
	reader := bufio.NewReader(file)

	deadline := time.Now().Add(10 * time.Minute)
	var last contract.SetupProgress
	var runErr error
	runFinished := false

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			var progress contract.SetupProgress
			if json.Unmarshal(line, &progress) == nil {
				last = progress
				s.deps.Bus.EmitSetup(progress)
				if progress.Done {
					if progress.Error != "" {
						return progress, errors.New(progress.Error)
					}
					return progress, nil
				}
			}
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return last, readErr
		}

		if !runFinished {
			select {
			case runErr = <-runDone:
				runFinished = true
			default:
			}
		}

		if readErr != nil { // EOF: poll for appended lines.
			if runFinished && runErr != nil {
				s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: last.Percent, Done: true, Error: runErr.Error()})
				return last, runErr
			}
			// On macOS/Linux the elevated command exits only after setup is
			// done, so a clean exit without a done line is a failure. On
			// Windows ShellExecute returns immediately, so keep waiting.
			if runFinished && runErr == nil && runtime.GOOS != "windows" {
				err := errors.New("установщик завершился без отчёта о прогрессе")
				s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: last.Percent, Done: true, Error: err.Error()})
				return last, err
			}
			if time.Now().After(deadline) {
				err := errors.New("истекло время ожидания установки")
				s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: last.Percent, Done: true, Error: err.Error()})
				return last, err
			}
			time.Sleep(150 * time.Millisecond)
			continue
		}
	}
}

// UninstallInfo describes the detected installation for the settings screen.
type UninstallInfo struct {
	Installed bool   `json:"installed"`
	Target    string `json:"target"`
	Platform  string `json:"platform"`
}

// UninstallInfo reports whether SenBoost is installed and where. The target is
// derived from the running executable when it lives in <target>/bin, otherwise
// from the platform install directory.
func (s *SetupService) UninstallInfo() UninstallInfo {
	target := s.installationTarget()
	display := target
	if display == "" {
		display = installTarget()
	}
	return UninstallInfo{
		Installed: target != "",
		Target:    display,
		Platform:  runtime.GOOS,
	}
}

// installationTarget prefers the target installed during this process, so an
// in-place setup session keeps working after the SFX removes its temp folder.
func (s *SetupService) installationTarget() string {
	s.mu.Lock()
	remembered := s.lastTarget
	s.mu.Unlock()
	if remembered != "" && hasInstallMarker(remembered) {
		return remembered
	}
	return installedTarget()
}

// EnterApp turns a successful standalone setup window into the main app in
// place: it starts the helper link and tray and releases the setup mode.
// In a window that was already the app (update/reinstall from maintenance
// mode) it restarts the process instead, so the newly installed binaries are
// loaded; the running helper stays connected across the restart.
func (s *SetupService) EnterApp() error {
	target := s.installationTarget()
	if target == "" {
		return errors.New("SenBoost не установлен")
	}
	standalone := s.deps.SetupMode
	if s.deps.SetupModeLive != nil {
		standalone = s.deps.SetupModeLive()
	}
	appPath := filepath.Join(target, "bin", appBinaryName())
	if s.deps.LegacySetup && standalone {
		// This setup window runs next to an older installation and therefore
		// does not hold the app's single-instance lock. Hand over to the
		// freshly installed binary (which takes the lock) and exit.
		if s.deps.Restart == nil {
			return errors.New("перезапуск приложения недоступен")
		}
		if !isRegularFile(appPath) {
			return errors.New("SenBoost не найден в папке установки")
		}
		if err := s.deps.Restart(os.Getpid(), appPath); err != nil {
			return fmt.Errorf("не удалось запустить SenBoost: %w", err)
		}
		return nil
	}
	if s.deps.EnterApp == nil {
		return errors.New("переход в приложение недоступен")
	}
	if err := s.deps.EnterApp(); err != nil {
		return err
	}
	if standalone || s.deps.Restart == nil {
		return nil
	}
	if !isRegularFile(appPath) {
		return errors.New("SenBoost не найден в папке установки")
	}
	if err := s.deps.Restart(os.Getpid(), appPath); err != nil {
		return fmt.Errorf("не удалось перезапустить SenBoost: %w", err)
	}
	return nil
}

// Uninstall stops the running helper and runs `senboost-helper remove`
// elevated, streaming progress through setup:progress. The caller keeps the app
// open until the user finishes the removal screen, so Windows can delete the
// running GUI.
func (s *SetupService) Uninstall() (contract.SetupProgress, error) {
	fail := func(err error) (contract.SetupProgress, error) {
		progress := contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}
		s.deps.Bus.EmitSetup(progress)
		return progress, err
	}

	target := s.installationTarget()
	if target == "" {
		return fail(errors.New("SenBoost не установлен"))
	}
	helperPath := installedHelperPath(target)
	if info, err := os.Stat(helperPath); err != nil || info.IsDir() {
		helperPath = helperclient.FindHelperBinary()
	}
	if helperPath == "" {
		return fail(errors.New("senboost-helper не найден рядом с приложением"))
	}

	if s.deps.CloseRunningApp != nil {
		if err := s.deps.CloseRunningApp(); err != nil {
			return fail(fmt.Errorf("закрытие запущенного SenBoost: %w", err))
		}
	}

	if s.deps.Autostart.Disable != nil {
		_ = s.deps.Autostart.Disable()
	}
	if s.deps.Client != nil {
		// Stop the reconnect loop from spawning the helper again while its
		// files are being deleted, then ask the running helper to exit.
		s.deps.Client.SetSpawnEnabled(false)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.deps.Client.Shutdown(ctx)
		cancel()
		s.deps.Client.Close()
	}

	progressFile, err := os.CreateTemp("", "senboost-remove-*.jsonl")
	if err != nil {
		return fail(err)
	}
	progressPath := progressFile.Name()
	_ = progressFile.Close()
	defer os.Remove(progressPath)

	args := []string{"remove", "--target", target, "--progress", progressPath}
	s.deps.Bus.EmitSetup(contract.SetupProgress{
		Step:    "stop-service",
		Percent: 2,
		Message: "остановка службы",
	})

	runDone := make(chan error, 1)
	go func() {
		if os.Getenv("SENBOOST_SETUP_NO_ELEVATE") == "1" {
			cmd := exec.Command(helperPath, args...)
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				runDone <- fmt.Errorf("%w: %s", runErr, strings.TrimSpace(string(output)))
				return
			}
			runDone <- nil
			return
		}
		runDone <- elevate.Run(helperPath, args)
	}()

	final, err := s.tailProgress(progressPath, runDone)
	if err != nil {
		if s.deps.Client != nil {
			s.deps.Client.SetSpawnEnabled(true)
		}
		return final, err
	}
	if payloadDir := s.currentPayloadDir(); payloadDir != "" {
		s.clearPayloadDir(payloadDir)
		cleanupPayloadTemp(payloadDir)
	}
	return final, nil
}

func helperBinaryName() string {
	if runtime.GOOS == "windows" {
		return "senboost-helper.exe"
	}
	return "senboost-helper"
}

func appBinaryName() string {
	if runtime.GOOS == "windows" {
		return "senboost.exe"
	}
	return "senboost"
}

func installedHelperPath(target string) string {
	return filepath.Join(target, "bin", helperBinaryName())
}

// InstalledAppPath returns the installed GUI binary when a marker exists at
// the platform target; the standalone legacy setup uses it to find and stop
// the old app process before replacing its files.
func InstalledAppPath() string {
	target := installedTarget()
	if target == "" {
		return ""
	}
	path := filepath.Join(target, "bin", appBinaryName())
	if !isRegularFile(path) {
		return ""
	}
	return path
}

// LaunchApp starts the installed GUI as the invoking user and returns as soon
// as the process is created. The standalone setup window uses it after a
// successful install so the person lands in SenBoost itself, not on a «Готово»
// screen. It never runs the installed binary elevated.
func (s *SetupService) LaunchApp(target string) error {
	resolved, err := resolveInstallTarget(target)
	if err != nil {
		return err
	}
	appPath := filepath.Join(resolved, "bin", appBinaryName())
	if info, err := os.Stat(appPath); err != nil || info.IsDir() {
		return errors.New("SenBoost не найден в папке установки")
	}
	return launchDetached(appPath)
}

func hasInstallMarker(target string) bool {
	if info, err := os.Stat(filepath.Join(target, "install.json")); err == nil && !info.IsDir() {
		return true
	}
	if info, err := os.Stat(installedHelperPath(target)); err == nil && !info.IsDir() {
		return true
	}
	return false
}

func installedTarget() string {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if filepath.Base(dir) == "bin" {
			target := filepath.Dir(dir)
			if hasInstallMarker(target) {
				return target
			}
		}
	}
	target := installTarget()
	if hasInstallMarker(target) {
		return target
	}
	return ""
}

func installTarget() string {
	if target := os.Getenv("SENBOOST_INSTALL_TARGET"); target != "" {
		return target
	}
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

// resolveInstallTarget turns the folder chosen on the setup screen into the
// directory the helper installs into. Empty input falls back to the platform
// default; whitespace-only input or a path with nothing but separators is a
// validation error instead of silently installing somewhere unexpected.
func resolveInstallTarget(raw string) (string, error) {
	if raw == "" {
		raw = installTarget()
	}
	target := appDirOf(raw)
	if target == "" {
		return "", errors.New("не указана папка установки")
	}
	return target, nil
}

// appDirOf mirrors SenAWG's rule: the application always goes into a folder
// named SenBoost, so picking D:\Programs installs into D:\Programs\SenBoost and
// /home/user/Apps into /home/user/Apps/SenBoost. A path already ending in
// SenBoost (in any case, with or without trailing separators) is kept as is.
func appDirOf(picked string) string {
	p := strings.TrimSpace(picked)
	p = strings.TrimRightFunc(p, func(r rune) bool {
		return unicode.IsSpace(r) || r == '/' || r == '\\'
	})
	if p == "" {
		return ""
	}
	name := p
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		name = p[i+1:]
	}
	if strings.EqualFold(name, "SenBoost") {
		return p
	}
	if strings.HasPrefix(p, "/") {
		return p + "/SenBoost"
	}
	return p + `\SenBoost`
}

// dialogStartDir picks an existing directory to open the native chooser in:
// the current path if it exists, otherwise its nearest existing ancestor.
func dialogStartDir(current string) string {
	p := strings.TrimSpace(current)
	p = strings.TrimRightFunc(p, func(r rune) bool {
		return unicode.IsSpace(r) || r == '/' || r == '\\'
	})
	if p == "" {
		return ""
	}
	for {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ""
		}
		p = parent
	}
}

// assetsDir locates the optional payload directory next to the GUI binary.
func assetsDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	for _, candidate := range []string{
		filepath.Join(dir, "assets"),
		filepath.Join(dir, "..", "assets"),
		filepath.Join(dir, "..", "Resources", "assets"),
	} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return ""
}
