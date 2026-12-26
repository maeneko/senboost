//go:build !windows && !linux

package senawg

import "os/exec"

// scan reports whether the amneziawg-go tunnel daemon is running. On macOS
// awg.sh starts it only while a tunnel is up, whereas SenAWG.app and its
// helper stay alive with the VPN disconnected.
func scan() bool {
	out, err := exec.Command("ps", "-axo", "comm=").Output()
	if err != nil {
		return false
	}
	return hasTunnelDaemon(string(out))
}
