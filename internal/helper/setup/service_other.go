//go:build !windows

package setup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// writeServiceStub writes the platform service definition into the target and
// optionally activates it when an explicit env flag is set. Activation is
// deliberately off by default: the skeleton must be testable without root.
func writeServiceStub(target, helperPath string, log logFn) (path string, live bool, err error) {
	if log == nil {
		log = noLogf
	}
	switch runtime.GOOS {
	case "darwin":
		dir := filepath.Join(target, "launchd")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, err
		}
		path = filepath.Join(dir, "com.senboost.helper.plist")
		content := launchDaemonPlist(helperPath)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", false, err
		}
		if os.Getenv("SENBOOST_ENABLE_LAUNCHD") == "1" {
			if err := activateDarwinService(path); err != nil {
				log("service stub: launchd activation failed: %v", err)
				return path, false, err
			}
			log("service stub: launchd plist written and activated: %s (live=true)", path)
			return path, true, nil
		}
		log("service stub: launchd plist written: %s (live=false, SENBOOST_ENABLE_LAUNCHD not set)", path)
		return path, false, nil

	default:
		dir := filepath.Join(target, "systemd")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", false, err
		}
		path = filepath.Join(dir, "senboost-helper.service")
		content := fmt.Sprintf(`[Unit]
Description=SenBoost privileged helper
After=network.target

[Service]
Type=simple
ExecStart=%s serve --engine=auto
Restart=on-failure
RestartSec=2

[Install]
WantedBy=multi-user.target
`, helperPath)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", false, err
		}
		if os.Getenv("SENBOOST_ENABLE_SYSTEMD") == "1" {
			dst := "/etc/systemd/system/senboost-helper.service"
			if err := copyFileAtomic(path, dst, 0o644); err != nil {
				log("service stub: systemd copy failed: %v", err)
				return path, false, err
			}
			if err := exec.Command("systemctl", "daemon-reload").Run(); err != nil {
				log("service stub: systemctl daemon-reload failed: %v", err)
				return path, false, err
			}
			if err := exec.Command("systemctl", "enable", "--now", "senboost-helper.service").Run(); err != nil {
				log("service stub: systemctl enable --now failed: %v", err)
				return path, false, err
			}
			log("service stub: systemd unit written and enabled: %s (live=true)", path)
			return path, true, nil
		}
		log("service stub: systemd unit written: %s (live=false, SENBOOST_ENABLE_SYSTEMD not set)", path)
		return path, false, nil
	}
}

func unregisterService(_ string, log logFn) error {
	if log == nil {
		log = noLogf
	}
	switch runtime.GOOS {
	case "darwin":
		if os.Getenv("SENBOOST_ENABLE_LAUNCHD") != "1" {
			log("service unregister: skipped (no launchd service registered by setup, SENBOOST_ENABLE_LAUNCHD not set)")
			return nil
		}
		_ = exec.Command("launchctl", "bootout", "system/com.senboost.helper").Run()
		err := os.Remove("/Library/LaunchDaemons/com.senboost.helper.plist")
		if err != nil && !os.IsNotExist(err) {
			log("service unregister: remove launchd plist failed: %v", err)
		} else {
			log("service unregister: launchd service booted out and plist removed")
		}
		return err
	default:
		if os.Getenv("SENBOOST_ENABLE_SYSTEMD") != "1" {
			log("service unregister: skipped (no systemd unit registered by setup, SENBOOST_ENABLE_SYSTEMD not set)")
			return nil
		}
		_ = exec.Command("systemctl", "disable", "--now", "senboost-helper.service").Run()
		_ = os.Remove("/etc/systemd/system/senboost-helper.service")
		_ = exec.Command("systemctl", "daemon-reload").Run()
		log("service unregister: systemd unit disabled and removed")
		return nil
	}
}

// StartInstalledService is a Windows-only feature: elsewhere the GUI spawns
// the helper directly without an elevation prompt.
func StartInstalledService() error {
	return ErrServiceNotInstalled
}

// ServiceInstalled reports whether the Windows helper service is registered.
// Other platforms have no SCM service, so it is always false.
func ServiceInstalled() bool { return false }

// InstallService registers only the Windows helper service; unsupported here.
func InstallService(_ string, rep *Reporter) error {
	reporterLog(rep)("service install: unsupported on %s", runtime.GOOS)
	return ErrServiceUnsupported
}

// RemoveService unregisters only the Windows helper service; unsupported here.
func RemoveService(_ string, rep *Reporter) error {
	reporterLog(rep)("service remove: unsupported on %s", runtime.GOOS)
	return ErrServiceUnsupported
}

// EnableService turns the Windows helper service on; unsupported here.
func EnableService(_ string, rep *Reporter) error {
	reporterLog(rep)("service enable: unsupported on %s", runtime.GOOS)
	return ErrServiceUnsupported
}

// DisableService turns the Windows helper service off; unsupported here.
func DisableService(_ string, rep *Reporter) error {
	reporterLog(rep)("service disable: unsupported on %s", runtime.GOOS)
	return ErrServiceUnsupported
}
