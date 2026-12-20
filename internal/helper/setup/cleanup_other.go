//go:build !windows

package setup

// cleanupBypassProcesses is a no-op outside Windows: winws/WinDivert only
// exist there, and Linux/macOS removal is handled by the helper lifecycle.
func cleanupBypassProcesses() error { return nil }
