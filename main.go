package main

import (
	"embed"
	"flag"
	"fmt"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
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

	assetOptions := application.AssetOptions{
		Handler: application.AssetFileServerFS(assets),
	}
	// A second launch (for example the installer while the app is open) hands
	// over to the running window; let that window come to the foreground.
	grantForegroundToRunningInstance()
	if err := run(assetOptions, runOptions{hidden: *hidden, setup: *setup, installerDir: *installerDir}); err != nil {
		log.Fatal(err)
	}
}
