//go:build !windows

package setup

import "os/exec"

func hideConsole(*exec.Cmd) {}
