//go:build darwin

package elevate

import (
	"fmt"
	"os/exec"
	"strings"
)

func run(helperPath string, args []string) error {
	command := shellQuote(helperPath)
	for _, arg := range args {
		command += " " + shellQuote(arg)
	}
	script := fmt.Sprintf("do shell script %s with administrator privileges", appleScriptQuote(command))
	return exec.Command("osascript", "-e", script).Run()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func appleScriptQuote(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}
