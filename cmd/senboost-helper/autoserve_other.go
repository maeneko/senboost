//go:build !windows

package main

// serveInstalledHelper is Windows-only: elsewhere the GUI spawns the helper
// directly without an elevation prompt.
func serveInstalledHelper(string) error { return nil }
