//go:build !windows && !linux

package senawg

import (
	"os/exec"
	"strings"
)

func scan() bool {
	out, err := exec.Command("ps", "-axo", "comm=").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if isProcessName(line) {
			return true
		}
	}
	return false
}
