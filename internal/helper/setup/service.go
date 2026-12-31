package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/maeneko/senboost/internal/contract"
)

// ServiceName is the Windows Service Control Manager name of the privileged
// helper service.
const ServiceName = contract.HelperServiceName

// EnvSetupNoService disables all real service registration, lookup and removal
// in the setup package. Unit tests and CI set it so `go test ./...` never
// touches the machine's SCM (Windows CI runs as administrator).
const EnvSetupNoService = "SENBOOST_SETUP_NO_SERVICE"

// EnvHelperService marks a helper started by a system service manager (the
// Linux systemd unit) rather than from the GUI. Such a helper refuses the
// GUI's shutdown command so closing the app keeps the bypass and the socket
// alive; only systemd stops it. The Windows SCM service sets the same flag in
// code (dispatch.RefuseShutdown).
const EnvHelperService = "SENBOOST_HELPER_SERVICE"

// ErrServiceNotInstalled is returned by StartInstalledService when the helper
// service is not registered on this machine.
var ErrServiceNotInstalled = errors.New("senboost helper service is not installed")

// ErrServiceUnsupported is returned by the service-only helpers on platforms
// without the Windows Service Control Manager.
var ErrServiceUnsupported = errors.New("служба поддерживается только в Windows")

// ErrServiceMissing is returned by the service on/off helpers when the SCM has
// no SenBoostHelper registration to enable or disable.
var ErrServiceMissing = errors.New("Служба не установлена")

// serviceDisabled reports whether the caller asked setup to leave the
// platform service manager untouched.
func serviceDisabled() bool {
	return os.Getenv(EnvSetupNoService) == "1"
}

// serviceTarget resolves an empty install target to the platform default.
func serviceTarget(target string) string {
	if target == "" {
		return DefaultTarget()
	}
	return target
}

// readManifest loads <target>/install.json.
func readManifest(target string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(target, ManifestName))
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("read %s: %w", ManifestName, err)
	}
	return manifest, nil
}

// writeManifest stores <target>/install.json atomically.
func writeManifest(target string, manifest Manifest) error {
	data, err := jsonMarshalIndent(manifest)
	if err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(target, ManifestName), data, 0o644); err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}
	return nil
}

// updateManifestService refreshes the service fields of <target>/install.json
// when a manifest is present; a missing manifest is not an error (the service
// can be toggled by its fixed SCM name without one). Nothing is written when
// apply leaves the manifest unchanged.
func updateManifestService(target string, apply func(manifest *Manifest)) error {
	manifest, err := readManifest(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	before := manifest
	apply(&manifest)
	if manifest == before {
		return nil
	}
	return writeManifest(target, manifest)
}
