package services

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
)

// InstallerLogName is the persistent installer log kept next to the setup
// file on a first install and in the install target afterwards. It is the
// same file the NSIS SFX bootstrap and the elevated helper append to; the GUI
// adds timestamped "[app]" lines for the stages before the elevated helper
// runs (and for the final result), so a setup that fails before (or without)
// the helper still leaves a trace.
const InstallerLogName = "installer.log"

// appendInstallerLog appends one "[app]" line to <target>/installer.log and
// mirrors it to the temp diagnostic log.
func appendInstallerLog(target, format string, args ...any) {
	appendInstallerLogTo(target, format, args...)
}

// appendInstallerLogTo appends one "<RFC3339> [app] <line>" entry to
// <logDir>/installer.log when logDir is non-empty and mirrors it to the stable
// temp diagnostic log (appdir.InstallerDiagLogPath), creating missing
// directories and files when possible. An empty logDir means temp diagnostic
// log only (uninstall).
//
// It is strictly best-effort: every error is ignored so a missing, read-only
// or nonsense target can never fail setup, removal or a service command — and
// the temp copy still carries the line when the primary log cannot be written.
func appendInstallerLogTo(logDir, format string, args ...any) {
	line := time.Now().Format(time.RFC3339) + " [app] " + fmt.Sprintf(format, args...) + "\n"
	if logDir != "" {
		appendLogFile(filepath.Join(logDir, InstallerLogName), line)
	}
	appendLogFile(appdir.InstallerDiagLogPath(), line)
}

// appendLogFile appends one line to path, creating parent directories and the
// file when possible. Errors are ignored on purpose.
func appendLogFile(path, line string) {
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	_, _ = file.WriteString(line)
}

// logOrNone renders an optional value for the installer log.
func logOrNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}
