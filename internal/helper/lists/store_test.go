package lists

import (
	"path/filepath"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
)

func TestBuiltinDefaults(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "lists"))
	if err != nil {
		t.Fatal(err)
	}
	all, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 2 {
		t.Fatalf("expected builtin lists, got %d", len(all))
	}
	for _, list := range all {
		if !list.Builtin {
			t.Fatalf("list %q should be builtin", list.ID)
		}
		if len(list.Entries) == 0 {
			t.Fatalf("list %q has no entries", list.ID)
		}
	}
}

func TestSaveOverrideAndReset(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "lists")
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := store.Save("youtube", []string{"only.example"}); err != nil {
		t.Fatal(err)
	}
	all, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if entries := findList(t, all, "youtube").Entries; len(entries) != 1 || entries[0] != "only.example" {
		t.Fatalf("override not applied: %+v", entries)
	}

	// Empty entries on a builtin list removes the override.
	if err := store.Save("youtube", nil); err != nil {
		t.Fatal(err)
	}
	all, err = store.List()
	if err != nil {
		t.Fatal(err)
	}
	if entries := findList(t, all, "youtube").Entries; len(entries) <= 1 {
		t.Fatalf("override not reset: %+v", entries)
	}

	if err := store.Save("custom", []string{"a.example"}); err != nil {
		t.Fatal(err)
	}
	all, err = store.List()
	if err != nil {
		t.Fatal(err)
	}
	if findList(t, all, "custom").Builtin {
		t.Fatal("custom list should not be builtin")
	}

	if err := store.Reset(); err != nil {
		t.Fatal(err)
	}
	all, err = store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range all {
		if !list.Builtin {
			t.Fatalf("user list %q survived reset", list.ID)
		}
	}
}

func TestRejectsPathTraversal(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "lists"))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "..", "../evil", `a\b`} {
		if err := store.Save(id, []string{"x"}); err == nil {
			t.Fatalf("id %q should be rejected", id)
		}
	}
}

func findList(t *testing.T, all []contract.List, id string) contract.List {
	t.Helper()
	for _, list := range all {
		if list.ID == id {
			return list
		}
	}
	t.Fatalf("list %q not found", id)
	return contract.List{}
}
