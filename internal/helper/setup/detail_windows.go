//go:build windows

package setup

import "golang.org/x/sys/windows"

// isElevated reports whether the current process token is elevated (UAC).
func isElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
