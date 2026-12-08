// Package config persists the helper's engine.json.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// DefaultStrategyID is the strategy selected on a fresh install. It is a real
// catalog id so the winws2 engine can start without a trip through the picker.
const DefaultStrategyID = "general"

// File is the on-disk engine.json shape.
type File struct {
	StrategyID string `json:"strategyId"`
	AutoStart  bool   `json:"autoStart"`
}

// Store is a concurrency-safe engine.json store with atomic writes.
type Store struct {
	path string
	mu   sync.Mutex
	file File
}

// Open loads engine.json from path. A missing or corrupt file is replaced by
// defaults; corruption is not fatal for the walking skeleton.
func Open(path string) (*Store, error) {
	s := &Store{path: path, file: File{StrategyID: DefaultStrategyID}}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return s, nil
	}
	if f.StrategyID == "" {
		f.StrategyID = DefaultStrategyID
	}
	s.file = f
	return s, nil
}

// Get returns a copy of the current configuration.
func (s *Store) Get() File {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.file
}

// SetStrategy persists strategyId.
func (s *Store) SetStrategy(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file.StrategyID = id
	return s.saveLocked()
}

// SetAutoStart persists the engine auto-start flag.
func (s *Store) SetAutoStart(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file.AutoStart = enabled
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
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
