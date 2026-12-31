package services

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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
	"github.com/maeneko/senboost/internal/app/serviceprobe"
	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/logging"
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
	// installerDir is the folder the setup file was launched from (Downloads
	// etc.). A first install writes installer.log there. Set from the
	// --installer-dir flag or a maintenance handover; overrides deps.InstallerDir.
	installerDir string
}

// NewSetupService creates the setup service.
func NewSetupService(deps Deps) *SetupService { return &SetupService{deps: deps} }

// SetInstallerDir records the folder the setup file was launched from so a
// first install writes installer.log next to it. An empty value clears it.
func (s *SetupService) SetInstallerDir(dir string) {
	dir = strings.TrimSpace(dir)
	if dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
	}
	s.mu.Lock()
	s.installerDir = dir
	s.mu.Unlock()
}

// currentInstallerDir returns the folder holding the setup file, if known.
func (s *SetupService) currentInstallerDir() string {
	s.mu.Lock()
	dir := s.installerDir
	s.mu.Unlock()
	if dir != "" {
		return dir
	}
	if s.deps.InstallerDir == "" {
		return ""
	}
	if abs, err := filepath.Abs(s.deps.InstallerDir); err == nil {
		return abs
	}
	return s.deps.InstallerDir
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
	started := time.Now()
	// Keep the window above other apps for the whole install/update/reinstall
	// so progress (and any UAC prompt) cannot get buried behind another window.
	s.setAlwaysOnTop(true)
	defer s.setAlwaysOnTop(false)

	requestedTarget := target
	resolved, err := resolveInstallTarget(target)
	if err != nil {
		progress := contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}
		s.deps.Bus.EmitSetup(progress)
		return progress, err
	}
	target = resolved
	// Installer log policy: the first install (no existing target/manifest)
	// writes installer.log into the folder that holds the setup file
	// (Downloads etc.) — never into the fresh target — and mirrors every line
	// to the temp diagnostic copy. Updates/reinstalls keep the target log.
	existingInstall := s.installationTarget()
	firstInstall := existingInstall == ""
	installerDir := s.currentInstallerDir()
	primaryLogDir := target
	if firstInstall {
		primaryLogDir = installerDir
	}
	setupLog := s.deps.log("setup")
	logf := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		appendInstallerLogTo(primaryLogDir, "%s", msg)
		setupLogLine(setupLog, msg)
	}
	payloadDir := s.currentPayloadDir()
	logf("setup started: target=%s desktopShortcut=%v payload=%q firstInstall=%v", target, desktopShortcut, payloadDir, firstInstall)
	logf("resolve: requested target=%q -> %s (platform default=%q)", requestedTarget, target, installTarget())
	if firstInstall {
		logf("mode: first install (no existing installation detected)")
	} else {
		logf("mode: update/reinstall (existing installation at %s)", existingInstall)
	}
	logf("installer dir: %s", logOrNone(installerDir))
	if primaryLogDir != "" {
		logf("installer log: %s", filepath.Join(primaryLogDir, InstallerLogName))
	} else {
		logf("installer log: temp diagnostic log only (installer dir unknown)")
	}
	helperPath, appSource, payloadAssets := resolveInstallSources(payloadDir)
	if helperPath == "" {
		helperPath = helperclient.FindHelperBinary()
	}
	if helperPath == "" {
		err := errors.New("senboost-helper не найден рядом с приложением")
		logf("helper lookup: payload=%q and sibling/PATH lookup found no senboost-helper", payloadDir)
		logf("elapsed: %s", time.Since(started).Round(time.Millisecond))
		logf("result: error: %v", err)
		s.deps.Bus.EmitSetup(contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()})
		return contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}, err
	}
	logf("helper path: %s", helperPath)

	progressPath, cleanupProgress, err := createProgressFile("setup")
	if err != nil {
		logf("result: error: create progress file: %v", err)
		return contract.SetupProgress{}, err
	}
	defer cleanupProgress()
	logf("progress file: %s", progressPath)

	args := []string{"setup", "--target", target, "--progress", progressPath}
	if firstInstall && installerDir != "" {
		// Tell the elevated helper where the first-install session log goes.
		args = append(args, "--installer-dir", installerDir)
	}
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
	if runtime.GOOS == "linux" {
		// The helper installs a systemd unit that runs as this user and serves
		// the GUI's state directory (socket, engine.json). Make sure the
		// directory exists and is user-owned before the elevated helper runs.
		stateDir := appdir.StateDir()
		if mkErr := os.MkdirAll(stateDir, 0o700); mkErr != nil {
			logf("state dir: create %s: %v", stateDir, mkErr)
		}
		args = append(args, "--state-dir", stateDir)
	}
	logf("sources: helper=%s app=%q assets=%q", helperPath, appSource, assets)

	// The setup helper stops winws, WinDivert and other senboost-helper
	// processes while it replaces files. Disconnect and stop this window's
	// helper first, and keep the reconnect loop from spawning the old helper
	// from the installer's temporary folder again mid-install.
	if s.deps.Client != nil {
		s.deps.Client.SetSpawnEnabled(false)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if shutdownErr := s.deps.Client.Shutdown(ctx); shutdownErr != nil {
			logf("client shutdown: %v", shutdownErr)
		} else {
			logf("client shutdown: ok")
		}
		cancel()
		s.deps.Client.Close()
	}

	s.deps.Bus.EmitSetup(contract.SetupProgress{
		Step:    "elevate",
		Percent: 1,
		Message: "запрос прав администратора",
	})
	logf("launching: %s %s", helperPath, strings.Join(args, " "))

	runDone := make(chan error, 1)
	launchHelperProcess(setupLog, helperPath, args, logf, runDone)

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
	logf("elapsed: %s", time.Since(started).Round(time.Millisecond))
	if err != nil {
		logf("result: error: %v", err)
	} else {
		logf("result: ok")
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

// createProgressFile pre-creates the JSONL progress file inside a private
// 0700 temp directory owned by the GUI user. On Linux fs.protected_regular
// forbids root from opening a user-owned file in the sticky world-writable
// /tmp with O_CREAT, which broke elevated helper runs (pkexec: "permission
// denied" on the progress file). Inside the private directory the elevated
// helper opens the existing user-owned file, keeping its owner and mode, so
// the GUI can still read it afterwards.
func createProgressFile(name string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "senboost-progress-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "senboost-"+name+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	_ = f.Close()
	return path, cleanup, nil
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
				// The elevated helper never reported a terminal step (crashed,
				// killed or blocked before it could write one). Say where the
				// details are instead of a bare timeout.
				step := last.Step
				if step == "" {
					step = "-"
				}
				where := fmt.Sprintf("шаг %s %d%%", step, last.Percent)
				err := fmt.Errorf("истекло время ожидания установки (%s): подробности в logs/helper.log и installer.log", where)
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
	// ServiceSupported is true on Windows, the only platform where the helper
	// runs as a service the settings screen can install or remove on its own.
	ServiceSupported bool `json:"serviceSupported"`
	// ServiceInstalled reports whether the Windows helper service is
	// currently registered with the SCM.
	ServiceInstalled bool `json:"serviceInstalled"`
	// ServiceRunning reports whether the registered service is currently
	// running; false when it is not installed or stopped.
	ServiceRunning bool `json:"serviceRunning"`
	// ServiceAutoStart reports whether the registered service starts
	// automatically at boot.
	ServiceAutoStart bool `json:"serviceAutoStart"`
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
	// One low-privilege Windows SCM probe fills the whole service block; on
	// other platforms the probe reports no service at all.
	serviceInstalled, serviceRunning, serviceAutoStart := serviceprobe.Probe(contract.HelperServiceName).ServiceState()
	return UninstallInfo{
		Installed:        target != "",
		Target:           display,
		Platform:         runtime.GOOS,
		ServiceSupported: runtime.GOOS == "windows",
		ServiceInstalled: serviceInstalled,
		ServiceRunning:   serviceRunning,
		ServiceAutoStart: serviceAutoStart,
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
	started := time.Now()
	// Uninstall logs only to the temp diagnostic copy: no [app] lines are
	// appended to <target>/installer.log (setup.Remove deletes the old one and
	// the helper's remove session logs to temp too).
	setupLog := s.deps.log("setup")
	logf := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		appendInstallerLogTo("", "%s", msg)
		setupLogLine(setupLog, msg)
	}
	logf("remove started: target=%s", target)
	logf("installer log: temp diagnostic log only")
	helperPath := installedHelperPath(target)
	if info, err := os.Stat(helperPath); err != nil || info.IsDir() {
		helperPath = helperclient.FindHelperBinary()
	}
	if helperPath == "" {
		err := errors.New("senboost-helper не найден рядом с приложением")
		logf("result: error: %v", err)
		return fail(err)
	}

	logf("helper path: %s", helperPath)
	if s.deps.Autostart.Disable != nil {
		if err := s.deps.Autostart.Disable(); err != nil {
			logf("disable autostart: %v", err)
		} else {
			logf("disable autostart: ok")
		}
	}
	if s.deps.Client != nil {
		// Stop the reconnect loop from spawning the helper again while its
		// files are being deleted, then ask the running helper to exit.
		s.deps.Client.SetSpawnEnabled(false)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if shutdownErr := s.deps.Client.Shutdown(ctx); shutdownErr != nil {
			logf("client shutdown: %v", shutdownErr)
		} else {
			logf("client shutdown: ok")
		}
		cancel()
		s.deps.Client.Close()
	}

	progressPath, cleanupProgress, err := createProgressFile("remove")
	if err != nil {
		logf("result: error: create progress file: %v", err)
		return fail(err)
	}
	defer cleanupProgress()
	logf("progress file: %s", progressPath)

	args := []string{"remove", "--target", target, "--progress", progressPath}
	s.deps.Bus.EmitSetup(contract.SetupProgress{
		Step:    "stop-service",
		Percent: 2,
		Message: "остановка службы",
	})
	logf("launching: %s %s", helperPath, strings.Join(args, " "))

	runDone := make(chan error, 1)
	launchHelperProcess(setupLog, helperPath, args, logf, runDone)

	final, err := s.tailProgress(progressPath, runDone)
	if err != nil {
		logf("elapsed: %s", time.Since(started).Round(time.Millisecond))
		logf("result: error: %v", err)
		if s.deps.Client != nil {
			s.deps.Client.SetSpawnEnabled(true)
		}
		return final, err
	}
	if payloadDir := s.currentPayloadDir(); payloadDir != "" {
		s.clearPayloadDir(payloadDir)
		cleanupPayloadTemp(payloadDir)
	}
	logf("elapsed: %s", time.Since(started).Round(time.Millisecond))
	logf("result: ok")
	return final, nil
}

// RemoveService stops and deletes only the Windows helper service via an
// elevated `senboost-helper service-remove`. The installed app, its files,
// shortcuts, launch-at-login setting and configuration stay untouched.
func (s *SetupService) RemoveService() (contract.SetupProgress, error) {
	return s.runServiceCommand("service-remove")
}

// InstallService (re)registers and starts only the Windows helper service via
// an elevated `senboost-helper service-install`. The app files and
// configuration are not copied or changed.
func (s *SetupService) InstallService() (contract.SetupProgress, error) {
	return s.runServiceCommand("service-install")
}

// EnableService turns an installed Windows helper service back on via an
// elevated `senboost-helper service-enable`: automatic start at boot and
// running now. The registration, app files and configuration stay untouched.
func (s *SetupService) EnableService() (contract.SetupProgress, error) {
	return s.runServiceCommand("service-enable")
}

// DisableService turns the Windows helper service off via an elevated
// `senboost-helper service-disable`: the service is stopped and its start
// type disabled so Windows does not start it at boot. The service stays
// registered, so EnableService can turn it back on; app files, shortcuts,
// launch-at-login setting and configuration stay untouched.
func (s *SetupService) DisableService() (contract.SetupProgress, error) {
	return s.runServiceCommand("service-disable")
}

// runServiceCommand runs a service-only helper subcommand elevated, tails its
// progress file and returns the final progress line. The running helper link
// is paused while the service changes so the reconnect loop does not respawn
// a console helper; a still-running service survives the shutdown request and
// the client reconnects to it afterwards.
func (s *SetupService) runServiceCommand(subcommand string) (contract.SetupProgress, error) {
	emit := func(progress contract.SetupProgress) {
		if s.deps.Bus != nil {
			s.deps.Bus.EmitSetup(progress)
		}
	}
	fail := func(err error) (contract.SetupProgress, error) {
		progress := contract.SetupProgress{Step: "error", Percent: 0, Done: true, Error: err.Error()}
		emit(progress)
		return progress, err
	}
	if runtime.GOOS != "windows" {
		return fail(errors.New("служба поддерживается только в Windows"))
	}
	target := s.installationTarget()
	if target == "" {
		return fail(errors.New("SenBoost не установлен"))
	}
	started := time.Now()
	// Service-only commands keep logging into the install target (+ temp).
	setupLog := s.deps.log("setup")
	logf := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		appendInstallerLogTo(target, "%s", msg)
		setupLogLine(setupLog, msg)
	}
	logf("%s started: target=%s", subcommand, target)
	logf("installer log: %s", filepath.Join(target, InstallerLogName))
	helperPath := installedHelperPath(target)
	if info, err := os.Stat(helperPath); err != nil || info.IsDir() {
		helperPath = helperclient.FindHelperBinary()
	}
	if helperPath == "" {
		err := errors.New("senboost-helper не найден рядом с приложением")
		logf("elapsed: %s", time.Since(started).Round(time.Millisecond))
		logf("result: error: %v", err)
		return fail(err)
	}
	logf("helper path: %s", helperPath)

	if s.deps.Client != nil {
		// Keep the reconnect loop from spawning a console helper while the
		// service changes, then drop the current connection: a console
		// helper exits on shutdown, a running service refuses and keeps
		// serving. Restore spawning on every return path afterwards.
		s.deps.Client.SetSpawnEnabled(false)
		defer s.deps.Client.SetSpawnEnabled(true)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if shutdownErr := s.deps.Client.Shutdown(ctx); shutdownErr != nil {
			logf("client shutdown: %v", shutdownErr)
		} else {
			logf("client shutdown: ok")
		}
		cancel()
		s.deps.Client.Close()
	}

	progressPath, cleanupProgress, err := createProgressFile(subcommand)
	if err != nil {
		logf("result: error: create progress file: %v", err)
		return fail(err)
	}
	defer cleanupProgress()
	logf("progress file: %s", progressPath)

	args := []string{subcommand, "--target", target, "--progress", progressPath}
	logf("launching: %s %s", helperPath, strings.Join(args, " "))
	runDone := make(chan error, 1)
	launchHelperProcess(setupLog, helperPath, args, logf, runDone)
	final, err := s.tailProgress(progressPath, runDone)
	logf("elapsed: %s", time.Since(started).Round(time.Millisecond))
	if err != nil {
		logf("result: error: %v", err)
	} else {
		logf("result: ok")
	}
	return final, err
}

