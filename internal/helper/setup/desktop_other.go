//go:build !linux

package setup

// Desktop integration is a Linux (XDG) concern; macOS and Windows ship icons
// with their app bundle or executable resources.
func installDesktopIntegration(string, string, logFn) {}
func removeDesktopIntegration(logFn)                  {}
