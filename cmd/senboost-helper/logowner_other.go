//go:build !linux

package main

// chownHelperLogToStateDir is a no-op outside Linux: the Windows service runs
// as LocalSystem and writes its own state directory, and macOS has no service
// registration here.
func chownHelperLogToStateDir(string) {}
