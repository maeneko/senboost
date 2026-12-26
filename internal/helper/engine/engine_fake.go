package engine

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

const fakeLogLimit = 200

// Fake is a deterministic engine used by the walking skeleton and tests. It
// changes state with short delays and records log lines; it never touches the
// network.
type Fake struct {
	mu         sync.Mutex
	observer   Observer
	status     Status
	logs       []string
	gameFilter contract.GameFilterSettings

	// transitionDelay is configurable for tests (default 40ms).
	transitionDelay time.Duration
}

// newFake creates a fake engine in the off state. The public constructor is
// engine.NewFake in factory.go; tests use the concrete type directly.
func newFake() *Fake {
	return &Fake{
		status:          Status{State: StateOff, Backend: "fake", EnginePID: 0},
		gameFilter:      contract.DefaultGameFilterSettings(),
		transitionDelay: 40 * time.Millisecond,
	}
}

// SetTransitionDelay speeds up or slows down state transitions in tests.
func (f *Fake) SetTransitionDelay(d time.Duration) {
	f.mu.Lock()
	f.transitionDelay = d
	f.mu.Unlock()
}

func (f *Fake) SetObserver(o Observer) {
	f.mu.Lock()
	f.observer = o
	f.mu.Unlock()
}

func (f *Fake) Status() Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *Fake) Logs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.logs))
	copy(out, f.logs)
	return out
}

func (f *Fake) Start(ctx context.Context, strategyID string) error {
	if strategyID == "" {
		return ErrNoStrategy
	}
	if senAWGTunnelRunning() {
		f.fail(ErrSenAWGRunning)
		return ErrSenAWGRunning
	}
	f.mu.Lock()
	if f.status.State == StateStarting || f.status.State == StateStopping {
		f.mu.Unlock()
		return ErrBusy
	}
	f.status.State = StateStarting
	f.status.StrategyID = strategyID
	f.status.Error = ""
	f.status.StartedAt = nil
	f.status.EnginePID = 0
	delay := f.transitionDelay
	f.emitLogLocked("starting fake engine with strategy " + strategyID)
	f.emitStateLocked()
	f.mu.Unlock()

	if err := sleep(ctx, delay); err != nil {
		f.fail(err)
		return err
	}

	f.mu.Lock()
	now := time.Now()
	f.status.State = StateOn
	f.status.StartedAt = &now
	f.status.EnginePID = os.Getpid()
	f.emitLogLocked("fake engine is on")
	f.emitStateLocked()
	f.mu.Unlock()
	return nil
}

func (f *Fake) Stop(ctx context.Context) error {
	f.mu.Lock()
	if f.status.State == StateOff {
		f.mu.Unlock()
		return nil
	}
	if f.status.State == StateStarting || f.status.State == StateStopping {
		f.mu.Unlock()
		return ErrBusy
	}
	f.status.State = StateStopping
	delay := f.transitionDelay
	f.emitLogLocked("stopping fake engine")
	f.emitStateLocked()
	f.mu.Unlock()

	if err := sleep(ctx, delay); err != nil {
		f.fail(err)
		return err
	}

	f.mu.Lock()
	f.status.State = StateOff
	f.status.StartedAt = nil
	f.status.EnginePID = 0
	f.status.Error = ""
	f.emitLogLocked("fake engine is off")
	f.emitStateLocked()
	f.mu.Unlock()
	return nil
}

func (f *Fake) SetStrategy(strategyID string) error {
	if strategyID == "" {
		return ErrNoStrategy
	}
	f.mu.Lock()
	f.status.StrategyID = strategyID
	f.emitLogLocked("strategy set to " + strategyID)
	f.emitStateLocked()
	f.mu.Unlock()
	return nil
}

// SetGameFilter stores the Game Filter settings for parity with the real
// engine. The fake has no port ranges, so it only logs and emits the new state.
func (f *Fake) SetGameFilter(settings contract.GameFilterSettings) error {
	f.mu.Lock()
	if f.status.State == StateStarting || f.status.State == StateStopping {
		f.mu.Unlock()
		return ErrBusy
	}
	f.gameFilter = settings
	f.emitLogLocked(gameFilterLogLine(settings))
	f.emitStateLocked()
	f.mu.Unlock()
	return nil
}

func (f *Fake) fail(err error) {
	f.mu.Lock()
	f.status.State = StateError
	f.status.Error = err.Error()
	f.emitLogLocked("fake engine error: " + err.Error())
	f.emitStateLocked()
	f.mu.Unlock()
}

func (f *Fake) emitLogLocked(line string) {
	stamp := time.Now().Format("15:04:05")
	entry := stamp + " " + line
	f.logs = append(f.logs, entry)
	if len(f.logs) > fakeLogLimit {
		f.logs = f.logs[len(f.logs)-fakeLogLimit:]
	}
	if f.observer != nil {
		f.observer.EngineLog(entry)
	}
}

func (f *Fake) emitStateLocked() {
	if f.observer != nil {
		f.observer.EngineStateChanged(f.status)
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
