//go:build linux

package setup

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// desktopPrefix is the system prefix the desktop integration writes into.
const desktopPrefix = "/usr"

// installDesktopIntegration writes the .desktop entry and icons so GNOME and
// other launchers show the SenBoost icon for the installed app. Best-effort:
// failures are logged (the install continues) because the app still runs
// without them. Disabled together with the service integration in tests via
// SENBOOST_SETUP_NO_SERVICE=1.
func installDesktopIntegration(target, assetsDir string, log logFn) {
	if log == nil {
		log = noLogf
	}
	if serviceDisabled() {
		log("desktop integration: skipped (%s=1)", EnvSetupNoService)
		return
	}
	appPath := filepath.Join(target, "bin", "senboost")
	iconsDir := filepath.Join(assetsDir, "icons")
	count, err := installDesktopFiles(desktopPrefix, appPath, iconsDir)
	if err != nil {
		log("desktop integration: failed: %v (ignored)", err)
		return
	}
	log("desktop integration: wrote %s and %d icon(s) from %s", filepath.Join(desktopPrefix, "share", "applications", DesktopFileName), count, iconsDir)
	refreshDesktopCaches(log)
}

// removeDesktopIntegration undoes installDesktopIntegration; absent files are
// ignored.
func removeDesktopIntegration(log logFn) {
	if log == nil {
		log = noLogf
	}
	if serviceDisabled() {
		log("desktop integration: skipped (%s=1)", EnvSetupNoService)
		return
	}
	removeDesktopFiles(desktopPrefix)
	log("desktop integration: removed %s and icons", DesktopFileName)
	refreshDesktopCaches(log)
}

// refreshDesktopCaches asks the desktop tools to pick up the change; they
// are optional and missing ones are ignored.
func refreshDesktopCaches(log logFn) {
	run := func(name string, args ...string) {
		if _, err := exec.LookPath(name); err != nil {
			return
		}
		if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
			log("desktop integration: %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
		}
	}
	run("update-desktop-database", "-q", "/usr/share/applications")
	run("gtk-update-icon-cache", "-q", "-t", "-f", "/usr/share/icons/hicolor")
}
