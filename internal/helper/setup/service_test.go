package setup

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
)

func TestServiceNameMatchesContract(t *testing.T) {
	if ServiceName != contract.HelperServiceName {
		t.Fatalf("ServiceName = %q, want %q", ServiceName, contract.HelperServiceName)
	}
	if ServiceName != "SenBoostHelper" {
		t.Fatalf("ServiceName = %q, want SenBoostHelper", ServiceName)
	}
}

func TestServiceDisabledReadsEnv(t *testing.T) {
	t.Setenv(EnvSetupNoService, "")
	if serviceDisabled() {
		t.Fatal("serviceDisabled() = true with empty env")
	}
	t.Setenv(EnvSetupNoService, "1")
	if !serviceDisabled() {
		t.Fatal("serviceDisabled() = false with SENBOOST_SETUP_NO_SERVICE=1")
	}
}

func TestServiceSentinels(t *testing.T) {
	if ErrServiceNotInstalled == nil {
		t.Fatal("ErrServiceNotInstalled is nil")
	}
	if ErrServiceUnsupported == nil {
		t.Fatal("ErrServiceUnsupported is nil")
	}
	if ErrServiceUnsupported.Error() != "служба поддерживается только в Windows" {
		t.Fatalf("ErrServiceUnsupported = %q", ErrServiceUnsupported.Error())
	}
	if ErrServiceMissing == nil || ErrServiceMissing.Error() != "Служба не установлена" {
		t.Fatalf("ErrServiceMissing = %v, want «Служба не установлена»", ErrServiceMissing)
	}
	if errors.Is(ErrServiceNotInstalled, ErrServiceUnsupported) || errors.Is(ErrServiceMissing, ErrServiceNotInstalled) {
		t.Fatal("service sentinels must be distinct")
	}
}

func TestServiceOnlyHelpersOnNonWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-Windows behaviour")
	}
	if ServiceInstalled() {
		t.Fatal("ServiceInstalled() = true on a platform without SCM")
	}
	if err := InstallService(t.TempDir(), nil); !errors.Is(err, ErrServiceUnsupported) {
		t.Fatalf("InstallService() = %v, want ErrServiceUnsupported", err)
	}
	if err := RemoveService(t.TempDir(), nil); !errors.Is(err, ErrServiceUnsupported) {
		t.Fatalf("RemoveService() = %v, want ErrServiceUnsupported", err)
	}
	if err := EnableService(t.TempDir(), nil); !errors.Is(err, ErrServiceUnsupported) {
		t.Fatalf("EnableService() = %v, want ErrServiceUnsupported", err)
	}
	if err := DisableService(t.TempDir(), nil); !errors.Is(err, ErrServiceUnsupported) {
		t.Fatalf("DisableService() = %v, want ErrServiceUnsupported", err)
	}
}

func TestServiceOnlyHelpersDisabledOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows SCM behaviour")
	}
	if !serviceDisabled() {
		t.Fatal("TestMain must set SENBOOST_SETUP_NO_SERVICE=1")
	}
	if ServiceInstalled() {
		t.Fatal("ServiceInstalled() = true with service disabled")
	}
	// No-ops while disabled: must not touch the real SCM.
	if err := InstallService(t.TempDir(), nil); err != nil {
		t.Fatalf("InstallService() with service disabled = %v, want nil", err)
	}
	if err := RemoveService(t.TempDir(), nil); err != nil {
		t.Fatalf("RemoveService() with service disabled = %v, want nil", err)
	}
	if err := EnableService(t.TempDir(), nil); err != nil {
		t.Fatalf("EnableService() with service disabled = %v, want nil", err)
	}
	if err := DisableService(t.TempDir(), nil); err != nil {
		t.Fatalf("DisableService() with service disabled = %v, want nil", err)
	}
}

func TestUpdateManifestServiceTogglesLiveAndToleratesMissing(t *testing.T) {
	target := t.TempDir()
	helperPath := filepath.Join(target, "bin", "senboost-helper.exe")

	// No manifest: the service can be toggled by name without one.
	if err := updateManifestService(target, func(m *Manifest) { m.ServiceLive = true }); err != nil {
		t.Fatalf("updateManifestService(missing manifest) = %v, want nil", err)
	}
	if _, err := os.Stat(filepath.Join(target, ManifestName)); !os.IsNotExist(err) {
		t.Fatalf("missing manifest was created: %v", err)
	}

	base := Manifest{
		Version:     "test",
		Platform:    runtime.GOOS,
		Target:      target,
		HelperPath:  helperPath,
		ServicePath: contract.HelperServiceName,
		ServiceLive: true,
	}
	if err := writeManifest(target, base); err != nil {
		t.Fatalf("writeManifest() error: %v", err)
	}
	// Disable: live flips to false, everything else (incl. servicePath) stays.
	if err := updateManifestService(target, func(m *Manifest) { m.ServiceLive = false }); err != nil {
		t.Fatalf("updateManifestService(disable) = %v", err)
	}
	got, err := readManifest(target)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServiceLive || got.ServicePath != contract.HelperServiceName || got.HelperPath != helperPath || got.Version != "test" {
		t.Fatalf("manifest after disable = %+v", got)
	}
	// Enable: live flips back to true.
	if err := updateManifestService(target, func(m *Manifest) {
		m.ServicePath = contract.HelperServiceName
		m.ServiceLive = true
	}); err != nil {
		t.Fatalf("updateManifestService(enable) = %v", err)
	}
	got, err = readManifest(target)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ServiceLive || got.ServicePath != contract.HelperServiceName {
		t.Fatalf("manifest after enable = %+v", got)
	}
}

func TestManifestRoundTripForServiceHelpers(t *testing.T) {
	target := t.TempDir()
	helperPath := filepath.Join(target, "bin", "senboost-helper.exe")
	manifest := Manifest{
		Version:     "test",
		Platform:    runtime.GOOS,
		Target:      target,
		HelperPath:  helperPath,
		ServicePath: contract.HelperServiceName,
		ServiceLive: true,
	}
	if err := writeManifest(target, manifest); err != nil {
		t.Fatalf("writeManifest() error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(target, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Manifest
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}
	back, err := readManifest(target)
	if err != nil {
		t.Fatalf("readManifest() error: %v", err)
	}
	if back.ServicePath != contract.HelperServiceName || !back.ServiceLive || back.HelperPath != helperPath {
		t.Fatalf("readManifest() = %+v", back)
	}
	if _, err := readManifest(t.TempDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("readManifest(missing) = %v, want os.ErrNotExist", err)
	}
}
