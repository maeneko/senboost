// Package services exposes the Wails-bound service surface. It is the only
// GUI package that the frontend calls through generated bindings.
package services

import (
	"github.com/maeneko/senboost/internal/app/events"
	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/app/settings"
	"github.com/maeneko/senboost/internal/app/updater"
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
	// InstallerDir is the folder the setup file was launched from (e.g.
	// Downloads, from the SFX's --installer-dir). A first install writes
	// installer.log there instead of into the fresh install target.
	InstallerDir string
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
	// Update is the in-app updater shared by the startup check and the
	// settings screen.
	Update *updater.Updater
}
