// Package services exposes the Wails-bound service surface. It is the only
// GUI package that the frontend calls through generated bindings.
package services

import (
	"github.com/maeneko/senboost/internal/app/events"
	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/app/settings"
)

// Autostart is the GUI login-item controller, implemented in app.go on top of
// application.AutostartManager.
type Autostart struct {
	Enable    func() error
	Disable   func() error
	IsEnabled func() (bool, error)
}

// Deps is shared by all service instances.
type Deps struct {
	Client        *helperclient.Client
	Bus           *events.Bus
	Settings      *settings.Store
	Autostart     Autostart
	Version       string
	SetupMode     bool
	TrayAvailable bool
	// LegacySetup marks a standalone setup window opened next to an older
	// installation (installed version differs from this build). It runs
	// without taking the single-instance lock, closes the old app before
	// installing, and hands over to a freshly launched installed app.
	LegacySetup bool
	// CloseRunningApp stops the older running SenBoost app in legacy setup
	// mode; nil or non-legacy mode is a no-op.
	CloseRunningApp func() error
	// Live versions let an in-place setup process flip into the main app
	// without recreating the services.
	SetupModeLive     func() bool
	TrayAvailableLive func() bool
	EnterApp          func() error
	Quit              func()
	// Restart launches a fresh copy of the installed app once this process
	// (pid) exits and quits this window without stopping the running helper.
	Restart func(pid int, appPath string) error
	// SetAlwaysOnTop raises or lowers the application window; setup keeps it
	// on top while an install, update or reinstall is in progress.
	SetAlwaysOnTop func(bool)
}
