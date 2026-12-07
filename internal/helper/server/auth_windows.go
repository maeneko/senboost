//go:build windows

package server

import "net"

// authorize is a no-op on Windows for the skeleton: named pipe instances use
// the default DACL, which only grants the creating user and administrators.
// A explicit SDDL is part of the privileged-helper hardening step.
func authorize(net.Conn) error { return nil }
