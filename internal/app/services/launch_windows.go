//go:build windows

package services

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// launchDetached starts the installed GUI in its own process group without
// inheriting the setup window's console; the Wails binary is already a GUI
// subsystem executable, so the main window stays visible.
func launchDetached(path string) error {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// LaunchAfterExit starts appPath once the old process pid has exited, so the
// single-instance lock is free and the freshly replaced GUI binary loads.
func LaunchAfterExit(pid int, appPath string) error {
	tmp, err := os.CreateTemp("", "senboost-restart-*.ps1")
	if err != nil {
		return err
	}
	name := tmp.Name()
	psQuote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
	script := "\ufeff$ErrorActionPreference = 'SilentlyContinue'\r\n" +
		"Set-Location -LiteralPath $env:TEMP\r\n" +
		fmt.Sprintf("$old = Get-Process -Id %d -ErrorAction SilentlyContinue\r\n", pid) +
		"if ($old) { try { $old.WaitForExit(15000) | Out-Null } catch {} }\r\n" +
		fmt.Sprintf("Start-Process -FilePath %s -WorkingDirectory %s\r\n", psQuote(appPath), psQuote(filepath.Dir(appPath))) +
		"Remove-Item -LiteralPath $MyInvocation.MyCommand.Path -Force -ErrorAction SilentlyContinue\r\n"
	if _, err := tmp.WriteString(script); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-ExecutionPolicy", "Bypass",
		"-File", name,
	)
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return cmd.Process.Release()
}
