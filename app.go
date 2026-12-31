package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	wailsevents "github.com/wailsapp/wails/v3/pkg/events"

	"github.com/maeneko/senboost/internal/app/events"
	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/app/migrate"
	"github.com/maeneko/senboost/internal/app/services"
	"github.com/maeneko/senboost/internal/app/settings"
	"github.com/maeneko/senboost/internal/app/tray"
	"github.com/maeneko/senboost/internal/app/updater"
	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/logging"
)

// Version is the application version reported to the UI and installer.
const Version = "1.1.1"

// appIcon is the application icon passed to Wails. Linux GTK3 windows take
// their taskbar/window icon from it (GTK4 reads the installed .desktop file
// instead).
//
//go:embed build/appicon.png
var appIcon []byte

// uniqueIDHome is shared by the installed app and the standalone installer, so
// launching setup while the app is open hands over to the running window.
const uniqueIDHome = "com.senboost.app"

// setupHandoffExitCode is exited by a standalone setup process that handed its
// launch over to the running app. The Windows SFX and the Linux .run script
// keep the unpacked payload on disk for this code instead of deleting it, so
// the maintenance window can actually install those new files. The running app
// removes the payload after a successful install.
const setupHandoffExitCode = 42

func init() {
	application.RegisterEvent[contract.EngineStatus](contract.EventEngineState)
	application.RegisterEvent[contract.LogBatch](contract.EventEngineLog)
	application.RegisterEvent[contract.ListsChanged](contract.EventListsChanged)
	application.RegisterEvent[contract.LinkState](contract.EventHelperLink)
	application.RegisterEvent[contract.SetupProgress](contract.EventSetupProgress)
	application.RegisterEvent[contract.UpdateState](contract.EventUpdateState)
	application.RegisterEvent[contract.ProbeState](contract.EventProbeState)
	application.RegisterEvent[application.Void](contract.EventOpenSetup)
}

type runOptions struct {
	hidden bool
	setup  bool
	// installerDir is the folder holding the setup file (SFX --installer-dir):
	// a first install writes installer.log there instead of the fresh target.
	installerDir string
}

type runtime struct {
	app      *application.App
	window   *application.WebviewWindow
	tray     *tray.Tray
	client   *helperclient.Client
	bus      *events.Bus
	settings *settings.Store

	// setupService receives the payload directory of a standalone installer
	// that handed over to this running window for maintenance.
	setupService *services.SetupService

	// update is the in-app updater; EnterApp starts its quiet launch check
	// when a setup window becomes the main app.
	update *updater.Updater

	// log is the application file logger (logs/app.log).
	log *logging.Logger

	// lastProbeStatus remembers the last probe status written to the log so
	// progress snapshots do not flood it.
	probeLogMu     sync.Mutex
	lastProbeState contract.ProbeStatus

	trayCapable   bool
	trayAvailable atomic.Bool
	setupMode     atomic.Bool
	ctx           context.Context
	cancel        context.CancelFunc
	enterMu       sync.Mutex
	forceQuit     atomic.Bool
	restarting    atomic.Bool
}

