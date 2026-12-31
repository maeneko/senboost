package main

import (
	"embed"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/logging"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	hidden := flag.Bool("hidden", false, "start in the tray without showing the window")
	setup := flag.Bool("setup", false, "run the standalone installer window")
	installerDir := flag.String("installer-dir", "", "folder holding the setup file; a first install writes installer.log there")
	version := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *version {
		fmt.Println(Version)
		return
	}

	opts := runOptions{hidden: *hidden, setup: *setup, installerDir: *installerDir}

	// The app log is opened before anything else (the Wails app included) so
	// startup failures are traceable even on Windows where a GUI has no
	// console. Existing log.Printf calls are redirected into the same file.
	logger := openAppLogger(opts)
	defer logger.Close()
	logging.InstallStdLog(logger.Logger)
	defer logging.RecoverFatal("app", logger.Logger)

	assetOptions := application.AssetOptions{
		Handler: application.AssetFileServerFS(assets),
	}
	// A second launch (for example the installer while the app is open) hands
	// over to the running window; let that window come to the foreground.
	grantForegroundToRunningInstance()
	if err := run(assetOptions, opts, logger); err != nil {
		logger.Error("app exited with error", "error", err)
		fmt.Fprintln(os.Stderr, "senboost:", err)
		_ = logger.Close()
		os.Exit(1)
	}
}

// openAppLogger opens logs/app.log and writes the session header line. It
// mirrors every line to stderr so development runs in a terminal stay visible;
// in the packaged Windows GUI stderr simply goes nowhere. The returned logger
// is always usable: when the file cannot be opened the error is warned once
// and logging falls back to stderr.
func openAppLogger(opts runOptions) *logging.Logger {
	logger, err := logging.Open(logging.Options{
		Dir:       appdir.LogDir(),
		FileName:  "app",
		Component: "app",
		Mirror:    os.Stderr,
	})
	if err != nil {
		logger.Warn("app log file unavailable; logging to stderr fallback", "error", err)
	}
	mode := "app"
	if opts.setup {
		mode = "setup"
	}
	logging.SessionHeader(logger.Logger, Version, mode,
		"args", strings.Join(os.Args[1:], " "),
		"setup", opts.setup,
		"hidden", opts.hidden,
		"installerDir", opts.installerDir,
		"logFile", logger.Path(),
	)
	return logger
}
