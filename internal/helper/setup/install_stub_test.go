package setup

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
)

func TestInstallIsIdempotentAndRemovable(t *testing.T) {
	target := filepath.Join(t.TempDir(), "SenBoost")
	assets := filepath.Join(t.TempDir(), "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	assetFile := filepath.Join(assets, "lists.example.json")
	if err := os.WriteFile(assetFile, []byte(`{"id":"youtube"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	progressPath := filepath.Join(t.TempDir(), "progress.jsonl")
	reporter, err := NewReporter(progressPath)
	if err != nil {
		t.Fatal(err)
	}

	opts := Options{
		Target:    target,
		AssetsDir: assets,
		Version:   "test",
		Progress:  reporter,
	}
	manifest, err := Install(opts)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Version != "test" || manifest.Target != target {
		t.Fatalf("manifest = %+v", manifest)
	}
	if _, err := os.Stat(manifest.HelperPath); err != nil {
		t.Fatalf("helper not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "assets", "lists.example.json")); err != nil {
		t.Fatalf("assets not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, ManifestName)); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}

	// Re-running must not fail and must keep a single valid manifest.
	if _, err := Install(opts); err != nil {
		t.Fatalf("second install: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(target, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var reread Manifest
	if err := json.Unmarshal(data, &reread); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}

	reporter.Finish(nil)
	_ = reporter.Close()

	lines := readProgress(t, progressPath)
	if len(lines) == 0 {
		t.Fatal("no progress lines")
	}
	if !lines[len(lines)-1].Done {
		t.Fatalf("last progress line not done: %+v", lines[len(lines)-1])
	}

	if err := Remove(Options{Target: target}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "bin")); !os.IsNotExist(err) {
		t.Fatalf("bin survived remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, ManifestName)); !os.IsNotExist(err) {
		t.Fatalf("manifest survived remove: %v", err)
	}
}

func readProgress(t *testing.T, path string) []contract.SetupProgress {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var out []contract.SetupProgress
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var p contract.SetupProgress
		if err := json.Unmarshal(scanner.Bytes(), &p); err != nil {
			continue
		}
		out = append(out, p)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
