// Package elevate starts the helper setup with administrator privileges. The
// GUI itself always runs as the invoking user.
package elevate

// Run executes the helper installer through the platform elevation mechanism.
// It returns when the elevated process has been started (Windows) or has
// finished (macOS/Linux).
func Run(helperPath string, args []string) error {
	return run(helperPath, args)
}