// run builds and runs the Wails application. It blocks until the app exits.
// rootLog is the application file logger opened in main before Wails starts.
func run(assets application.AssetOptions, opts runOptions, rootLog *logging.Logger) error {
	appLog := rootLog.Logger
	clientLog := rootLog.Component("helperclient")
	updateLog := rootLog.Component("updater")

	if err := appdir.EnsureStateDir(); err != nil {
		appLog.Warn("cannot create state dir", "dir", appdir.StateDir(), "error", err)
	}
	st, err := settings.Open(appdir.UISettingsPath())
	if err != nil {
		appLog.Error("open ui settings failed", "path", appdir.UISettingsPath(), "error", err)
		return err
	}

	// The old Electron app kept its preferences in the same Application Support
	// directory on macOS. close-to-tray must be applied before the window is
	// built; strategy and engine auto-start need the helper and go to the seed
	// goroutine below.
	var legacy migrate.Import
	hasLegacy := false
	if !opts.setup {
		legacy, hasLegacy = migrate.Read(appdir.StateDir())
		if hasLegacy {
			if err := migrate.ApplyUI(st, legacy); err != nil {
				appLog.Warn("migrate ui settings", "error", err)
			}
			if !legacy.HasHelperFields() {
				if err := migrate.Mark(appdir.StateDir(), legacy, migrate.Source()); err != nil {
					appLog.Warn("write migration marker", "error", err)
				} else {
					hasLegacy = false
				}
			}
		}
	}

	bus := events.New()
	client := helperclient.New(appdir.SocketAddress())
	client.SetLogger(clientLog)
	client.OnPush(bus.HandlePush)
	client.OnLink(bus.EmitLink)

	trayCapable := tray.Available()
	trayAvailable := trayCapable && !opts.setup
	appLog.Info("app starting", "hidden", opts.hidden, "setup", opts.setup, "trayAvailable", trayAvailable,
		"trayCapable", trayCapable, "socket", appdir.SocketAddress(), "stateDir", appdir.StateDir())

	rt := &runtime{
		client:      client,
		bus:         bus,
		settings:    st,
		trayCapable: trayCapable,
		log:         rootLog,
	}
	rt.trayAvailable.Store(trayAvailable)
	rt.setupMode.Store(opts.setup)

	var theApp *application.App
	update := updater.New(updater.Config{
		CurrentVersion: Version,
		Logger:         updateLog,
		Emit: func(state contract.UpdateState) {
			if theApp != nil {
				theApp.Event.Emit(contract.EventUpdateState, state)
			}
		},
	})
	rt.update = update
	autostart := services.Autostart{
		Enable: func() error {
			return theApp.Autostart.EnableWithOptions(application.AutostartOptions{
				Arguments: []string{"--hidden"},
			})
		},
		Disable:   func() error { return theApp.Autostart.Disable() },
		IsEnabled: func() (bool, error) { return theApp.Autostart.IsEnabled() },
	}
	deps := services.Deps{
		Client:            client,
		Bus:               bus,
		Settings:          st,
		Autostart:         autostart,
		Version:           Version,
		SetupMode:         opts.setup,
		TrayAvailable:     trayAvailable,
		InstallerDir:      opts.installerDir,
		SetupModeLive:     func() bool { return rt.setupMode.Load() },
		TrayAvailableLive: func() bool { return rt.trayAvailable.Load() },
		EnterApp:          func() error { return rt.enterApp() },
		Quit:              func() { rt.quit() },
		Restart: func(pid int, appPath string) error {
			if err := services.LaunchAfterExit(pid, appPath); err != nil {
				return err
			}
			// Quit without stopping the helper: the new helper started by
			// setup stays connected for the freshly launched GUI. A short
			// beat lets the green 100% success state register before closing.
			rt.restarting.Store(true)
			logging.Go(appLog, "restart-quit", func() {
				time.Sleep(400 * time.Millisecond)
				rt.quit()
			})
			return nil
		},
		SetAlwaysOnTop: func(on bool) {
			if rt.window != nil {
				rt.window.SetAlwaysOnTop(on)
			}
		},
		Update: update,
		Logger: appLog,
	}

	instanceMode := "app"
	url := "/"
	width, height := 520, 520
	title := "SenBoost"
	resizable := true
	singleData := map[string]string{"mode": instanceMode}
	singleExitCode := 0
	if opts.setup {
		instanceMode = "setup"
		url = "/setup.html"
		title = "SenBoost — установка"
		resizable = false
		singleData["mode"] = instanceMode
		// The unpacked installer payload sits next to this temporary setup
		// executable. Pass that directory to the running app so Update and
		// Reinstall replace the installed copy with these new files.
		if exe, err := os.Executable(); err == nil {
			singleData["payloadDir"] = filepath.Dir(exe)
		}
		if opts.installerDir != "" {
			singleData["installerDir"] = opts.installerDir
		}
		singleExitCode = setupHandoffExitCode
	} else {
		// Windows draws the native title bar inside the outer window: 560
		// outer gives the designed 520px client height. It is also the
		// minimum height at which Settings fits at 360px width.
		height = 560
	}

	setupService := services.NewSetupService(deps)
	rt.setupService = setupService

	singleInstance := &application.SingleInstanceOptions{
		UniqueID:       uniqueIDHome,
		AdditionalData: singleData,
		ExitCode:       singleExitCode,
		OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
			rt.handleSecondInstance(data)
		},
	}

	theApp = application.New(application.Options{
		Name:        "SenBoost",
		Description: "Обход блокировок поверх zapret",
		Services: []application.Service{
			application.NewService(services.NewEngineService(deps)),
			application.NewService(services.NewListsService(deps)),
			application.NewService(services.NewAppService(deps)),
			application.NewService(setupService),
			application.NewService(services.NewUpdateService(deps)),
			application.NewService(services.NewProbeService(deps)),
		},
		Assets: assets,
		Icon:   appIcon,
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
		},
		Linux: application.LinuxOptions{
			DisableQuitOnLastWindowClosed: true,
			ApplicationID:                 "com.senboost.app",
		},
		SingleInstance: singleInstance,
	})
	rt.app = theApp

	bus.SetEmitter(func(name string, data any) {
		defer logging.Recover("app", appLog)
		theApp.Event.Emit(name, data)
		appLog.Debug("ui event emitted", "event", name)
		switch name {
		case contract.EventEngineState:
			if status, ok := data.(contract.EngineStatus); ok {
				if rt.tray != nil {
					rt.tray.SetEngineRunning(status.State == contract.StateOn)
				}
			}
		case contract.EventProbeState:
			if state, ok := data.(contract.ProbeState); ok {
				rt.logProbeState(appLog, state)
			}
		}
	})

	minWidth, minHeight := 360, 560
	if opts.setup {
		minWidth, minHeight = width, height
	}
	windowOptions := application.WebviewWindowOptions{
		Title:            title,
		Width:            width,
		Height:           height,
		MinWidth:         minWidth,
		MinHeight:        minHeight,
		DisableResize:    !resizable,
		BackgroundColour: application.NewRGB(250, 246, 240),
		/* Linux keeps the native GTK frame; right after the window exists its
		   default title bar is swapped for a GtkHeaderBar with the app icon
		   (linux_header_linux.go). Windows and macOS use the native frame
		   as-is. */
		URL:    url,
		Hidden: opts.hidden && trayAvailable,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 42,
			TitleBar:                application.MacTitleBarHiddenInset,
			Backdrop:                application.MacBackdropNormal,
		},
	}
	rt.window = theApp.Window.NewWithOptions(windowOptions)
	if goruntime.GOOS == "linux" {
		// Native GtkHeaderBar with the app icon; it runs on the GTK main
		// thread via InvokeSync and waits for the loop, so a failure only
		// leaves the default GTK title bar in place.
		logging.Go(appLog, "linux-header-bar", func() {
			if err := installLinuxHeaderBar(); err != nil {
				appLog.Warn("linux header bar failed", "error", err)
			}
		})
	}
	rt.window.RegisterHook(wailsevents.Common.WindowClosing, func(event *application.WindowEvent) {
		defer logging.Recover("app", appLog)
		if rt.forceQuit.Load() {
			return
		}
		if rt.settings.GetCloseToTray() && rt.trayAvailable.Load() {
			event.Cancel()
			rt.window.Hide()
			return
		}
		event.Cancel()
		go rt.quit()
	})

	if trayAvailable {
		rt.tray = tray.New(theApp, tray.Callbacks{
			ToggleWindow: rt.toggleWindow,
			ToggleEngine: rt.toggleEngine,
			Quit:         rt.quit,
		})
		if rt.tray == nil {
			// The desktop advertised a tray but Wails could not create it.
			rt.trayAvailable.Store(false)
			deps.TrayAvailable = false
			appLog.Warn("tray unavailable: creation failed", "hidden", opts.hidden)
			if opts.hidden {
				rt.window.Show()
			}
		} else {
			appLog.Info("tray created")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	rt.ctx = ctx
	rt.cancel = cancel
	if !opts.setup {
		client.Start(ctx)
	}
	theApp.OnShutdown(func() {
		defer logging.Recover("app", appLog)
		appLog.Info("app shutting down", "restarting", rt.restarting.Load())
		rt.forceQuit.Store(true)
		cancel()
		// On update/reinstall the freshly installed helper must stay up (and
		// already has the right binaries); only a real quit stops it.
		if !rt.restarting.Load() {
			client.SetSpawnEnabled(false)
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			client.ShutdownIfConnected(shutdownCtx)
			shutdownCancel()
		}
		client.Close()
		if rt.tray != nil {
			rt.tray.Destroy()
		}
	})

	// Seed the UI with a first status snapshot as soon as the helper answers,
	// then apply the preferences of the old Electron build exactly once.
	if !opts.setup {
		logging.Go(appLog, "startup-seed", func() {
			time.Sleep(300 * time.Millisecond)
			deadline := time.Now().Add(10 * time.Second)
			for {
				diag := client.Diagnostics(context.Background())
				if diag.Link.Connected {
					bus.SetState(diag.Status)
					bus.SeedLogs(diag.Logs)
					bus.EmitLink(diag.Link)
					break
				}
				if time.Now().After(deadline) {
					appLog.Warn("helper did not answer; migration postponed")
					return
				}
				time.Sleep(250 * time.Millisecond)
			}
			if !hasLegacy {
				return
			}
			mctx, mcancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer mcancel()
			if err := migrate.ApplyHelper(mctx, client, legacy); err != nil {
				appLog.Warn("migrate helper settings", "error", err)
				return
			}
			if err := migrate.Mark(appdir.StateDir(), legacy, migrate.Source()); err != nil {
				appLog.Warn("write migration marker", "error", err)
				return
			}
			appLog.Info("imported settings from legacy app", "source", migrate.Source())
		})

		// One quiet update check per launch in normal app mode; manual checks
		// and downloads/installs are driven from Settings. The short beat lets
		// the window and webview come up first.
		rt.startUpdateCheck()
	}

	return theApp.Run()
}

// startUpdateCheck runs one quiet update check in the background. A normal
// launch calls it once after the window comes up; a setup window calls it
// when it becomes the main app (EnterApp), because setup mode skips the
// launch check and the version card would otherwise stay on «Проверяем
// обновления…» with no way to start a check.
func (r *runtime) startUpdateCheck() {
	u := r.update
	if u == nil {
		return
	}
	logging.Go(r.log.Logger, "update-check", func() {
		time.Sleep(500 * time.Millisecond)
		u.Check(context.Background())
	})
}

// logProbeState writes probe status transitions (start, done, cancelled,
// error) to the application log with the best strategy, applied flag,
// duration and per-result errors. Intermediate running snapshots are ignored.
func (r *runtime) logProbeState(appLog *slog.Logger, state contract.ProbeState) {
	r.probeLogMu.Lock()
	prev := r.lastProbeState
	r.lastProbeState = state.Status
	r.probeLogMu.Unlock()
	if prev == state.Status {
		return
	}
	switch state.Status {
	case contract.ProbeRunning:
		appLog.Info("probe started", "total", state.Total, "checkTotal", state.CheckTotal, "wasRunning", state.WasRunning)
	case contract.ProbeDone:
		attrs := []any{
			"best", state.BestStrategyID, "bestName", state.BestName, "applied", state.Applied,
			"completed", state.Completed, "total", state.Total,
			"duration", probeDurationSeconds(state.StartedAt, state.FinishedAt),
			"message", state.Message,
		}
		if state.Error != "" {
			attrs = append(attrs, "error", state.Error)
		}
		if state.Error != "" || state.BestStrategyID == "" {
			appLog.Warn("probe finished", attrs...)
		} else {
			appLog.Info("probe finished", attrs...)
		}
		for _, result := range state.Results {
			if result.Error != "" {
				appLog.Warn("probe strategy failed", "strategy", result.StrategyID, "name", result.Name,
					"error", result.Error, "started", result.Started, "score", result.Score, "total", result.Total)
			}
		}
	case contract.ProbeCancelled:
		appLog.Info("probe cancelled", "completed", state.Completed, "total", state.Total,
			"duration", probeDurationSeconds(state.StartedAt, state.FinishedAt), "error", state.Error)
	case contract.ProbeError:
		appLog.Error("probe failed", "error", state.Error, "message", state.Message,
			"completed", state.Completed, "total", state.Total)
	}
}

// probeDurationSeconds renders the run duration from probe snapshot timestamps.
func probeDurationSeconds(started, finished *time.Time) time.Duration {
	if started == nil || finished == nil {
		return 0
	}
	if d := finished.Sub(*started); d > 0 {
		return d.Round(time.Millisecond)
	}
	return 0
}

// enterApp hands the standalone setup window over to the main app without
// reopening it: connect the installed helper, bring up the tray and release
// the setup window geometry.
func (r *runtime) enterApp() error {
	r.enterMu.Lock()
	defer r.enterMu.Unlock()
	if !r.setupMode.Load() {
		return nil
	}
	if r.ctx == nil || r.client == nil {
		return errors.New("соединение со службой недоступно")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err := r.client.Ensure(ctx)
	cancel()
	if err != nil {
		return fmt.Errorf("служба SenBoost не отвечает: %w", err)
	}
	r.client.Start(r.ctx)

	if r.trayCapable && r.tray == nil && r.app != nil {
		r.tray = tray.New(r.app, tray.Callbacks{
			ToggleWindow: r.toggleWindow,
			ToggleEngine: r.toggleEngine,
			Quit:         r.quit,
		})
		if r.tray != nil {
			r.trayAvailable.Store(true)
			r.log.Logger.Info("tray created after setup")
		}
	}

	r.setupMode.Store(false)
	if r.window != nil {
		r.window.SetTitle("SenBoost")
		updateLinuxHeaderTitle("SenBoost")
		r.window.SetResizable(true)
		r.window.SetMinSize(360, 560)
		r.window.SetSize(520, 560)
	}
	// Setup mode never ran the launch update check; a freshly installed app
	// would otherwise sit on the version card's initial «Проверяем
	// обновления…» forever because no check was ever started.
	r.startUpdateCheck()
	r.log.Logger.Info("setup window switched to the main app")
	return nil
}

func (r *runtime) showWindow() {
	if r.window == nil {
		return
	}
	r.window.Show()
	r.window.Restore()
	activateApplication()
	r.window.Focus()
	// On Windows SetForegroundWindow from a background process is ignored;
	// force the running window to the front so launching setup while the app
	// is open actually raises it.
	forceWindowForeground(r.window)
}

// handleSecondInstance focuses the running window. When the second process is
// the installer and the first window is already the app, it switches that
// window into setup/maintenance mode instead of opening a competing window.
func (r *runtime) handleSecondInstance(data application.SecondInstanceData) {
	defer logging.Recover("app", r.log.Logger)
	r.log.Logger.Info("second instance launch", "args", strings.Join(data.Args, " "),
		"mode", data.AdditionalData["mode"])
	r.showWindow()
	if r.setupMode.Load() || r.app == nil {
		return
	}
	setupRequest := data.AdditionalData["mode"] == "setup"
	if !setupRequest {
		for i, arg := range data.Args {
			if i == 0 {
				continue
			}
			if arg == "--setup" || arg == "-setup" {
				setupRequest = true
				break
			}
		}
	}
	if setupRequest {
		payloadDir := data.AdditionalData["payloadDir"]
		if payloadDir == "" && len(data.Args) > 0 {
			if exe, err := filepath.Abs(data.Args[0]); err == nil {
				payloadDir = filepath.Dir(exe)
			}
		}
		if payloadDir != "" && r.setupService != nil {
			if err := r.setupService.SetPayloadDir(payloadDir); err != nil {
				r.log.Logger.Warn("setup payload rejected", "path", payloadDir, "error", err)
			} else {
				r.log.Logger.Info("setup payload ready", "path", payloadDir)
			}
		}
		// The installer's folder (Downloads etc.) for a first-install log.
		installerDir := data.AdditionalData["installerDir"]
		if installerDir == "" {
			installerDir = installerDirFromArgs(data.Args)
		}
		if installerDir != "" && r.setupService != nil {
			r.setupService.SetInstallerDir(installerDir)
		}
		r.log.Logger.Info("switching the running app to setup mode")
		r.app.Event.Emit(contract.EventOpenSetup)
	}
}

// installerDirFromArgs extracts --installer-dir from a second instance's
// command line, either "--installer-dir DIR" or "--installer-dir=DIR".
func installerDirFromArgs(args []string) string {
	for i, arg := range args {
		if i == 0 {
			continue
		}
		switch {
		case arg == "--installer-dir" || arg == "-installer-dir":
			if i+1 < len(args) {
				return args[i+1]
			}
		case strings.HasPrefix(arg, "--installer-dir="):
			return strings.TrimPrefix(arg, "--installer-dir=")
		case strings.HasPrefix(arg, "-installer-dir="):
			return strings.TrimPrefix(arg, "-installer-dir=")
		}
	}
	return ""
}

func (r *runtime) toggleWindow() {
	if r.window == nil {
		return
	}
	if r.window.IsVisible() && r.window.IsFocused() {
		r.window.Hide()
		return
	}
	r.showWindow()
}

func (r *runtime) toggleEngine() {
	logging.Go(r.log.Logger, "tray-toggle-engine", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		status, _, err := r.client.Status(ctx)
		if err != nil {
			r.log.Logger.Warn("tray toggle: helper status failed", "error", err)
			return
		}
		if status.State == contract.StateOn {
			if _, err := r.client.Down(ctx); err != nil {
				r.log.Logger.Warn("tray toggle: engine stop failed", "error", err)
			}
			return
		}
		if _, err := r.client.Up(ctx, ""); err != nil {
			r.log.Logger.Warn("tray toggle: engine start failed", "error", err)
		}
	})
}

func (r *runtime) quit() {
	if r.log != nil {
		r.log.Logger.Info("quit requested", "restarting", r.restarting.Load())
	}
	r.forceQuit.Store(true)
	if r.app != nil {
		r.app.Quit()
	}
}
