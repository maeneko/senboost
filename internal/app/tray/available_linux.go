//go:build linux

package tray

import "github.com/godbus/dbus/v5"

// Available reports whether the desktop exposes a StatusNotifierWatcher. On
// minimal desktops (no tray host) the app must show the window instead.
func Available() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	var hasOwner bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.kde.StatusNotifierWatcher").Store(&hasOwner); err != nil {
		return false
	}
	return hasOwner
}
