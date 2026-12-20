//go:build windows

package server

import "net"

// authorize is a no-op on Windows: the named pipe security descriptor already
// grants access to SYSTEM, Administrators and the user running the helper.
func authorize(net.Conn) error { return nil }
