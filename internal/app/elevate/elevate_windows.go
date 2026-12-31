//go:build windows

package elevate

import (
	"errors"
	"fmt"
	"strings"
	"syscall"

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
	if err := windows.ShellExecute(0, verb, file, argPtr, nil, windows.SW_HIDE); err != nil {
		// ShellExecute only reports launch failures (canceled UAC, missing
		// helper, blocked by policy); the helper's own errors arrive later
		// through the progress file and installer.log. Make the launch code
		// legible: "exit status 1" alone says nothing.
		var errno syscall.Errno
		if errors.As(err, &errno) {
			switch errno {
			case 1223: // ERROR_CANCELLED
				return fmt.Errorf("UAC отменён пользователем (код 1223)")
			case 2: // ERROR_FILE_NOT_FOUND
				return fmt.Errorf("файл не найден: %s (код 2)", helperPath)
			case 3: // ERROR_PATH_NOT_FOUND
				return fmt.Errorf("путь не найден: %s (код 3)", helperPath)
			case 5: // ERROR_ACCESS_DENIED
				return fmt.Errorf("доступ запрещён (код 5)")
			}
			return fmt.Errorf("%w (код %d)", err, uint32(errno))
		}
		return err
	}
	return nil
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
