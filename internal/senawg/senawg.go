// Package senawg detects an active SenAWG VPN tunnel so SenBoost can refuse
// to start a second DPI-bypass engine next to it. Both the GUI (proactive
// conflict hint) and the helper (start preflight) use the same check.
//
// Only the tunnel counts: an open SenAWG window with the VPN switched off
// must not block SenBoost. Each OS is probed for what SenAWG leaves behind
// only while the tunnel is up: the tunnel service on Windows, the senawg0
// interface on Linux, and the amneziawg-go daemon on macOS.
package senawg

import (
	"os"
	"strings"
)

const (
	// windowsTunnelServiceName is how SenAWG's Windows helper registers the
	// tunnel service. helper/paths_windows.go sets tunnelName = "SenAWG" and
	// services.ServiceNameOfTunnel prefixes "AmneziaWGTunnel$". The service
	// exists and runs only while the tunnel is connecting or connected; the
	// teardown removes it, and an open SenAWG window does not register it.
	windowsTunnelServiceName = "AmneziaWGTunnel$SenAWG"

	// linuxTunnelInterface is the TUN interface created by SenAWG's Linux
	// helper (helper/paths_linux.go tunnelName = "senawg0") only while the
	// tunnel is up.
	linuxTunnelInterface = "senawg0"

	// tunnelDaemonName is the userspace daemon SenAWG's macOS helper runs via
	// awg.sh while a tunnel is up (helper/tunnel_darwin.go, tunnelName
	// "amneziawg-go"). SenAWG.app and its helper processes stay alive when
	// the VPN is disconnected.
	tunnelDaemonName = "amneziawg-go"
)

// Running reports whether a SenAWG VPN tunnel is currently active.
// SENBOOST_SENAWG_RUNNING=1/0 is a development/test override.
func Running() bool {
	switch os.Getenv("SENBOOST_SENAWG_RUNNING") {
	case "1":
		return true
	case "0":
		return false
	}
	return scan()
}

// hasTunnelDaemon reports whether any line of `ps -axo comm=` names the
// amneziawg-go tunnel daemon.
func hasTunnelDaemon(psOutput string) bool {
	for _, line := range strings.Split(psOutput, "\n") {
		if isTunnelDaemon(line) {
			return true
		}
	}
	return false
}

// isTunnelDaemon matches only the amneziawg-go daemon, whether ps prints the
// bare name or the full executable path. SenAWG.app and its helper processes
// (SenAWG, awg-helper, awg.sh) are deliberately left out: an open window with
// the VPN off must not look like an active tunnel.
func isTunnelDaemon(comm string) bool {
	comm = strings.Trim(strings.TrimSpace(comm), `"`)
	if fields := strings.Fields(comm); len(fields) > 0 {
		comm = fields[0]
	}
	comm = strings.Trim(comm, `"`)
	if i := strings.LastIndexAny(comm, `/\`); i >= 0 {
		comm = comm[i+1:]
	}
	return strings.ToLower(strings.TrimSpace(comm)) == tunnelDaemonName
}