// setupLogLine mirrors one installer-log line into the application log with
// the setup component: error/failure lines at ERROR, everything else at INFO.
func setupLogLine(l *slog.Logger, msg string) {
	lower := strings.ToLower(msg)
	if strings.HasPrefix(msg, "result: error") || strings.Contains(lower, "failed") || strings.Contains(msg, "error:") {
		l.Error(msg)
		return
	}
	l.Info(msg)
}

// launchHelperProcess starts the (elevated) helper installer process in a
// goroutine and reports the launch result on runDone. A panic is logged and
// reported as an error so the progress tail never waits for a dead goroutine.
func launchHelperProcess(logger *slog.Logger, helperPath string, args []string, logf func(string, ...any), runDone chan<- error) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logging.LogPanic("setup", logger, r)
				runDone <- fmt.Errorf("launcher panic: %v", r)
			}
		}()
		if os.Getenv("SENBOOST_SETUP_NO_ELEVATE") == "1" {
			logf("elevation: skipped (SENBOOST_SETUP_NO_ELEVATE=1), running helper directly")
			cmd := exec.Command(helperPath, args...)
			output, runErr := cmd.CombinedOutput()
			if runErr != nil {
				runErr = fmt.Errorf("%w: %s", runErr, strings.TrimSpace(string(output)))
				logf("helper exec failed: %v", runErr)
				runDone <- runErr
				return
			}
			runDone <- nil
			return
		}
		if runErr := elevate.Run(helperPath, args); runErr != nil {
			logf("elevation launch failed: %v", runErr)
			runDone <- runErr
			return
		}
		logf("elevation: launched (waiting for the elevated helper)")
		runDone <- nil
	}()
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
