//go:build linux

package engine

import (
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
)

func TestZapretRustGameFilter(t *testing.T) {
	z := NewZapretRust(Config{})
	rec := &recorder{}
	z.SetObserver(rec)

	enabled := contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "1024-65535", UDPRange: "50000-50100"}
	if err := z.SetGameFilter(enabled); err != nil {
		t.Fatal(err)
	}
	z.mu.Lock()
	stored := z.gameFilter
	z.mu.Unlock()
	if stored != enabled {
		t.Fatalf("stored gameFilter = %+v, want %+v", stored, enabled)
	}
	if err := z.SetGameFilter(contract.DefaultGameFilterSettings()); err != nil {
		t.Fatal(err)
	}
	logs := strings.Join(z.Logs(), "\n")
	if !strings.Contains(logs, "game filter: udp tcp=1024-65535 udp=50000-50100") ||
		!strings.Contains(logs, "game filter disabled") {
		t.Fatalf("missing game filter logs: %v", z.Logs())
	}
	rec.mu.Lock()
	states := len(rec.states)
	rec.mu.Unlock()
	if states != 2 {
		t.Fatalf("observer states = %d, want 2", states)
	}

	z.mu.Lock()
	z.status.State = StateStarting
	z.mu.Unlock()
	if err := z.SetGameFilter(enabled); err != ErrBusy {
		t.Fatalf("SetGameFilter during start err = %v, want ErrBusy", err)
	}
}
