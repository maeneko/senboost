// Package lists stores user overrides for the built-in domain lists. One JSON
// file per list under <state>/lists, written atomically. The built-in defaults
// are compiled in so a fresh state directory still returns useful data.
package lists

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/maeneko/senboost/internal/contract"
)

// ErrUnknownList is returned when an id does not match a builtin or user list.
var ErrUnknownList = errors.New("unknown list")

// builtin lists are read-only defaults; an empty save removes the override.
var builtin = map[string][]string{
	"youtube": {"googlevideo.com", "ytimg.com", "youtube.com"},
	"discord": {"discord.com", "discord.gg", "discordapp.net"},
}

// Store manages <dir>/<id>.json files.
type Store struct {
	dir string
	mu  sync.Mutex
}

// Open creates a store rooted at dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// List returns builtin lists first (sorted), then user-only lists (sorted).
func (s *Store) List() ([]contract.List, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	overrides, err := s.readOverridesLocked()
	if err != nil {
		return nil, err
	}

	out := make([]contract.List, 0, len(builtin)+len(overrides))
	for _, id := range sortedKeys(builtin) {
		entries := builtin[id]
		if user, ok := overrides[id]; ok {
			entries = user
		}
		out = append(out, contract.List{ID: id, Entries: clone(entries), Builtin: true})
	}
	for _, id := range sortedKeys(overrides) {
		if _, isBuiltin := builtin[id]; isBuiltin {
			continue
		}
		out = append(out, contract.List{ID: id, Entries: clone(overrides[id]), Builtin: false})
	}
	return out, nil
}

// Save stores entries for id. An empty entry set for a builtin id removes the
// override; for a user list it removes the list.
func (s *Store) Save(id string, entries []string) error {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return fmt.Errorf("%w: invalid id %q", ErrUnknownList, id)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	path := filepath.Join(s.dir, id+".json")
	if len(entries) == 0 {
		if _, isBuiltin := builtin[id]; isBuiltin {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}

	data, err := json.MarshalIndent(contract.List{ID: id, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeAtomic(path, data, 0o600)
}

// Reset removes all user overrides (and user lists), restoring builtins.
func (s *Store) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) readOverridesLocked() (map[string][]string, error) {
	out := make(map[string][]string)
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			continue
		}
		var list contract.List
		if err := json.Unmarshal(data, &list); err != nil {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if list.ID != "" {
			id = list.ID
		}
		out[id] = list.Entries
	}
	return out, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func clone(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
