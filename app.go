package main

import (
	"context"
	"log"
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
	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
)

// Version is the application version reported to the UI and installer.
const Version = "1.0.0"

// UniqueIDs for single-instance detection.
const (
	uniqueIDHome  = "com.senboost.app"
	uniqueIDSetup = "com.senboost.setup"
)

func init() {
	application.RegisterEvent[contract.EngineStatus](contract.EventEngineState)
	application.RegisterEvent[contract.LogBatch](contract.EventEngineLog)
	application.RegisterEvent[contract.ListsChanged](contract.EventListsChanged)
	application.RegisterEvent[contract.LinkState](contract.EventHelperLink)
	application.RegisterEvent[contract.SetupProgress](contract.EventSetupProgress)
}

type runOptions struct {
	hidden bool
	setup  bool
}

type runtime struct {
	app      *application.App
	window   *application.WebviewWindow
	tray     *tray.Tray
	client   *helperclient.Client
	bus      *events.Bus
	settings *settings.Store

	trayAvailable bool
	forceQuit     atomic.Bool
}

// run builds and runs the Wails application. It blocks until the app exits.
func run(assets application.AssetOptions, opts runOptions) error {
	if err := appdir.EnsureStateDir(); err != nil {
		log.Printf("senboost: cannot create state dir: %v", err)
	}
	st, err := settings.Open(appdir.UISettingsPath())
	if err != nil {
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
				log.Printf("senboost: migrate ui settings: %v", err)
			}
			if !legacy.HasHelperFields() {
				if err := migrate.Mark(appdir.StateDir(), legacy, migrate.Source()); err != nil {
					log.Printf("senboost: write migration marker: %v", err)
				} else {
					hasLegacy = false
				}
			}
		}
	}

	bus := events.New()
	client := helperclient.New(appdir.SocketAddress())
	client.OnPush(bus.HandlePush)
	client.OnLink(bus.EmitLink)

	trayAvailable := tray.Available() && !opts.setup
	log.Printf("senboost: hidden=%v setup=%v tray=%v", opts.hidden, opts.setup, trayAvailable)

	rt := &runtime{
		client:        client,
		bus:           bus,
		settings:      st,
		trayAvailable: trayAvailable,
	}

	var theApp *application.App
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
		Client:        client,
		Bus:           bus,
		Settings:      st,
		Autostart:     autostart,
		Version:       Version,
		SetupMode:     opts.setup,
		TrayAvailable: trayAvailable,
		Quit:          func() { rt.quit() },
	}

	uniqueID := uniqueIDHome
	url := "/"
	width, height := 520, 520
	title := "SenBoost"
	resizable := true
	if opts.setup {
		uniqueID = uniqueIDSetup
		url = "/setup.html"
		width, height = 420, 300
		title = "SenBoost — установка"
		resizable = false
	}

	theApp = application.New(application.Options{
		Name:        "SenBoost",
		Description: "Обход блокировок поверх zapret",
		Services: []application.Service{
			application.NewService(services.NewEngineService(deps)),
			application.NewService(services.NewListsService(deps)),
			application.NewService(services.NewAppService(deps)),
			application.NewService(services.NewSetupService(deps)),
		},
		Assets: assets,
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
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: uniqueID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				rt.showWindow()
			},
		},
	})
	rt.app = theApp

	bus.SetEmitter(func(name string, data any) {
		theApp.Event.Emit(name, data)
		if name == contract.EventEngineState {
			if status, ok := data.(contract.EngineStatus); ok {
				if rt.tray != nil {
					rt.tray.SetEngineRunning(status.State == contract.StateOn)
				}
			}
		}
	})

	minWidth, minHeight := 360, 470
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
		URL:              url,
		Hidden:           opts.hidden && trayAvailable,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 42,
			TitleBar:                application.MacTitleBarHiddenInset,
			Backdrop:                application.MacBackdropNormal,
		},
	}
	rt.window = theApp.Window.NewWithOptions(windowOptions)
	rt.window.RegisterHook(wailsevents.Common.WindowClosing, func(event *application.WindowEvent) {
		if rt.forceQuit.Load() {
			return
		}
		if rt.settings.GetCloseToTray() && rt.trayAvailable {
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
			rt.trayAvailable = false
			deps.TrayAvailable = false
			if opts.hidden {
				rt.window.Show()
			}
		} else {
			log.Printf("senboost: tray created")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	if !opts.setup {
		client.Start(ctx)
	}
	theApp.OnShutdown(func() {
		rt.forceQuit.Store(true)
		cancel()
		client.Close()
		if rt.tray != nil {
			rt.tray.Destroy()
		}
	})

	// Seed the UI with a first status snapshot as soon as the helper answers,
	// then apply the preferences of the old Electron build exactly once.
	if !opts.setup {
		go func() {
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
					log.Printf("senboost: helper did not answer, migration postponed")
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
				log.Printf("senboost: migrate helper settings: %v", err)
				return
			}
			if err := migrate.Mark(appdir.StateDir(), legacy, migrate.Source()); err != nil {
				log.Printf("senboost: write migration marker: %v", err)
				return
			}
			log.Printf("senboost: imported settings from %s", migrate.Source())
		}()
	}

	return theApp.Run()
}

func (r *runtime) showWindow() {
	if r.window == nil {
		return
	}
	r.window.Show()
	r.window.Restore()
	activateApplication()
	r.window.Focus()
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		status, _, err := r.client.Status(ctx)
		if err != nil {
			return
		}
		if status.State == contract.StateOn {
			_, _ = r.client.Down(ctx)
			return
		}
		_, _ = r.client.Up(ctx, "")
	}()
}

func (r *runtime) quit() {
	r.forceQuit.Store(true)
	if r.app != nil {
		r.app.Quit()
	}
}
