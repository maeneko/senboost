//go:build !linux

package main

// Linux only: the GTK header bar with the app icon (linux_header_linux.go).
// Windows and macOS keep their native title bars untouched.

func installLinuxHeaderBar() error  { return nil }
func updateLinuxHeaderTitle(string) {}
