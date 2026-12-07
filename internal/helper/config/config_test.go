package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDefaultsAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().StrategyID; got != DefaultStrategyID {
		t.Fatalf("default strategy = %q", got)
	}

	if err := store.SetStrategy("fake-b"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAutoStart(true); err != nil {
		t.Fatal(err)
	}

	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get(); got.StrategyID != "fake-b" || !got.AutoStart {
		t.Fatalf("reloaded = %+v", got)
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "engine.json" {
			t.Fatalf("unexpected leftover file %q", entry.Name())
		}
	}
}

func TestCorruptFileFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().StrategyID; got != DefaultStrategyID {
		t.Fatalf("strategy = %q", got)
	}
}
