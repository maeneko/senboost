//go:build !windows

package main

import "errors"

// runService exists only on Windows: elsewhere the helper runs as a plain
// child process of the GUI.
func runService([]string) error {
	return errors.New("служба поддерживается только в Windows")
}
