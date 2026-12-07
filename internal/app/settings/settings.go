// Package settings persists the GUI's ui.json next to the helper state.
package settings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// File is the ui.json shape.
type File struct {
	CloseToTray bool `json:"closeToTray"`
}

// Store is a concurrency-safe ui.json store with atomic writes.
type Store struct {
	path string
	mu   sync.Mutex
	file File
}

// Open loads ui.json. A missing or corrupt file falls back to defaults.
func Open(path string) (*Store, error) {
	s := &Store{path: path, file: File{CloseToTray: true}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	var f File
	if err := json.Unmarshal(data, &f); err == nil {
		s.file = f
	}
	return s, nil
}

// Get returns the current settings.
func (s *Store) Get() File {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.file
}

// GetCloseToTray returns the close-to-tray preference.
func (s *Store) GetCloseToTray() bool {
	return s.Get().CloseToTray
}

// SetCloseToTray persists the close-to-tray preference.
func (s *Store) SetCloseToTray(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file.CloseToTray = enabled
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.file, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeAtomic(s.path, data, 0o600)
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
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
