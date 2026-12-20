//go:build windows

package setup

import (
	"fmt"
	"os"
	"os/exec"
	"time"
)

// replaceFile moves a finished temporary file over its destination. Windows
// refuses to replace an executable that is currently running (the GUI updating
// itself or a helper about to be stopped), but it allows the loaded file to be
// renamed. Move the old file aside, put the new one in its place, and let a
// background retry delete the renamed old copy once the process exits.
func replaceFile(src, dst string) error {
	firstErr := os.Rename(src, dst)
	if firstErr == nil {
		return nil
	}
	backup := fmt.Sprintf("%s.old-%d", dst, time.Now().UnixNano())
	if err := os.Rename(dst, backup); err != nil {
		return firstErr
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(backup, dst)
		return err
	}
	if err := os.Remove(backup); err == nil {
		return nil
	}
	scheduleWindowsDeleteFile(backup)
	return nil
}

// scheduleWindowsDeleteFile removes a file in the background, retrying while
// the old process still holds it open (up to five minutes, like the uninstall
// cleanup script). The PowerShell script removes itself afterwards.
func scheduleWindowsDeleteFile(path string) {
	if _, err := os.Stat(path); err != nil {
		return
	}
	tmp, err := os.CreateTemp("", "senboost-delete-*.ps1")
	if err != nil {
		return
	}
	name := tmp.Name()
	script := "\ufeff$ErrorActionPreference = 'SilentlyContinue'\r\n" +
		"Set-Location -LiteralPath $env:TEMP\r\n" +
		fmt.Sprintf("$p = %s\r\n", psQuote(path)) +
		"for ($i = 0; $i -lt 600; $i++) {\r\n" +
		"  if (-not (Test-Path -LiteralPath $p)) { break }\r\n" +
		"  Remove-Item -LiteralPath $p -Force -ErrorAction SilentlyContinue\r\n" +
		"  if (-not (Test-Path -LiteralPath $p)) { break }\r\n" +
		"  Start-Sleep -Milliseconds 500\r\n" +
		"}\r\n" +
		"Remove-Item -LiteralPath $MyInvocation.MyCommand.Path -Force -ErrorAction SilentlyContinue\r\n"
	if _, err := tmp.WriteString(script); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return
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
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(name)
		return
	}
	go func() {
		_ = cmd.Wait()
		_ = os.Remove(name)
	}()
}
