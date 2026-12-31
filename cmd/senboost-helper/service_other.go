//go:build !windows

package main

import (
	"errors"

	"github.com/maeneko/senboost/internal/logging"
)

// runService exists only on Windows: elsewhere the helper runs as a plain
// child process of the GUI.
func runService([]string, *logging.Logger) error {
	return errors.New("служба поддерживается только в Windows")
}
