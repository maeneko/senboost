package services

import "strings"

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
	log := s.deps.log("app")
	var err error
	if enabled {
		err = s.deps.Autostart.Enable()
	} else {
		err = s.deps.Autostart.Disable()
	}
	if err != nil {
		log.Error("launch at login change failed", "enabled", enabled, "error", err)
		return err
	}
	log.Info("launch at login changed", "enabled", enabled)
	return nil
}

// ReportClientError records a browser-side error in the application log under
// the [ui] component: uncaught window errors, unhandled promise rejections and
// React render errors reported by the CrashScreen boundary. source names the
// origin, message is the error text and details carries the location/stack.
// Empty fields are tolerated and the method never panics. Sources containing
// "warn" are recorded at WARN, everything else at ERROR.
func (s *AppService) ReportClientError(source string, message string, details string) {
	source = strings.TrimSpace(source)
	message = strings.TrimSpace(message)
	details = strings.TrimSpace(details)
	if source == "" {
		source = "ui"
	}
	if message == "" {
		message = "unknown UI error"
	}
	attrs := []any{"source", source}
	if details != "" {
		attrs = append(attrs, "details", details)
	}
	log := s.deps.log("ui")
	if strings.Contains(strings.ToLower(source), "warn") {
		log.Warn(message, attrs...)
		return
	}
	log.Error(message, attrs...)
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
