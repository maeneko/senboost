//go:build linux

package senawg

import "net"

// scan reports whether SenAWG's tunnel interface exists and is up. SenAWG's
// Linux helper creates the interface only while the tunnel is connected, so an
// open SenAWG window with the VPN off leaves no interface behind.
func scan() bool {
	iface, err := net.InterfaceByName(linuxTunnelInterface)
	if err != nil {
		return false
	}
	return iface.Flags&net.FlagUp != 0
}
