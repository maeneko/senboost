// Package config persists the helper's engine.json.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/maeneko/senboost/internal/contract"
)

// DefaultStrategyID is the strategy selected on a fresh install. It is a real
// catalog id so the winws2 engine can start without a trip through the picker.
const DefaultStrategyID = "general"

// File is the on-disk engine.json shape. GameFilter stores the full settings;
// legacy engine.json files with a boolean gameFilter are migrated on load
// (false -> off, true -> tcp-udp, both with the default port range).
type File struct {
	StrategyID            string                      `json:"strategyId"`
	RecommendedStrategyID string                      `json:"recommendedStrategyId,omitempty"`
	AutoStart             bool                        `json:"autoStart"`
	GameFilter            contract.GameFilterSettings `json:"gameFilter"`
}

// UnmarshalJSON migrates legacy files and normalizes GameFilter so the helper
// never runs the engine with invalid placeholder arguments.
func (f *File) UnmarshalJSON(data []byte) error {
	var wire struct {
		StrategyID            string          `json:"strategyId"`
		RecommendedStrategyID string          `json:"recommendedStrategyId"`
		AutoStart             bool            `json:"autoStart"`
		GameFilter            json.RawMessage `json:"gameFilter"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	f.StrategyID = wire.StrategyID
	f.RecommendedStrategyID = wire.RecommendedStrategyID
	f.AutoStart = wire.AutoStart
	f.GameFilter = decodeGameFilter(wire.GameFilter)
	return nil
}

// decodeGameFilter accepts the legacy boolean gameFilter value or the new
// settings object and always returns a valid normalized value.
func decodeGameFilter(raw json.RawMessage) contract.GameFilterSettings {
	if len(raw) == 0 {
		return contract.DefaultGameFilterSettings()
	}
	var legacy bool
	if err := json.Unmarshal(raw, &legacy); err == nil {
		out := contract.DefaultGameFilterSettings()
		if legacy {
			out.Mode = contract.GameFilterTCPUDP
		}
		return out
	}
	var settings contract.GameFilterSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return contract.DefaultGameFilterSettings()
	}
	return normalizeGameFilter(settings)
}

// normalizeGameFilter replaces missing, empty or invalid fields with their
// defaults so a corrupt or partial object never reaches the engine.
func normalizeGameFilter(settings contract.GameFilterSettings) contract.GameFilterSettings {
	out := contract.DefaultGameFilterSettings()
	if settings.Mode.Valid() {
		out.Mode = settings.Mode
	}
	if tcp, err := contract.NormalizeGameFilterRange("TCP", settings.TCPRange); err == nil {
		out.TCPRange = tcp
	}
	if udp, err := contract.NormalizeGameFilterRange("UDP", settings.UDPRange); err == nil {
		out.UDPRange = udp
	}
	return out
}

func defaultFile() File {
	return File{StrategyID: DefaultStrategyID, GameFilter: contract.DefaultGameFilterSettings()}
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
	s := &Store{path: path, file: defaultFile()}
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

// SetRecommendedStrategy persists the last auto-probe recommended strategy id.
// An empty id clears the recommendation. A failed save rolls the in-memory
// value back to the previous one, so the store never reports a value that was
// not written to disk.
func (s *Store) SetRecommendedStrategy(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.file.RecommendedStrategyID
	s.file.RecommendedStrategyID = id
	if err := s.saveLocked(); err != nil {
		s.file.RecommendedStrategyID = prev
		return err
	}
	return nil
}

// SetAutoStart persists the engine auto-start flag.
func (s *Store) SetAutoStart(enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file.AutoStart = enabled
	return s.saveLocked()
}

// SetGameFilter persists the full Game Filter settings. A failed save rolls
// the in-memory value back to the previous settings, so the store never
// reports a value that was not written to disk.
func (s *Store) SetGameFilter(settings contract.GameFilterSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.file.GameFilter
	s.file.GameFilter = settings
	if err := s.saveLocked(); err != nil {
		s.file.GameFilter = prev
		return err
	}
	return nil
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
