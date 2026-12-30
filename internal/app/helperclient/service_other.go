//go:build !windows && !linux

package helperclient

// serviceOwnsPipe is always false outside Windows and Linux: there is no
// service manager used by setup and the helper is spawned directly.
func serviceOwnsPipe() bool { return false }
