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
	Quit          func()
}
