//go:build linux

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// writeFakeTool writes an executable shell script into dir and returns its path.
func writeFakeTool(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeNfqwsEnv prepares an asset root, a fake `nft` and a fake `nfqws` earlier
// in PATH, returning the asset root and the file fake nft appends its argv to.
func fakeNfqwsEnv(t *testing.T) (assetsDir, nftLog string) {
	t.Helper()
	root := fakeNfqwsAssets(t, t.TempDir())
	tools := t.TempDir()
	nftLog = filepath.Join(tools, "nft.log")
	writeFakeTool(t, tools, "nft", "printf '%s\\n' \"$*\" >> '"+nftLog+"'\nif [ \"$1\" = \"-f\" ]; then cat >/dev/null; fi\nexit 0\n")
	writeFakeTool(t, root, "nfqws", "echo \"nfqws fake started: $*\"\nsleep 30\n")
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	return root, nftLog
}

func TestNfqwsStartStopWithFakeTools(t *testing.T) {
	assetsDir, nftLog := fakeNfqwsEnv(t)
	eng := NewNfqws(Config{AssetsDir: assetsDir})
	rec := &recorder{}
	eng.SetObserver(rec)

	if err := eng.Start(context.Background(), "general"); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	status := eng.Status()
	if status.State != StateOn || status.Backend != "nfqws" || status.StrategyID != "general" || status.EnginePID == 0 {
		t.Fatalf("Status() after start = %+v", status)
	}
	if status.StartedAt == nil {
		t.Fatal("StartedAt is nil after start")
	}

	// nft ran the cleanup delete and then the apply with stdin (-f -).
	deadline := time.Now().Add(2 * time.Second)
	for {
		data, err := os.ReadFile(nftLog)
		if err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) >= 2 && lines[0] == "delete table inet zapretunix" && lines[1] == "-f -" {
				break
			}
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(nftLog)
			t.Fatalf("unexpected nft invocations: %q", data)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// nfqws runs with the built argv: qnum + fwmark first, no --wf-* tokens.
	deadline = time.Now().Add(3 * time.Second)
	for {
		logs := strings.Join(eng.Logs(), "\n")
		if strings.Contains(logs, "nfqws fake started: --qnum=220 --dpi-desync-fwmark=0x40000000 ") {
			if strings.Contains(logs, "--wf-tcp=") || strings.Contains(logs, "--wf-udp=") {
				t.Fatalf("--wf-* token passed to nfqws: %s", logs)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nfqws child output not in logs: %s", logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	logs := strings.Join(eng.Logs(), "\n")
	if !strings.Contains(logs, "starting nfqws with strategy Стандартная") ||
		!strings.Contains(logs, "nfqws is on with strategy Стандартная (pid ") {
		t.Fatalf("missing lifecycle log lines: %s", logs)
	}

	if err := eng.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error: %v", err)
	}
	if got := eng.Status(); got.State != StateOff || got.EnginePID != 0 {
		t.Fatalf("Status() after stop = %+v", got)
	}
	logs = strings.Join(eng.Logs(), "\n")
	if !strings.Contains(logs, "stopping nfqws") || !strings.Contains(logs, "nfqws is off") {
		t.Fatalf("missing stop log lines: %s", logs)
	}

	// Stop ran the nft cleanup again (third invocation overall).
	deadline = time.Now().Add(2 * time.Second)
	for {
		data, _ := os.ReadFile(nftLog)
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) >= 3 && lines[2] == "delete table inet zapretunix" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nft cleanup after stop missing: %q", data)
		}
		time.Sleep(10 * time.Millisecond)
	}

	rec.mu.Lock()
	states := append([]State(nil), rec.states...)
	rec.mu.Unlock()
	if len(states) < 3 || states[0] != StateStarting || states[len(states)-1] != StateOff {
		t.Fatalf("observer states = %v, want Starting ... Off", states)
	}
}

func TestNfqwsStartBlockedBySenAWG(t *testing.T) {
	assetsDir, _ := fakeNfqwsEnv(t)
	t.Setenv("SENBOOST_SENAWG_RUNNING", "1")

	eng := NewNfqws(Config{AssetsDir: assetsDir})
	err := eng.Start(context.Background(), "general")
	if !errors.Is(err, ErrSenAWGRunning) {
		t.Fatalf("Start() error = %v, want ErrSenAWGRunning", err)
	}
	if status := eng.Status(); status.State != StateError || status.Error != ErrSenAWGRunning.Error() {
		t.Fatalf("Status() = %+v, want error %q", status, ErrSenAWGRunning.Error())
	}
}

func TestNfqwsStartErrors(t *testing.T) {
	assetsDir, _ := fakeNfqwsEnv(t)
	eng := NewNfqws(Config{AssetsDir: assetsDir})

	if err := eng.Start(context.Background(), " "); !errors.Is(err, ErrNoStrategy) {
		t.Fatalf("Start(blank) = %v, want ErrNoStrategy", err)
	}
	if err := eng.Start(context.Background(), "does-not-exist"); err == nil {
		t.Fatal("Start(unknown strategy) = nil")
	} else if status := eng.Status(); status.State != StateError || !strings.Contains(status.Error, "unknown strategy") {
		t.Fatalf("Status() = %+v", status)
	}

	nftMissing := NewNfqws(Config{AssetsDir: assetsDir})
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty-path"))
	err := nftMissing.Start(context.Background(), "general")
	if err == nil || !strings.Contains(err.Error(), "nft") {
		t.Fatalf("Start() without nft = %v, want nft error", err)
	}
	if status := nftMissing.Status(); status.State != StateError || !strings.Contains(status.Error, "nft") {
		t.Fatalf("Status() = %+v, want nft error state", status)
	}
}

func TestNfqwsSetGameFilter(t *testing.T) {
	n := NewNfqws(Config{})
	rec := &recorder{}
	n.SetObserver(rec)

	enabled := contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "1024-65535", UDPRange: "50000-50100"}
	if err := n.SetGameFilter(enabled); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	stored := n.gameFilter
	n.mu.Unlock()
	if stored != enabled {
		t.Fatalf("stored gameFilter = %+v, want %+v", stored, enabled)
	}
	if err := n.SetGameFilter(contract.DefaultGameFilterSettings()); err != nil {
		t.Fatal(err)
	}
	logs := strings.Join(n.Logs(), "\n")
	if !strings.Contains(logs, "game filter: udp tcp=1024-65535 udp=50000-50100") ||
		!strings.Contains(logs, "game filter disabled") {
		t.Fatalf("missing game filter logs: %v", n.Logs())
	}
	rec.mu.Lock()
	states := len(rec.states)
	rec.mu.Unlock()
	if states != 2 {
		t.Fatalf("observer states = %d, want 2", states)
	}

	n.mu.Lock()
	n.status.State = StateStarting
	n.mu.Unlock()
	if err := n.SetGameFilter(enabled); err != ErrBusy {
		t.Fatalf("SetGameFilter during start err = %v, want ErrBusy", err)
	}
}

func TestNfqwsSetStrategy(t *testing.T) {
	n := NewNfqws(Config{})
	if err := n.SetStrategy(""); !errors.Is(err, ErrNoStrategy) {
		t.Fatalf("SetStrategy(blank) = %v, want ErrNoStrategy", err)
	}
	if err := n.SetStrategy("nope"); err == nil {
		t.Fatal("SetStrategy(unknown) = nil")
	}
	if err := n.SetStrategy("alt"); err != nil {
		t.Fatalf("SetStrategy(alt) = %v", err)
	}
	if got := n.Status(); got.StrategyID != "alt" || got.State != StateOff {
		t.Fatalf("Status() = %+v, want strategy alt, still off", got)
	}
}
