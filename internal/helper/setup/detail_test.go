package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testBinaryNames() (app, helper string) {
	if runtime.GOOS == "windows" {
		return "senboost.exe", "senboost-helper.exe"
	}
	return "senboost", "senboost-helper"
}

func requireLogContains(t *testing.T, path string, wants ...string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	content := string(data)
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Fatalf("%s missing %q:\n%s", path, want, content)
		}
	}
	return content
}

func TestInstallLogsDetailedSteps(t *testing.T) {
	diag := isolateDiagLog(t)
	root := t.TempDir()
	target := filepath.Join(root, "SenBoost")

	appSource := filepath.Join(root, "senboost-app")
	if err := os.WriteFile(appSource, []byte("app-binary-bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	assets := filepath.Join(root, "assets")
	win := filepath.Join(assets, "zapret2", "win")
	if err := os.MkdirAll(filepath.Join(win, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(win, "bin", "winws2.exe"), []byte("winws2-payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "extra.txt"), []byte("extra-asset"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLogAt(target, target, "setup", true); err != nil {
		t.Fatalf("EnableInstallerLogAt() error: %v", err)
	}
	if _, err := Install(Options{Target: target, AppSource: appSource, AssetsDir: assets, Version: "test-1", Progress: rep}); err != nil {
		t.Fatalf("Install() error: %v", err)
	}
	// The second run sees the manifest written by the first one.
	if _, err := Install(Options{Target: target, AppSource: appSource, AssetsDir: assets, Version: "test-2", Progress: rep}); err != nil {
		t.Fatalf("second Install() error: %v", err)
	}
	if err := rep.Close(); err != nil {
		t.Fatal(err)
	}

	appName, helperName := testBinaryNames()
	appPath := filepath.Join(target, "bin", appName)
	helperPath := filepath.Join(target, "bin", helperName)
	appDigest, _, err := fileDigest(appPath)
	if err != nil {
		t.Fatal(err)
	}
	helperDigest, _, err := fileDigest(helperPath)
	if err != nil {
		t.Fatal(err)
	}

	targetLog := filepath.Join(target, InstallerLogName)
	for _, path := range []string{targetLog, diag} {
		wants := []string{
			"install start: host: os=" + runtime.GOOS + " arch=" + runtime.GOARCH + " version=",
			"elevated=",
			"install target: " + target + " exists=",
			"existing manifest: none",
			"existing manifest: version=test-1",
			"sources: helper=",
			"app=" + appSource,
			"assets=" + assets,
			"mkdir: " + target + " ok",
			"mkdir: " + filepath.Join(target, "bin") + " ok",
			"writable check: " + target + " ok",
			"copy app: " + appSource + " -> " + appPath + " bytes=",
			"app binary sha256=" + appDigest,
			"copy helper:",
			"helper binary sha256=" + helperDigest,
			"copy assets: " + assets + " -> " + filepath.Join(target, "assets") + " files=2 bytes=",
			"manifest: wrote " + filepath.Join(target, ManifestName),
			"version=test-2",
			"install finished: target=" + target + " version=test-2",
			"elapsed=",
		}
		if runtime.GOOS != "linux" {
			wants = append(wants,
				"copy zapret2: "+win+" -> "+filepath.Join(target, "zapret2")+" files=1 bytes=",
			)
		}
		requireLogContains(t, path, wants...)
	}
}

func TestInstallLogsFreshTargetWhenLoggingToInstallerDir(t *testing.T) {
	diag := isolateDiagLog(t)
	root := t.TempDir()
	installerDir := filepath.Join(root, "Downloads")
	if err := os.MkdirAll(installerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "ProgramData", "SenBoost")

	rep, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLogAt(installerDir, target, "setup", true); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(Options{Target: target, Version: "test", Progress: rep}); err != nil {
		t.Fatalf("Install() error: %v", err)
	}
	_ = rep.Close()

	installerLog := filepath.Join(installerDir, InstallerLogName)
	for _, path := range []string{installerLog, diag} {
		requireLogContains(t, path,
			"install target: "+target+" exists=false",
			"existing manifest: none",
			"install finished: target="+target+" version=test",
		)
	}
	if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
		t.Fatalf("first install wrote installer.log into the fresh target: %v", err)
	}
}

func TestRemoveLogsDetailedSteps(t *testing.T) {
	t.Run("kept unrelated file", func(t *testing.T) {
		diag := isolateDiagLog(t)
		target := filepath.Join(t.TempDir(), "SenBoost")
		if err := os.MkdirAll(filepath.Join(target, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "bin", "senboost-helper"), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, ManifestName), []byte(`{"version":"test-1"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, InstallerLogName), []byte("old log\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "unrelated.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}

		rep, err := NewReporter("")
		if err != nil {
			t.Fatal(err)
		}
		if err := rep.EnableInstallerLogAt("", target, "remove", false); err != nil {
			t.Fatalf("EnableInstallerLogAt() error: %v", err)
		}
		if err := Remove(Options{Target: target, Progress: rep}); err != nil {
			t.Fatalf("Remove() error: %v", err)
		}
		if err := rep.Close(); err != nil {
			t.Fatal(err)
		}

		requireLogContains(t, diag,
			"remove start: host: os="+runtime.GOOS,
			"remove target: "+target+" exists=true",
			"previous manifest: version=test-1",
			"remove path "+filepath.Join(target, "bin")+": removed",
			"remove path "+filepath.Join(target, "assets")+": not present",
			"remove manifest "+filepath.Join(target, ManifestName)+": removed",
			"old target installer.log "+filepath.Join(target, InstallerLogName)+": removed",
			"remove target dir "+target+": kept (1 entries: unrelated.txt)",
			"remove finished: target="+target,
			"elapsed=",
		)
		if _, err := os.Stat(filepath.Join(target, InstallerLogName)); !os.IsNotExist(err) {
			t.Fatalf("target installer.log was recreated by remove logging: %v", err)
		}
	})

	t.Run("empty target removed", func(t *testing.T) {
		diag := isolateDiagLog(t)
		target := filepath.Join(t.TempDir(), "SenBoost")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, ManifestName), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, InstallerLogName), []byte("old log\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		rep, err := NewReporter("")
		if err != nil {
			t.Fatal(err)
		}
		if err := rep.EnableInstallerLogAt("", target, "remove", false); err != nil {
			t.Fatal(err)
		}
		if err := Remove(Options{Target: target, Progress: rep}); err != nil {
			t.Fatalf("Remove() error: %v", err)
		}
		_ = rep.Close()
		requireLogContains(t, diag,
			"remove target dir "+target+": removed (was empty)",
			"remove finished: target="+target,
		)
	})
}

func TestInstallLogWriteFailureIsNonFatal(t *testing.T) {
	diag := isolateDiagLog(t)
	target := t.TempDir()
	root := t.TempDir()
	assets := filepath.Join(root, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}

	rep, err := NewReporter("")
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.EnableInstallerLogAt(target, target, "setup", true); err != nil {
		t.Fatal(err)
	}
	// Break the log files under the reporter: both handles closed, writes fail.
	rep.mu.Lock()
	log := rep.log
	rep.mu.Unlock()
	log.mu.Lock()
	_ = log.file.Close()
	_ = log.diag.Close()
	log.mu.Unlock()

	if _, err := Install(Options{Target: target, AssetsDir: assets, Version: "test", Progress: rep}); err != nil {
		t.Fatalf("Install() failed although only the log was broken: %v", err)
	}
	_ = rep.Close()
	// The detailed lines went to the diag log before it was broken; the
	// install itself still completed (manifest + helper written).
	if _, err := os.Stat(filepath.Join(target, ManifestName)); err != nil {
		t.Fatalf("manifest missing after log failure: %v", err)
	}
	if _, err := os.Stat(diag); err != nil {
		t.Fatalf("diag log missing: %v", err)
	}
}

func TestServiceLogStateHelpers(t *testing.T) {
	// Pure helpers usable on all platforms.
	if !strings.Contains(fmt.Sprintf("%s", joinLimited([]string{"a", "b", "c"}, 2)), "+1 more") {
		t.Fatalf("joinLimited() did not elide: %q", joinLimited([]string{"a", "b", "c"}, 2))
	}
	if got := manifestSummary(Manifest{}, os.ErrNotExist); got != "existing manifest: none" {
		t.Fatalf("manifestSummary(missing) = %q", got)
	}
	if got := manifestSummary(Manifest{Version: "1.2.3", Platform: "windows"}, nil); !strings.Contains(got, "version=1.2.3") || !strings.Contains(got, "platform=windows") {
		t.Fatalf("manifestSummary() = %q", got)
	}
	if !dirExists(t.TempDir()) {
		t.Fatal("dirExists(t.TempDir()) = false")
	}
	if dirExists(filepath.Join(t.TempDir(), "missing")) {
		t.Fatal("dirExists(missing) = true")
	}
	if got := orNone(""); got != "none" {
		t.Fatalf("orNone(empty) = %q", got)
	}
}
