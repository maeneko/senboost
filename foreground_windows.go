//go:build windows

package main

import (
	goruntime "runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

var (
	user32DLL                    = windows.NewLazySystemDLL("user32.dll")
	procAttachThreadInput        = user32DLL.NewProc("AttachThreadInput")
	procAllowSetForegroundWindow = user32DLL.NewProc("AllowSetForegroundWindow")
)

// grantForegroundToRunningInstance lets the already running app take the
// foreground when this second process was started by the user (the installer
// or an app shortcut). Without it Windows only flashes the taskbar button and
// leaves the existing window behind others. Wails creates the single-instance
// hidden window under "wails-app-<UniqueID>-sic".
func grantForegroundToRunningInstance() {
	class, err := windows.UTF16PtrFromString("wails-app-" + uniqueIDHome + "-sic")
	if err != nil {
		return
	}
	hwnd := w32.FindWindowW(class, nil)
	if hwnd == 0 {
		return
	}
	_, pid := w32.GetWindowThreadProcessId(hwnd)
	if pid == 0 {
		return
	}
	_, _, _ = procAllowSetForegroundWindow.Call(uintptr(pid))
}

// forceWindowForeground raises the window above other windows even when
// Windows refuses ordinary foreground activation to a background process.
func forceWindowForeground(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	raw := win.NativeWindow()
	if raw == nil {
		return
	}
	hwnd := w32.HWND(uintptr(raw))
	if hwnd == 0 {
		return
	}

	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()

	foreground := w32.GetForegroundWindow()
	if foreground != 0 && foreground != hwnd {
		current := w32.GetCurrentThreadId()
		fgThread, _ := w32.GetWindowThreadProcessId(foreground)
		if fgThread != 0 && fgThread != current {
			attached, _, _ := procAttachThreadInput.Call(uintptr(current), uintptr(fgThread), 1)
			if attached != 0 {
				defer procAttachThreadInput.Call(uintptr(current), uintptr(fgThread), 0)
			}
		}
	}

	wasTopmost := uint32(w32.GetWindowLongPtr(hwnd, w32.GWL_EXSTYLE))&w32.WS_EX_TOPMOST != 0

	w32.ShowWindow(hwnd, w32.SW_RESTORE)
	w32.BringWindowToTop(hwnd)
	w32.SetForegroundWindow(hwnd)

	// Even if keyboard activation is denied, briefly pinning the window as
	// topmost leaves it visibly above the others. Restore the previous level
	// afterwards so the window is not permanently pinned.
	if !wasTopmost {
		w32.SetWindowPos(hwnd, w32.HWND_TOPMOST, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_SHOWWINDOW)
		w32.SetWindowPos(hwnd, w32.HWND_NOTOPMOST, 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_SHOWWINDOW)
	}
}
