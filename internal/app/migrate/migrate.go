// Package migrate imports the preferences of the old Electron SenBoost once.
//
// The Electron app kept userData/settings.json with the selected strategy,
// the engine auto-start flag and the close-to-tray preference. The Go app has
// its own stores; this package reads the old file before the window is built,
// applies the UI preference immediately and hands the helper-bound fields to a
// background task once the helper answers.
//
// Site lists (userData/zapret-lists) are deliberately not imported: those are
// Flowseal 1.10 hostlists, while the Go app ships the 2.0.0 catalog and lists.
// Copying the old files over the new ones would silently roll the lists back.
package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/app/settings"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

// MarkerName is written next to engine.json/ui.json after a successful import.
const MarkerName = "migration.json"

// Import is the subset of the old settings.json this app understands.
// Pointers distinguish "the user chose false" from "the key was absent/null".
type Import struct {
	StrategyID    *string `json:"strategyId"`
	AutoStart     *bool   `json:"autoStart"`
	CloseToTray   *bool   `json:"closeToTray"`
	TrayHintShown *bool   `json:"trayHintShown"`
}

// HasHelperFields reports whether the import needs the helper to apply.
func (i Import) HasHelperFields() bool {
	return (i.StrategyID != nil && *i.StrategyID != "") || i.AutoStart != nil
}

// Marker records what the migration did, so it never runs twice.
type Marker struct {
	MigratedAt  time.Time `json:"migratedAt"`
	StrategyID  string    `json:"strategyId,omitempty"`
	AutoStart   *bool     `json:"autoStart,omitempty"`
	CloseToTray *bool     `json:"closeToTray,omitempty"`
	Source      string    `json:"source"`
	Lists       string    `json:"lists"`
}

// Read returns the old settings when they exist and the migration has not run
// yet. A missing marker or an unreadable file is not an error: a fresh install
// simply has nothing to import.
func Read(stateDir string) (Import, bool) {
	if Done(stateDir) {
		return Import{}, false
	}
	imp, ok := ReadAt(oldSettingsPath())
	return imp, ok
}

// ReadAt reads an explicit settings.json path. Tests use it directly.
func ReadAt(path string) (Import, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Import{}, false
	}
	var imp Import
	if err := json.Unmarshal(data, &imp); err != nil {
		return Import{}, false
	}
	return imp, true
}

// ApplyUI applies the preference the window reads before it is created.
func ApplyUI(store *settings.Store, imp Import) error {
	if imp.CloseToTray == nil {
		return nil
	}
	return store.SetCloseToTray(*imp.CloseToTray)
}

// Helper is the small part of helperclient.Client this package needs.
type Helper interface {
	SetStrategy(ctx context.Context, strategyID string) (contract.EngineStatus, error)
	SetAutoStart(ctx context.Context, enabled bool) (contract.EngineStatus, error)
}

// ApplyHelper writes the strategy and engine auto-start flag through the
// helper. An unknown old strategy id is skipped rather than rejected: the old
// app may have run a strategy that 2.0.0 no longer ships.
func ApplyHelper(ctx context.Context, helper Helper, imp Import) error {
	if imp.StrategyID != nil && *imp.StrategyID != "" {
		if _, ok := strategies.Get(*imp.StrategyID); ok {
			if _, err := helper.SetStrategy(ctx, *imp.StrategyID); err != nil {
				return fmt.Errorf("set strategy %q: %w", *imp.StrategyID, err)
			}
		}
	}
	if imp.AutoStart != nil {
		if _, err := helper.SetAutoStart(ctx, *imp.AutoStart); err != nil {
			return fmt.Errorf("set auto-start: %w", err)
		}
	}
	return nil
}

// Done reports whether the migration marker exists.
func Done(stateDir string) bool {
	_, err := os.Stat(filepath.Join(stateDir, MarkerName))
	return err == nil
}

// Mark writes the marker atomically.
func Mark(stateDir string, imp Import, source string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	m := Marker{
		MigratedAt:  time.Now().UTC(),
		AutoStart:   imp.AutoStart,
		CloseToTray: imp.CloseToTray,
		Source:      source,
		Lists:       "skipped: old Flowseal 1.10 lists are not compatible with the 2.0 catalog",
	}
	if imp.StrategyID != nil {
		m.StrategyID = *imp.StrategyID
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(stateDir, "."+MarkerName+".*.tmp")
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
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	return os.Rename(name, filepath.Join(stateDir, MarkerName))
}

// Source returns the old settings path for logs and the marker.
func Source() string { return oldSettingsPath() }

func oldSettingsPath() string {
	switch runtime.GOOS {
	case "windows":
		if appData := os.Getenv("APPDATA"); appData != "" {
			return filepath.Join(appData, "SenBoost", "settings.json")
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "SenBoost", "settings.json")
		}
	default:
		if config, err := os.UserConfigDir(); err == nil {
			return filepath.Join(config, "SenBoost", "settings.json")
		}
	}
	return ""
}

// Ensure helperclient keeps implementing Helper.
var _ Helper = (*helperclient.Client)(nil)
