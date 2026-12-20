//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// closeRunningInstance terminates the installed app that is still running from
// an older release. Older builds do not understand the payload handoff and
// keep reinstalling their own files, so a legacy setup opens its own window
// and stops that process before replacing the files it is running from.
// The Wails single-instance hidden window identifies the exact PID, avoiding
// the temporary setup process which has the same executable name.
func closeRunningInstance() error {
	class, err := windows.UTF16PtrFromString("wails-app-" + uniqueIDHome + "-sic")
	if err != nil {
		return err
	}
	hwnd := w32.FindWindowW(class, nil)
	if hwnd == 0 {
		return nil
	}
	_, pid := w32.GetWindowThreadProcessId(hwnd)
	if pid == 0 || pid == os.Getpid() {
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// The old app may have exited between finding the window and opening it.
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return nil
		}
		return fmt.Errorf("открыть запущенный SenBoost: %w", err)
	}
	defer windows.CloseHandle(handle)

	_ = windows.TerminateProcess(handle, 0)
	event, err := windows.WaitForSingleObject(handle, 5000)
	if err != nil {
		return fmt.Errorf("ожидание закрытия SenBoost: %w", err)
	}
	if event != 0 {
		return errors.New("не удалось закрыть запущенный SenBoost")
	}
	return nil
}
