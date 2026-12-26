package engine

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

type recorder struct {
	mu     sync.Mutex
	states []State
	logs   []string
}

func (r *recorder) EngineStateChanged(status Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, status.State)
}

func (r *recorder) EngineLog(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs = append(r.logs, line)
}

func TestFakeLifecycle(t *testing.T) {
	fake := newFake()
	fake.SetTransitionDelay(time.Millisecond)
	rec := &recorder{}
	fake.SetObserver(rec)

	ctx := context.Background()
	if err := fake.Start(ctx, "fake-a"); err != nil {
		t.Fatal(err)
	}
	status := fake.Status()
	if status.State != StateOn || status.StrategyID != "fake-a" || status.EnginePID == 0 {
		t.Fatalf("unexpected status after start: %+v", status)
	}
	if status.StartedAt == nil {
		t.Fatal("startedAt is nil")
	}

	if err := fake.SetStrategy("fake-b"); err != nil {
		t.Fatal(err)
	}
	if got := fake.Status().StrategyID; got != "fake-b" {
		t.Fatalf("strategy = %q", got)
	}

	if err := fake.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	status = fake.Status()
	if status.State != StateOff || status.EnginePID != 0 || status.StartedAt != nil {
		t.Fatalf("unexpected status after stop: %+v", status)
	}

	logs := fake.Logs()
	if len(logs) < 4 {
		t.Fatalf("expected logs, got %d", len(logs))
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.states) < 5 {
		t.Fatalf("observer saw %d states: %v", len(rec.states), rec.states)
	}
	if !strings.Contains(strings.Join(rec.logs, "\n"), "fake engine is on") {
		t.Fatalf("missing log: %v", rec.logs)
	}
}

func TestFakeGameFilter(t *testing.T) {
	fake := newFake()
	fake.SetTransitionDelay(time.Millisecond)
	rec := &recorder{}
	fake.SetObserver(rec)

	enabled := contract.GameFilterSettings{Mode: contract.GameFilterTCPUDP, TCPRange: "80,443", UDPRange: "50000-50100"}
	if err := fake.SetGameFilter(enabled); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	stored := fake.gameFilter
	fake.mu.Unlock()
	if stored != enabled {
		t.Fatalf("fake stored gameFilter = %+v, want %+v", stored, enabled)
	}
	off := contract.DefaultGameFilterSettings()
	if err := fake.SetGameFilter(off); err != nil {
		t.Fatal(err)
	}
	logs := strings.Join(fake.Logs(), "\n")
	if !strings.Contains(logs, "game filter: tcp-udp tcp=80,443 udp=50000-50100") ||
		!strings.Contains(logs, "game filter disabled") {
		t.Fatalf("missing game filter logs: %v", fake.Logs())
	}
	rec.mu.Lock()
	states := len(rec.states)
	rec.mu.Unlock()
	if states != 2 {
		t.Fatalf("observer states = %d, want 2", states)
	}
}

func TestStartRequiresStrategy(t *testing.T) {
	fake := newFake()
	if err := fake.Start(context.Background(), ""); err != ErrNoStrategy {
		t.Fatalf("err = %v", err)
	}
}

func TestBusyDuringTransition(t *testing.T) {
	fake := newFake()
	fake.SetTransitionDelay(200 * time.Millisecond)

	done := make(chan error, 1)
	go func() { done <- fake.Start(context.Background(), "fake-a") }()

	deadline := time.Now().Add(time.Second)
	for fake.Status().State != StateStarting && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if err := fake.Start(context.Background(), "fake-b"); err != ErrBusy {
		t.Fatalf("second start err = %v", err)
	}
	if err := fake.Stop(context.Background()); err != ErrBusy {
		t.Fatalf("stop during start err = %v", err)
	}
	if err := fake.SetGameFilter(contract.DefaultGameFilterSettings()); err != ErrBusy {
		t.Fatalf("game filter during start err = %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
