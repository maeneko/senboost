//go:build linux

package elevate

import (
	"os/exec"
)

func run(helperPath string, args []string) error {
	all := append([]string{helperPath}, args...)
	return exec.Command("pkexec", all...).Run()
}
