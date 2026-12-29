//go:build !windows

package setup

// cleanupBypassProcesses is a no-op outside Windows: winws/WinDivert only
// exist there, and Linux/macOS removal is handled by the helper lifecycle.
func cleanupBypassProcesses(log logFn) error {
	if log != nil {
		log("bypass cleanup: not applicable on this platform")
	}
	return nil
}
