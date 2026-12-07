//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa

#import <Cocoa/Cocoa.h>

static void senboostActivate() {
	[[NSRunningApplication currentApplication] activateWithOptions:NSApplicationActivateAllWindows];
}
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

func activateApplication() {
	application.InvokeSync(func() {
		C.senboostActivate()
	})
}
