//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// grantForegroundToRunningInstance is Windows-only: on other platforms the
// desktop activates the running application by itself or through the native
// activateApplication helper.
func grantForegroundToRunningInstance() {}

// forceWindowForeground is a no-op where the platform's own activation call
// already raises the window (macOS uses activateApplication).
func forceWindowForeground(*application.WebviewWindow) {}
