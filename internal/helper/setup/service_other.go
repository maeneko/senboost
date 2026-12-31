//go:build !windows

package setup

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/maeneko/senboost/internal/appdir"
)

// systemdUnitPath is where the Linux helper service is registered.
const systemdUnitPath = "/etc/systemd/system/senboost-helper.service"

// writeServiceStub writes the platform service definition into the target and
// activates it. On Linux the systemd unit is registered for real and runs the
// helper as the installing user with only the network capabilities needed for
// nftables and nfqws. On macOS the launchd daemon stays behind an explicit env
// flag so the skeleton remains testable without root.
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
		stateDir, userName := linuxServiceIdentity()
		content := systemdUnit(helperPath, stateDir, userName)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return "", false, err
		}
		log("service systemd: unit written: %s (user=%s stateDir=%s)", path, orRoot(userName), orDash(stateDir))
		if serviceDisabled() {
			log("service systemd: skipped activation (%s=1)", EnvSetupNoService)
			return path, false, nil
		}
		if err := copyFileAtomic(path, systemdUnitPath, 0o644); err != nil {
			log("service systemd: copy to %s failed: %v", systemdUnitPath, err)
			return path, false, err
		}
		if out, err := exec.Command("systemctl", "daemon-reload").CombinedOutput(); err != nil {
			log("service systemd: systemctl daemon-reload failed: %v %s", err, strings.TrimSpace(string(out)))
			return path, false, fmt.Errorf("systemctl daemon-reload: %w", err)
		}
		if out, err := exec.Command("systemctl", "enable", "--now", "senboost-helper.service").CombinedOutput(); err != nil {
			log("service systemd: systemctl enable --now failed: %v %s", err, strings.TrimSpace(string(out)))
			return path, false, fmt.Errorf("systemctl enable --now senboost-helper.service: %w", err)
		}
		log("service systemd: enabled and started: %s (live=true)", systemdUnitPath)
		return path, true, nil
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
		if serviceDisabled() {
			log("service unregister: skipped (%s=1)", EnvSetupNoService)
			return nil
		}
		if out, err := exec.Command("systemctl", "disable", "--now", "senboost-helper.service").CombinedOutput(); err != nil {
			log("service unregister: systemctl disable --now: %v %s", err, strings.TrimSpace(string(out)))
		}
		if err := os.Remove(systemdUnitPath); err != nil && !os.IsNotExist(err) {
			log("service unregister: remove %s failed: %v", systemdUnitPath, err)
		}
		_ = exec.Command("systemctl", "daemon-reload").Run()
		log("service unregister: systemd unit disabled and removed")
		return nil
	}
}

// systemdUnit renders the helper's systemd unit. Empty userName means the
// service runs as root (no User= line); stateDir is passed through
// SENBOOST_STATE_DIR so the helper serves the same socket and engine.json the
// GUI uses. AmbientCapabilities give nft and nfqws the network rights they
// need without running the whole helper as root.
func systemdUnit(helperPath, stateDir, userName string) string {
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=SenBoost privileged helper\nAfter=network.target\n")
	// Never give up restarting: a failed start limit would leave the unit
	// dead while the GUI waits for its socket.
	b.WriteString("StartLimitIntervalSec=0\n")
	if stateDir != "" {
		// At boot the state dir may live on another mount (encrypted /home):
		// wait for it instead of binding the socket in a placeholder dir.
		fmt.Fprintf(&b, "RequiresMountsFor=%s\n", systemdQuote(stateDir))
	}
	b.WriteString("\n[Service]\nType=simple\n")
	if userName != "" {
		fmt.Fprintf(&b, "User=%s\n", userName)
	}
	if stateDir != "" {
		fmt.Fprintf(&b, "Environment=%s\n", systemdQuote("SENBOOST_STATE_DIR="+stateDir))
	}
	// Tells the helper it is a system service so it refuses the GUI's
	// shutdown command; the app closing must not stop the bypass.
	fmt.Fprintf(&b, "Environment=%s=1\n", EnvHelperService)
	b.WriteString("AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW\n")
	b.WriteString("CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW\n")
	fmt.Fprintf(&b, "ExecStart=%s serve --engine=auto\n", systemdQuote(helperPath))
	b.WriteString("Restart=always\nRestartSec=2\n\n[Install]\nWantedBy=multi-user.target\n")
	return b.String()
}

// systemdQuote quotes a systemd word when it contains whitespace, quotes or
// backslashes.
func systemdQuote(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	escaped := strings.ReplaceAll(s, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// linuxServiceIdentity resolves the user the service should run as and the
// state directory it should serve. pkexec exports PKEXEC_UID for the elevated
// helper; SUDO_UID covers plain `sudo senboost-helper setup`; otherwise the
// owner of the state directory is used. When the caller did not pass
// --state-dir (root CLI run), the user's normal ~/.local/share/senboost is
// used and created/chowned to that user.
func linuxServiceIdentity() (stateDir, userName string) {
	stateDir = appdir.StateDir()
	explicit := os.Getenv(appdir.EnvStateDir) != ""
	uid := os.Getenv("PKEXEC_UID")
	if uid == "" {
		uid = os.Getenv("SUDO_UID")
	}
	if uid == "" && os.Geteuid() == 0 {
		if info, err := os.Stat(stateDir); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				uid = strconv.Itoa(int(st.Uid))
			}
		}
	}
	if uid == "" || uid == "0" {
		return stateDir, ""
	}
	u, err := user.LookupId(uid)
	if err != nil {
		return stateDir, ""
	}
	userName = u.Username
	if !explicit {
		stateDir = filepath.Join(u.HomeDir, ".local", "share", "senboost")
	}
	if os.Geteuid() == 0 && stateDir != "" {
		if mkErr := os.MkdirAll(stateDir, 0o700); mkErr == nil {
			if ruid, convErr := strconv.Atoi(u.Uid); convErr == nil {
				gid := ruid
				if g, gErr := strconv.Atoi(u.Gid); gErr == nil {
					gid = g
				}
				_ = os.Chown(stateDir, ruid, gid)
			}
		}
	}
	return stateDir, userName
}

func orRoot(userName string) string {
	if userName == "" {
		return "root"
	}
	return userName
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// StartInstalledService is a Windows-only feature: elsewhere the GUI spawns
// the helper directly (or connects to the systemd unit registered at install).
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
