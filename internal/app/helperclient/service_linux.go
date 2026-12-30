//go:build linux

package helperclient

import (
	"os/exec"
	"strings"
)

// systemdHelperUnit is the unit installed by `senboost-helper setup` on Linux.
const systemdHelperUnit = "senboost-helper.service"

// serviceOwnsPipe reports whether the systemd helper unit is running or in a
// transitional state. While it is, the GUI must not spawn an unprivileged
// console helper: it would grab the socket first and the unit would then flap
// trying to bind it. A missing unit, an inactive/failed unit or a machine
// without systemctl falls back to the classic console helper spawn.
func serviceOwnsPipe() bool {
	out, _ := exec.Command("systemctl", "is-active", systemdHelperUnit).Output()
	switch strings.TrimSpace(string(out)) {
	case "active", "activating", "deactivating", "reloading":
		return true
	default:
		return false
	}
}
