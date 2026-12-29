//go:build !windows

package helperclient

// serviceOwnsPipe is always false outside Windows: there is no SCM service
// and the helper is spawned directly.
func serviceOwnsPipe() bool { return false }
