//go:build windows

package elevate

import (
	"strings"

	"golang.org/x/sys/windows"
)

func run(helperPath string, args []string) error {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(helperPath)
	if err != nil {
		return err
	}
	argLine := quoteWindowsArgs(args)
	argPtr, err := windows.UTF16PtrFromString(argLine)
	if err != nil {
		return err
	}
	// The helper is a console binary: hide its window even though UAC still
	// prompts for elevation.
	return windows.ShellExecute(0, verb, file, argPtr, nil, windows.SW_HIDE)
}

func quoteWindowsArgs(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, quoteWindowsArg(arg))
	}
	return strings.Join(quoted, " ")
}

func quoteWindowsArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\"") {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range arg {
		switch r {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes*2+1))
			b.WriteRune(r)
			backslashes = 0
		default:
			b.WriteString(strings.Repeat(`\`, backslashes))
			backslashes = 0
			b.WriteRune(r)
		}
	}
	b.WriteString(strings.Repeat(`\`, backslashes*2))
	b.WriteByte('"')
	return b.String()
}
