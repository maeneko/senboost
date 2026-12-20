package services

// AppService exposes app-level metadata and preferences.
type AppService struct {
	deps Deps
}

// NewAppService creates the app service.
func NewAppService(deps Deps) *AppService { return &AppService{deps: deps} }

// Version returns the GUI version.
func (s *AppService) Version() string { return s.deps.Version }

// GetCloseToTray reports whether closing the window should hide it.
func (s *AppService) GetCloseToTray() bool {
	return s.deps.Settings.GetCloseToTray()
}

// SetCloseToTray persists the close-to-tray preference.
func (s *AppService) SetCloseToTray(enabled bool) error {
	return s.deps.Settings.SetCloseToTray(enabled)
}

// GetLaunchAtLogin reports whether the GUI is registered as a login item.
func (s *AppService) GetLaunchAtLogin() (bool, error) {
	return s.deps.Autostart.IsEnabled()
}

// SetLaunchAtLogin registers or removes the GUI login item. The login item
// always starts hidden in the tray.
func (s *AppService) SetLaunchAtLogin(enabled bool) error {
	if enabled {
		return s.deps.Autostart.Enable()
	}
	return s.deps.Autostart.Disable()
}

// TrayAvailable reports whether the tray exists on this desktop.
func (s *AppService) TrayAvailable() (available bool) {
	if s.deps.TrayAvailableLive != nil {
		return s.deps.TrayAvailableLive()
	}
	return s.deps.TrayAvailable
}

// SetupMode reports whether the app runs as the standalone installer.
func (s *AppService) SetupMode() (setup bool) {
	if s.deps.SetupModeLive != nil {
		return s.deps.SetupModeLive()
	}
	return s.deps.SetupMode
}

// Quit exits the application (used by the UI if needed).
func (s *AppService) Quit() {
	if s.deps.Quit != nil {
		s.deps.Quit()
	}
}
