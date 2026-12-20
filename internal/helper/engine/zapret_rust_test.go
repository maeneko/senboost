package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestResolveZapretRust(t *testing.T) {
	root := t.TempDir()
	engineDir := filepath.Join(root, "zapret2")
	cache := filepath.Join(engineDir, "cache")
	repo := filepath.Join(cache, zapretRustRepoDir)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(engineDir, "zapret-rust")
	if err := os.WriteFile(bin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	strategy := filepath.Join(repo, "general (ALT).bat")
	if err := os.WriteFile(strategy, []byte("@echo off"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotBin, gotCache, err := resolveZapretRust(engineDir, "general (ALT).bat")
	if err != nil {
		t.Fatalf("resolveZapretRust: %v", err)
	}
	if gotBin != bin || gotCache != cache {
		t.Fatalf("got (%q, %q), want (%q, %q)", gotBin, gotCache, bin, cache)
	}

	// A custom strategy in the cache takes precedence over the repo file.
	customDir := filepath.Join(cache, "custom-strategies")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(customDir, "general (ALT).bat")
	if err := os.WriteFile(custom, []byte("custom"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveZapretRustStrategy(cache, "general (ALT).bat")
	if err != nil || got != custom {
		t.Fatalf("custom strategy = %q, %v; want %q", got, err, custom)
	}

	if _, _, err := resolveZapretRust(engineDir, "../escape.bat"); err == nil {
		t.Fatal("path traversal strategy accepted")
	}
	if _, _, err := resolveZapretRust(engineDir, "missing.bat"); err == nil {
		t.Fatal("missing strategy accepted")
	}
}

func TestResolveZapretRustLinuxSubdir(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "linux")
	cache := filepath.Join(dir, "cache")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "zapret-rust"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	custom := filepath.Join(cache, "custom-strategies")
	if err := os.MkdirAll(custom, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(custom, "general_SIMPLE_FAKE.bat"), []byte("@echo off"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin, gotCache, err := resolveZapretRust(root, "general_SIMPLE_FAKE.bat")
	if err != nil {
		t.Fatalf("resolveZapretRust: %v", err)
	}
	if bin != filepath.Join(dir, "zapret-rust") || gotCache != cache {
		t.Fatalf("got (%q, %q)", bin, gotCache)
	}
}

func TestZapretRustArgs(t *testing.T) {
	got := zapretRustArgs("/opt/senboost/zapret2/cache", "general (ALT).bat")
	want := []string{"--cache-dir", "/opt/senboost/zapret2/cache", "--run", "--strategy", "general (ALT).bat"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("args = %#v, want %#v", got, want)
	}
}
