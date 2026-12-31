// Package appdir resolves the shared on-disk locations used by the GUI and the
// helper. Both processes must agree on the state directory, the helper socket
// and the socket address, so the logic lives in one dependency-free package.
package appdir

import (
	"os"
	"path/filepath"
	"runtime"
)

// EnvStateDir overrides the state directory. It is the development escape
// hatch used by tests, scripts and CI.
const EnvStateDir = "SENBOOST_STATE_DIR"

// EnvSocket overrides the helper socket / pipe address.
const EnvSocket = "SENBOOST_HELPER_SOCKET"

// EnvZapret2Dir overrides the zapret2 asset root. It is the development escape
// hatch for running the Windows engine against a checkout.
const EnvZapret2Dir = "SENBOOST_ZAPRET2_DIR"

// EnvInstallerDiagLog overrides InstallerDiagLogPath. It is the development and
// test escape hatch that keeps tests from writing the real temp diagnostic log.
const EnvInstallerDiagLog = "SENBOOST_INSTALLER_DIAG_LOG"

// EnvLogDir overrides LogDir. It is the development and test escape hatch that
// keeps tests and CI from writing the real application log files.
const EnvLogDir = "SENBOOST_LOG_DIR"

// InstallerDiagLogName is the file name of the temp diagnostic copy of the
// installer log, mirrored by the Windows SFX bootstrap, the GUI and the
// elevated helper. The NSIS SFX appends to "$TEMP\SenBoost-installer.log",
// which is the same file for the same user.
const InstallerDiagLogName = "SenBoost-installer.log"

// StateDir returns the helper state directory:
//
//	macOS:   ~/Library/Application Support/SenBoost
//	Windows: %ProgramData%\SenBoost
//	Linux:   /var/lib/senboost for root, $XDG_DATA_HOME/senboost otherwise
//
// SENBOOST_STATE_DIR always wins.
func StateDir() string {
	if dir := os.Getenv(EnvStateDir); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "SenBoost")
	case "windows":
		if programData := os.Getenv("ProgramData"); programData != "" {
			return filepath.Join(programData, "SenBoost")
		}
		return filepath.Join(home, "AppData", "Local", "SenBoost")
	default:
		if os.Geteuid() == 0 {
			return "/var/lib/senboost"
		}
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			return filepath.Join(xdg, "senboost")
		}
		return filepath.Join(home, ".local", "share", "senboost")
	}
}

// UIDir returns the directory holding ui.json. The GUI configuration lives
// next to the helper state so one override (SENBOOST_STATE_DIR) moves both.
func UIDir() string {
	return StateDir()
}

// ListsDir is the subdirectory containing user list overrides.
func ListsDir() string {
	return filepath.Join(StateDir(), "lists")
}

// EngineConfigPath is the helper's engine.json path.
func EngineConfigPath() string {
	return filepath.Join(StateDir(), "engine.json")
}

// PipeUserSIDPath is the file holding the SID of the desktop user that
// installed the Windows helper service. The service runs as LocalSystem, so
// its own token would only grant SYSTEM access; it reads this SID to admit
// the installing user's GUI to its named pipe.
func PipeUserSIDPath() string {
	return filepath.Join(StateDir(), "pipe-user.sid")
}

// LogDir returns the directory holding the persistent application logs
// (app.log for the GUI, helper.log for the helper):
//
//	macOS:   ~/Library/Application Support/SenBoost/logs
//	Linux:   /var/lib/senboost/logs for root, $XDG_DATA_HOME/senboost/logs otherwise
//	Windows: %ProgramData%\SenBoost\logs when writable, otherwise
//	         %LOCALAPPDATA%\SenBoost\logs
//
// SENBOOST_LOG_DIR always wins.
func LogDir() string {
	if dir := os.Getenv(EnvLogDir); dir != "" {
		return dir
	}
	stateLogs := filepath.Join(StateDir(), "logs")
	if runtime.GOOS == "windows" {
		if logDirWritable(stateLogs) {
			return stateLogs
		}
		return fallbackWindowsLogDir()
	}
	return stateLogs
}

// logDirWritable reports whether dir can be created (when missing) and a new
// file can be created inside it. The probe file is removed immediately.
func logDirWritable(dir string) bool {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false
	}
	file, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return false
	}
	name := file.Name()
	_ = file.Close()
	_ = os.Remove(name)
	return true
}

// fallbackWindowsLogDir is the per-user log directory used when
// %ProgramData%\SenBoost\logs is not writable (for example when the GUI runs
// without administrator rights and the service owns a restricted state dir).
func fallbackWindowsLogDir() string {
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			local = cache
		}
	}
	if local == "" {
		if home, err := os.UserHomeDir(); err == nil {
			local = filepath.Join(home, "AppData", "Local")
		}
	}
	if local == "" {
		return filepath.Join(StateDir(), "logs")
	}
	return filepath.Join(local, "SenBoost", "logs")
}

// InstallerDiagLogPath returns the stable temp diagnostic copy of the
// installer log: <temp>/SenBoost-installer.log. It sits in the temp root, not
// in a temp subfolder the installer removes on a clean exit, so diagnostics
// survive even when the target installer.log cannot be written or the
// installer fails before a target exists. SENBOOST_INSTALLER_DIAG_LOG wins.
func InstallerDiagLogPath() string {
	if path := os.Getenv(EnvInstallerDiagLog); path != "" {
		return path
	}
	return filepath.Join(os.TempDir(), InstallerDiagLogName)
}

// Zapret2Dir is the engine asset root: bin/winws2.exe, lua/ and lists/ for the
// Windows winws2 engine, or nfqws, bin/ and lists/ for the Linux nfqws engine.
// Setup copies resources/zapret2 into this directory; SENBOOST_ZAPRET2_DIR
// points at a checkout during development.
func Zapret2Dir() string {
	if dir := os.Getenv(EnvZapret2Dir); dir != "" {
		return dir
	}
	// Installed helpers live in <install>/bin, with the engine in
	// <install>/zapret2; prefer that copy over the machine-wide state dir when
	// the user picked a custom install folder.
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, candidate := range []string{
			filepath.Join(dir, "..", "zapret2"),
			filepath.Join(dir, "zapret2"),
		} {
			for _, marker := range []string{
				filepath.Join("bin", "winws2.exe"),
				"nfqws",
			} {
				if info, err := os.Stat(filepath.Join(candidate, marker)); err == nil && !info.IsDir() {
					return candidate
				}
			}
		}
	}
	return filepath.Join(StateDir(), "zapret2")
}

// UISettingsPath is the GUI's ui.json path.
func UISettingsPath() string {
	return filepath.Join(UIDir(), "ui.json")
}

// SocketAddress returns the helper socket address: a filesystem socket on
// unix and a named pipe on Windows. SENBOOST_HELPER_SOCKET wins.
func SocketAddress() string {
	if addr := os.Getenv(EnvSocket); addr != "" {
		return addr
	}
	if runtime.GOOS == "windows" {
		return `\\.\pipe\senboost-helper`
	}
	return filepath.Join(StateDir(), "helper.sock")
}

// EnsureStateDir creates the state directory with user-only permissions.
func EnsureStateDir() error {
	return os.MkdirAll(StateDir(), 0o700)
}
