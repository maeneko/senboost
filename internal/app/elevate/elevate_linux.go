//go:build linux

package elevate

import (
	"fmt"
	"os/exec"
	"strings"
)

// run asks polkit (pkexec) to run the helper as root. pkexec returns the
// helper's own exit status, but the helper's error text goes to stderr —
// collect it so the caller's log and the setup screen show why it failed
// instead of a bare "exit status 1".
func run(helperPath string, args []string) error {
	all := append([]string{helperPath}, args...)
	out, err := exec.Command("pkexec", all...).CombinedOutput()
	if err == nil {
		return nil
	}
	if msg := strings.TrimSpace(string(out)); msg != "" {
		const max = 600
		if len(msg) > max {
			msg = msg[len(msg)-max:]
		}
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}
