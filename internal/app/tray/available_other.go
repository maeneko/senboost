//go:build !linux

package tray

// Available reports whether the platform has a usable tray. macOS and Windows
// both do.
func Available() bool { return true }
