package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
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
	if got := store.Get().RecommendedStrategyID; got != "" {
		t.Fatalf("default recommended strategy = %q, want empty", got)
	}
	if got := store.Get().GameFilter; got != contract.DefaultGameFilterSettings() {
		t.Fatalf("default gameFilter = %+v, want %+v", got, contract.DefaultGameFilterSettings())
	}

	if err := store.SetStrategy("fake-b"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAutoStart(true); err != nil {
		t.Fatal(err)
	}
	settings := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443", UDPRange: "50000-50100"}
	if err := store.SetGameFilter(settings); err != nil {
		t.Fatal(err)
	}

	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get(); got.StrategyID != "fake-b" || !got.AutoStart || got.GameFilter != settings {
		t.Fatalf("reloaded = %+v", got)
	}
	off := contract.DefaultGameFilterSettings()
	if err := reloaded.SetGameFilter(off); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Get().GameFilter != off {
		t.Fatalf("gameFilter did not persist off: %+v", again.Get())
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

func TestOpenDefaultsMissingGameFilter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.json")
	if err := os.WriteFile(path, []byte(`{"strategyId":"alt","autoStart":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := store.Get()
	if got.StrategyID != "alt" || !got.AutoStart || got.GameFilter != contract.DefaultGameFilterSettings() {
		t.Fatalf("old file loaded as %+v, want default gameFilter", got)
	}
}

func TestLegacyBoolMigration(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    contract.GameFilterSettings
	}{
		{
			name:    "legacy false",
			payload: `{"strategyId":"alt","autoStart":true,"gameFilter":false}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterOff, TCPRange: "1024-65535", UDPRange: "1024-65535"},
		},
		{
			name:    "legacy true",
			payload: `{"strategyId":"alt","autoStart":true,"gameFilter":true}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterTCPUDP, TCPRange: "1024-65535", UDPRange: "1024-65535"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "engine.json")
			if err := os.WriteFile(path, []byte(tt.payload), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			got := store.Get()
			if got.StrategyID != "alt" || !got.AutoStart || got.GameFilter != tt.want {
				t.Fatalf("loaded = %+v, want gameFilter %+v", got, tt.want)
			}
		})
	}
}

func TestNewObjectNormalizesOnLoad(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		want    contract.GameFilterSettings
	}{
		{
			name:    "full object preserved and normalized",
			payload: `{"gameFilter":{"mode":"tcp","tcpRange":" 80 , 443 ","udpRange":"50000-50100"}}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443", UDPRange: "50000-50100"},
		},
		{
			name:    "empty object defaults",
			payload: `{"gameFilter":{}}`,
			want:    contract.DefaultGameFilterSettings(),
		},
		{
			name:    "null defaults",
			payload: `{"gameFilter":null}`,
			want:    contract.DefaultGameFilterSettings(),
		},
		{
			name:    "missing mode defaults off",
			payload: `{"gameFilter":{"tcpRange":"80","udpRange":"53"}}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterOff, TCPRange: "80", UDPRange: "53"},
		},
		{
			name:    "invalid ranges default",
			payload: `{"gameFilter":{"mode":"udp","tcpRange":"bad","udpRange":"0-70000"}}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "1024-65535", UDPRange: "1024-65535"},
		},
		{
			name:    "reversed range defaults",
			payload: `{"gameFilter":{"mode":"tcp-udp","tcpRange":"65535-1024","udpRange":"443"}}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterTCPUDP, TCPRange: "1024-65535", UDPRange: "443"},
		},
		{
			name:    "unknown mode defaults off",
			payload: `{"gameFilter":{"mode":"weird","tcpRange":"80","udpRange":"53"}}`,
			want:    contract.GameFilterSettings{Mode: contract.GameFilterOff, TCPRange: "80", UDPRange: "53"},
		},
		{
			name:    "wrong json type defaults",
			payload: `{"gameFilter":"nope"}`,
			want:    contract.DefaultGameFilterSettings(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "engine.json")
			if err := os.WriteFile(path, []byte(tt.payload), 0o600); err != nil {
				t.Fatal(err)
			}
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := store.Get(); got.GameFilter != tt.want {
				t.Fatalf("gameFilter = %+v, want %+v", got.GameFilter, tt.want)
			}
		})
	}
}

func TestSetGameFilterRollsBackOnSaveFailure(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(stateDir, "engine.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	initial := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80", UDPRange: "53"}
	if err := store.SetGameFilter(initial); err != nil {
		t.Fatal(err)
	}
	// Replace the state directory with a file so saveLocked fails.
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateDir, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "443", UDPRange: "50000"}
	if err := store.SetGameFilter(next); err == nil {
		t.Fatal("SetGameFilter succeeded with blocked state dir")
	}
	if got := store.Get().GameFilter; got != initial {
		t.Fatalf("gameFilter after failed save = %+v, want rollback to %+v", got, initial)
	}
}

func TestRecommendedStrategyDefaultsEmptyAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().RecommendedStrategyID; got != "" {
		t.Fatalf("default recommended strategy = %q, want empty", got)
	}

	if err := store.SetRecommendedStrategy("fake-b"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get().RecommendedStrategyID; got != "fake-b" {
		t.Fatalf("reloaded recommended strategy = %q, want fake-b", got)
	}

	if err := reloaded.SetRecommendedStrategy(""); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get().RecommendedStrategyID; got != "" {
		t.Fatalf("cleared recommended strategy = %q, want empty", got)
	}
}

func TestLegacyFileHasEmptyRecommendedStrategy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.json")
	if err := os.WriteFile(path, []byte(`{"strategyId":"alt","autoStart":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Get().RecommendedStrategyID; got != "" {
		t.Fatalf("legacy recommended strategy = %q, want empty", got)
	}
}

func TestSetRecommendedStrategyRollsBackOnSaveFailure(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(stateDir, "engine.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetRecommendedStrategy("fake-a"); err != nil {
		t.Fatal(err)
	}
	// Replace the state directory with a file so saveLocked fails.
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateDir, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SetRecommendedStrategy("fake-b"); err == nil {
		t.Fatal("SetRecommendedStrategy succeeded with blocked state dir")
	}
	if got := store.Get().RecommendedStrategyID; got != "fake-a" {
		t.Fatalf("recommended strategy after failed save = %q, want rollback to fake-a", got)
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
	got := store.Get()
	if got.StrategyID != DefaultStrategyID {
		t.Fatalf("strategy = %q", got.StrategyID)
	}
	if got.GameFilter != contract.DefaultGameFilterSettings() {
		t.Fatalf("gameFilter = %+v, want defaults", got.GameFilter)
	}
}
