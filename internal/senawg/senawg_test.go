package senawg

import "testing"

func TestIsProcessName(t *testing.T) {
	matches := []string{
		"SenAWG",
		"senawg",
		"SenAWG.exe",
		"senawg.EXE",
		`C:\Program Files\SenAWG\SenAWG.exe`,
		"/Applications/SenAWG.app/Contents/MacOS/SenAWG",
		"SenAWG Helper.exe",
		"senawg-helper",
		"senawg_updater.exe",
		`"SenAWG.exe"`,
	}
	for _, name := range matches {
		if !isProcessName(name) {
			t.Fatalf("isProcessName(%q) = false, want true", name)
		}
	}
	nonMatches := []string{
		"",
		"SenBoost.exe",
		"senboost-helper.exe",
		"senawgish.exe",
		"my-senawg.exe",
		"electron.exe",
		"explorer.exe",
	}
	for _, name := range nonMatches {
		if isProcessName(name) {
			t.Fatalf("isProcessName(%q) = true, want false", name)
		}
	}
}

func TestRunningOverride(t *testing.T) {
	t.Setenv("SENBOOST_SENAWG_RUNNING", "1")
	if !Running() {
		t.Fatal("Running() = false with test override")
	}
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	if Running() {
		t.Fatal("Running() = true with test override off")
	}
}
