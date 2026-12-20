// Package senawg detects a running SenAWG application so SenBoost can refuse
// to start a second DPI-bypass engine next to it. Both the GUI (proactive
// conflict hint) and the helper (start preflight) use the same process scan.
package senawg

import (
	"os"
	"strings"
)

// Running reports whether a SenAWG process is currently alive.
// SENBOOST_SENAWG_RUNNING=1/0 is a development/test override.
func Running() bool {
	switch os.Getenv("SENBOOST_SENAWG_RUNNING") {
	case "1":
		return true
	case "0":
		return false
	}
	return scan()
}

// isProcessName matches the SenAWG application and its Electron helper
// processes, while leaving unrelated names such as SenBoost or senawgish out.
func isProcessName(name string) bool {
	name = strings.Trim(strings.TrimSpace(name), `"`)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimSuffix(name, ".exe")
	if name == "senawg" {
		return true
	}
	if !strings.HasPrefix(name, "senawg") || len(name) == len("senawg") {
		return false
	}
	switch name[len("senawg")] {
	case ' ', '-', '_':
		return true
	}
	return false
}
