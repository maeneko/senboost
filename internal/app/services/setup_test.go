package services

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/app/events"
	"github.com/maeneko/senboost/internal/contract"
)

func TestAppDirOf(t *testing.T) {
	tests := []struct {
		name   string
		picked string
		want   string
	}{
		{"windows folder gets subfolder", `D:\Programs`, `D:\Programs\SenBoost`},
		{"unix folder gets subfolder", `/home/user/Apps`, `/home/user/Apps/SenBoost`},
		{"already named keeps case", `/home/user/SenBoost`, `/home/user/SenBoost`},
		{"already named different case", `D:\Programs\senboost`, `D:\Programs\senboost`},
		{"trailing separators trimmed", `  /opt/apps/  `, `/opt/apps/SenBoost`},
		{"trailing separator on named folder", `D:\Programs\SenBoost\`, `D:\Programs\SenBoost`},
		{"unix named folder with trailing slash", `/home/user/SenBoost/`, `/home/user/SenBoost`},
		{"blank", `   `, ``},
		{"root only", `/`, ``},
		{"backslash only", `\`, ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := appDirOf(tt.picked); got != tt.want {
				t.Fatalf("appDirOf(%q) = %q, want %q", tt.picked, got, tt.want)
			}
		})
	}
}

func TestResolveInstallTarget(t *testing.T) {
	t.Run("empty uses default target", func(t *testing.T) {
		t.Setenv("SENBOOST_INSTALL_TARGET", `/tmp/senboost-base/SenBoost`)
		got, err := resolveInstallTarget("")
		if err != nil {
			t.Fatalf("resolveInstallTarget(\"\") error: %v", err)
		}
		if want := `/tmp/senboost-base/SenBoost`; got != want {
			t.Fatalf("resolveInstallTarget(\"\") = %q, want %q", got, want)
		}
	})

	t.Run("chosen folder gets SenBoost subfolder", func(t *testing.T) {
		got, err := resolveInstallTarget(`  /home/user/Apps  `)
		if err != nil {
			t.Fatalf("resolveInstallTarget error: %v", err)
		}
		if want := `/home/user/Apps/SenBoost`; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("blank after trim is rejected", func(t *testing.T) {
		for _, raw := range []string{"   ", "/"} {
			if got, err := resolveInstallTarget(raw); err == nil {
				t.Fatalf("resolveInstallTarget(%q) = %q, want error", raw, got)
			}
		}
	})
}

func TestUninstallInfoDetectsTarget(t *testing.T) {
	target := filepath.Join(t.TempDir(), "SenBoost")
	t.Setenv("SENBOOST_INSTALL_TARGET", target)
	service := NewSetupService(Deps{})

	info := service.UninstallInfo()
	if info.Installed {
		t.Fatalf("fresh target reported as installed: %+v", info)
	}
	if info.Target != target {
		t.Fatalf("target = %q, want %q", info.Target, target)
	}

	if err := os.MkdirAll(filepath.Join(target, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "install.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	info = service.UninstallInfo()
	if !info.Installed || info.Target != target {
		t.Fatalf("installed target = %+v, want installed %q", info, target)
	}
}

func TestLaunchAppRequiresInstalledBinary(t *testing.T) {
	target := filepath.Join(t.TempDir(), "SenBoost")
	t.Setenv("SENBOOST_INSTALL_TARGET", target)
	service := NewSetupService(Deps{})

	if err := service.LaunchApp(""); err == nil {
		t.Fatal("LaunchApp succeeded without an installed binary")
	}
}

func TestDialogStartDir(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if got := dialogStartDir(sub); got != sub {
		t.Fatalf("dialogStartDir(%q) = %q, want itself", sub, got)
	}
	if got := dialogStartDir(filepath.Join(sub, "missing")); got != sub {
		t.Fatalf("dialogStartDir(missing child) = %q, want %q", got, sub)
	}
	if got := dialogStartDir("  "); got != "" {
		t.Fatalf("dialogStartDir(blank) = %q, want empty", got)
	}
}

func TestRememberedInstallTargetOverridesExecutable(t *testing.T) {
	t.Setenv("SENBOOST_INSTALL_TARGET", filepath.Join(t.TempDir(), "Elsewhere"))
	chosen := filepath.Join(t.TempDir(), "Chosen")
	if err := os.MkdirAll(filepath.Join(chosen, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chosen, "install.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	service := NewSetupService(Deps{})
	service.mu.Lock()
	service.lastTarget = chosen
	service.mu.Unlock()

	info := service.UninstallInfo()
	if !info.Installed || info.Target != chosen {
		t.Fatalf("UninstallInfo() = %+v, want installed at %s", info, chosen)
	}
}

func TestEnterAppRequiresInstallAndCallsCallback(t *testing.T) {
	t.Setenv("SENBOOST_INSTALL_TARGET", filepath.Join(t.TempDir(), "NotInstalled"))
	calls := 0
	service := NewSetupService(Deps{EnterApp: func() error {
		calls++
		return nil
	}})
	if err := service.EnterApp(); err == nil {
		t.Fatal("EnterApp() without an installed target returned nil")
	}

	chosen := filepath.Join(t.TempDir(), "SenBoost")
	if err := os.MkdirAll(filepath.Join(chosen, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chosen, "install.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.lastTarget = chosen
	service.mu.Unlock()
	if err := service.EnterApp(); err != nil {
		t.Fatalf("EnterApp() error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("EnterApp callback calls = %d, want 1", calls)
	}
}

func TestEnterAppRestartsMaintenanceApp(t *testing.T) {
	chosen := filepath.Join(t.TempDir(), "SenBoost")
	bin := filepath.Join(chosen, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chosen, "install.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	appPath := filepath.Join(bin, appBinaryName())
	if err := os.WriteFile(appPath, []byte("new-app"), 0o755); err != nil {
		t.Fatal(err)
	}

	enterCalls := 0
	restartPid := 0
	restartPath := ""
	service := NewSetupService(Deps{
		SetupMode: false,
		EnterApp: func() error {
			enterCalls++
			return nil
		},
		Restart: func(pid int, path string) error {
			restartPid = pid
			restartPath = path
			return nil
		},
	})
	service.mu.Lock()
	service.lastTarget = chosen
	service.mu.Unlock()
	if err := service.EnterApp(); err != nil {
		t.Fatalf("EnterApp() error: %v", err)
	}
	if enterCalls != 1 {
		t.Fatalf("EnterApp callback calls = %d, want 1", enterCalls)
	}
	if restartPid != os.Getpid() || restartPath != appPath {
		t.Fatalf("Restart(%d, %q), want (%d, %q)", restartPid, restartPath, os.Getpid(), appPath)
	}

	// A standalone setup window turns into the app in place and must not
	// restart the process it is already using.
	standaloneCalls := 0
	standalone := NewSetupService(Deps{
		SetupMode: true,
		EnterApp: func() error {
			standaloneCalls++
			return nil
		},
		Restart: func(int, string) error {
			t.Fatal("Restart called from standalone setup")
			return nil
		},
	})
	standalone.mu.Lock()
	standalone.lastTarget = chosen
	standalone.mu.Unlock()
	if err := standalone.EnterApp(); err != nil {
		t.Fatalf("standalone EnterApp() error: %v", err)
	}
	if standaloneCalls != 1 {
		t.Fatalf("standalone EnterApp callback calls = %d, want 1", standaloneCalls)
	}
}

func TestInstallKeepsWindowOnTopDuringRun(t *testing.T) {
	var calls []bool
	service := NewSetupService(Deps{
		Bus:            events.New(),
		SetAlwaysOnTop: func(on bool) { calls = append(calls, on) },
	})
	if _, err := service.Install("/", false); err == nil {
		t.Fatal("Install(\"/\") returned nil, want validation error")
	}
	if len(calls) != 2 || !calls[0] || calls[1] {
		t.Fatalf("SetAlwaysOnTop calls = %v, want [true false]", calls)
	}

	// A service built without the callback (tests, older callers) stays safe.
	plain := NewSetupService(Deps{Bus: events.New()})
	if _, err := plain.Install("/", false); err == nil {
		t.Fatal("Install(\"/\") without callback returned nil, want validation error")
	}
}

func TestSetPayloadDirValidatesAndResolvesNewInstallFiles(t *testing.T) {
	payload := t.TempDir()
	service := NewSetupService(Deps{})
	if err := service.SetPayloadDir(payload); err == nil {
		t.Fatal("SetPayloadDir(empty payload) returned nil, want error")
	}

	appPath := filepath.Join(payload, appBinaryName())
	helperPath := filepath.Join(payload, helperBinaryName())
	if err := os.WriteFile(appPath, []byte("new-app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helperPath, []byte("new-helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	assetsPath := filepath.Join(payload, "assets")
	if err := os.MkdirAll(assetsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPayloadDir(payload); err != nil {
		t.Fatalf("SetPayloadDir(valid payload) error: %v", err)
	}
	if got := service.currentPayloadDir(); got != payload {
		t.Fatalf("currentPayloadDir() = %q, want %q", got, payload)
	}

	gotHelper, gotApp, gotAssets := resolveInstallSources(payload)
	if gotHelper != helperPath || gotApp != appPath || gotAssets != assetsPath {
		t.Fatalf("resolveInstallSources() = %q, %q, %q; want %q, %q, %q",
			gotHelper, gotApp, gotAssets, helperPath, appPath, assetsPath)
	}

	// Missing assets must not hide the new app and helper; they fall back to
	// the installed assets, while the binaries still come from the payload.
	if err := os.RemoveAll(assetsPath); err != nil {
		t.Fatal(err)
	}
	gotHelper, gotApp, gotAssets = resolveInstallSources(payload)
	if gotHelper != helperPath || gotApp != appPath || gotAssets != "" {
		t.Fatalf("resolveInstallSources(without assets) = %q, %q, %q", gotHelper, gotApp, gotAssets)
	}

	if err := os.Remove(helperPath); err != nil {
		t.Fatal(err)
	}
	if err := service.SetPayloadDir(payload); err == nil {
		t.Fatal("SetPayloadDir(payload without helper) returned nil, want error")
	}
}
func TestCleanupPayloadTempOnlyTouchesSystemTemp(t *testing.T) {
	if isUnderTempDir(t.TempDir()) != true {
		t.Fatal("t.TempDir() should be under the system temp dir")
	}
	if isUnderTempDir("/") {
		t.Fatal("isUnderTempDir(/) = true, want false")
	}
	if isUnderTempDir("") {
		t.Fatal("isUnderTempDir(\"\") = true, want false")
	}
}

func TestUninstallInfoReportsServiceSupport(t *testing.T) {
	target := filepath.Join(t.TempDir(), "SenBoost")
	t.Setenv("SENBOOST_INSTALL_TARGET", target)
	service := NewSetupService(Deps{})

	info := service.UninstallInfo()
	wantSupported := runtime.GOOS == "windows"
	if info.ServiceSupported != wantSupported {
		t.Fatalf("ServiceSupported = %v, want %v", info.ServiceSupported, wantSupported)
	}
	if !wantSupported {
		if info.ServiceInstalled || info.ServiceRunning || info.ServiceAutoStart {
			t.Fatalf("service state on %s = installed:%v running:%v autoStart:%v, want all false",
				runtime.GOOS, info.ServiceInstalled, info.ServiceRunning, info.ServiceAutoStart)
		}
	}
	// Running and autoStart describe a registered service: neither can be
	// true while the service is missing.
	if !info.ServiceInstalled && (info.ServiceRunning || info.ServiceAutoStart) {
		t.Fatalf("service state inconsistent without installation: %+v", info)
	}

	// An existing install marker must not lose the service fields.
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "install.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	info = service.UninstallInfo()
	if !info.Installed || info.ServiceSupported != wantSupported {
		t.Fatalf("installed UninstallInfo() = %+v", info)
	}
	if !wantSupported && (info.ServiceInstalled || info.ServiceRunning || info.ServiceAutoStart) {
		t.Fatalf("installed UninstallInfo() reports service state on %s: %+v", runtime.GOOS, info)
	}
}

func TestServiceOnlyCommandsUnsupportedOutsideWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-Windows behaviour")
	}
	service := NewSetupService(Deps{Bus: events.New()})
	for name, call := range map[string]func() (contract.SetupProgress, error){
		"RemoveService":  service.RemoveService,
		"InstallService": service.InstallService,
		"EnableService":  service.EnableService,
		"DisableService": service.DisableService,
	} {
		progress, err := call()
		if err == nil {
			t.Fatalf("%s() on %s returned nil error", name, runtime.GOOS)
		}
		if !strings.Contains(err.Error(), "служба поддерживается только в Windows") {
			t.Fatalf("%s() error = %v", name, err)
		}
		if !progress.Done || progress.Error == "" {
			t.Fatalf("%s() progress = %+v, want terminal error line", name, progress)
		}
	}
}

func TestServiceOnlyCommandsRequireInstalledApp(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows helper lookup")
	}
	t.Setenv("SENBOOST_INSTALL_TARGET", filepath.Join(t.TempDir(), "Missing"))
	t.Setenv("SENBOOST_HELPER", "")
	service := NewSetupService(Deps{Bus: events.New()})
	if _, err := service.RemoveService(); err == nil {
		t.Fatal("RemoveService() without an install returned nil")
	}
	if _, err := service.InstallService(); err == nil {
		t.Fatal("InstallService() without an install returned nil")
	}
	if _, err := service.EnableService(); err == nil {
		t.Fatal("EnableService() without an install returned nil")
	}
	if _, err := service.DisableService(); err == nil {
		t.Fatal("DisableService() without an install returned nil")
	}
}

func TestCreateProgressFilePrivateDir(t *testing.T) {
	path, cleanup, err := createProgressFile("setup")
	if err != nil {
		t.Fatalf("createProgressFile: %v", err)
	}
	dir := filepath.Dir(path)
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("progress dir mode = %o, want 700", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Errorf("progress file mode = %o, want 600", fileInfo.Mode().Perm())
	}
	if filepath.Base(dir) == "tmp" || dir == os.TempDir() {
		t.Errorf("progress file must live in a private subdirectory, got %s", path)
	}
	cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("cleanup left dir behind: %v", err)
	}
}
