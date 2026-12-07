// Package tray builds the SenBoost system tray. On Linux the tray is only
// created when a StatusNotifierWatcher is present; callers must treat a nil
// *Tray as "no tray" and fall back to the window.
package tray

import (
	_ "embed"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed trayicon.png
var trayIcon []byte

// Callbacks are the actions exposed by the tray menu.
type Callbacks struct {
	ToggleWindow func()
	ToggleEngine func()
	Quit         func()
}

// Tray wraps the Wails system tray and keeps its menu labels in sync.
type Tray struct {
	tray      *application.SystemTray
	toggle    *application.MenuItem
	callbacks Callbacks

	mu      sync.Mutex
	running bool
}

// New creates the tray, or returns nil when the platform has no usable tray.
func New(app *application.App, callbacks Callbacks) *Tray {
	if !Available() {
		return nil
	}

	menu := application.NewMenu()
	menu.Add("Показать/скрыть окно").OnClick(func(*application.Context) {
		if callbacks.ToggleWindow != nil {
			callbacks.ToggleWindow()
		}
	})
	menu.AddSeparator()
	toggle := menu.Add("Включить движок").OnClick(func(*application.Context) {
		if callbacks.ToggleEngine != nil {
			callbacks.ToggleEngine()
		}
	})
	menu.AddSeparator()
	menu.Add("Выйти").OnClick(func(*application.Context) {
		if callbacks.Quit != nil {
			callbacks.Quit()
		}
	})

	tray := app.SystemTray.New()
	tray.SetTooltip("SenBoost")
	tray.SetIcon(trayIcon)
	tray.SetMenu(menu)
	tray.OnClick(func() {
		if callbacks.ToggleWindow != nil {
			callbacks.ToggleWindow()
		}
	})

	return &Tray{tray: tray, toggle: toggle, callbacks: callbacks}
}

// SetEngineRunning updates the engine menu item label.
func (t *Tray) SetEngineRunning(running bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.running == running {
		t.mu.Unlock()
		return
	}
	t.running = running
	t.mu.Unlock()
	if running {
		t.toggle.SetLabel("Выключить движок")
	} else {
		t.toggle.SetLabel("Включить движок")
	}
}

// Destroy removes the tray.
func (t *Tray) Destroy() {
	if t == nil {
		return
	}
	t.tray.Destroy()
}
