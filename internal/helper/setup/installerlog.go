package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
)

// InstallerLogName is the persistent installer log kept in the install target
// next to install.json. It survives uninstall on purpose: after a failed or
// surprising removal it is the only record of what the elevated helper did.
const InstallerLogName = "installer.log"

// InstallerLog is an append-only, mutex-serialized log for installer sessions.
// Every line goes to the target log <targetDir>/installer.log and to the
// stable temp diagnostic mirror appdir.InstallerDiagLogPath(), so diagnostics
// survive even when the target log cannot be written (ProgramData ACLs on
// update, unwritable/custom target, remove without an installation). Logging
// is strictly diagnostics: a broken log must never fail the setup, remove or
// service command that is being logged.
type InstallerLog struct {
	mu   sync.Mutex
	file *os.File
	path string

	diag     *os.File
	diagPath string
}

// OpenInstallerLog opens the installer logs: the target log
// <targetDir>/installer.log and the temp diagnostic mirror
// appdir.InstallerDiagLogPath().
//
// With create=true (the setup command) targetDir is created when missing,
// since a fresh install starts before the directory exists. With create=false
// (remove and the service-only commands) a missing targetDir does not create
// anything: the log then writes to the temp mirror only (Path() == "").
//
// The temp mirror is always attempted best-effort. The result is:
//   - a log writing to every file that opened (target only, temp only, or
//     both), with a nil error;
//   - (nil, err) when the target log was requested and failed AND the temp
//     mirror failed too: the caller warns once and the command runs without a
//     log;
//   - (nil, nil) when no target log was needed (create=false, targetDir
//     missing) and the temp mirror failed as well.
func OpenInstallerLog(targetDir string, create bool) (*InstallerLog, error) {
	log := &InstallerLog{}
	var targetErr error
	if targetDir != "" {
		open := true
		if create {
			if err := os.MkdirAll(targetDir, 0o755); err != nil {
				targetErr = err
				open = false
			}
		} else if info, err := os.Stat(targetDir); err != nil || !info.IsDir() {
			open = false
		}
		if open {
			path := filepath.Join(targetDir, InstallerLogName)
			file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				targetErr = err
			} else {
				log.file = file
				log.path = path
			}
		}
	}

	if diagPath := appdir.InstallerDiagLogPath(); diagPath != "" {
		if file, err := os.OpenFile(diagPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			log.diag = file
			log.diagPath = diagPath
		}
	}

	if log.file != nil || log.diag != nil {
		if targetErr != nil && log.diag != nil {
			// Say in the temp copy why the target log is missing.
			_ = log.writeLine(time.Now().Format(time.RFC3339) +
				" target installer.log unavailable (" + targetDir + "): " + targetErr.Error() + "\n")
		}
		return log, nil
	}
	if targetErr != nil {
		return nil, targetErr
	}
	return nil, nil
}

// Path returns the target log file path ("" when only the temp mirror is
// open, or for a nil log).
func (l *InstallerLog) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// DiagPath returns the temp diagnostic mirror path ("" when it could not be
// opened, or for a nil log).
func (l *InstallerLog) DiagPath() string {
	if l == nil {
		return ""
	}
	return l.diagPath
}

// Info appends one timestamped line: "<RFC3339> <message>\n" to every open
// log file. A nil log and write failures are ignored.
func (l *InstallerLog) Info(format string, args ...any) {
	_ = l.writeLine(time.Now().Format(time.RFC3339) + " " + fmt.Sprintf(format, args...) + "\n")
}

// Logf is an alias of Info for callers that think in terms of "log a line".
func (l *InstallerLog) Logf(format string, args ...any) {
	l.Info(format, args...)
}

// writeLine appends one complete line to every open log file. A failure on
// one file never prevents the other from being written; the first error is
// returned so the Reporter can warn once about a broken log without ever
// failing setup.
func (l *InstallerLog) writeLine(line string) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var firstErr error
	if l.file != nil {
		if _, err := l.file.WriteString(line); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if l.diag != nil {
		if _, err := l.diag.WriteString(line); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close closes both log files. Safe on a nil log and safe to call twice.
func (l *InstallerLog) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var firstErr error
	if l.file != nil {
		if err := l.file.Close(); err != nil {
			firstErr = err
		}
		l.file = nil
	}
	if l.diag != nil {
		if err := l.diag.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		l.diag = nil
	}
	return firstErr
}
