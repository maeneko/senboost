//go:build !windows

package setup

import "os"

// replaceFile atomically moves a finished temporary file over its destination.
// On Unix this works even when the destination is a running executable: the
// old inode stays alive for the process until it exits.
func replaceFile(src, dst string) error {
	return os.Rename(src, dst)
}
