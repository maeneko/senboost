//go:build !windows

package setup

import "os"

// isElevated reports whether the process runs as root (the Unix analogue of
// an elevated Windows token).
func isElevated() bool {
	return os.Geteuid() == 0
}
