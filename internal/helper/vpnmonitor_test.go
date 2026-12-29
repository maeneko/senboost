package helper

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/engine"
)

// vpnStubEngine is a minimal scriptable engine for VPNMonitor tests: it only
// models the status snapshot and the Stop outcome.
type vpnStubEngine struct {
	mu           sync.Mutex
	status       engine.Status
	stopCalls    int
	stopErr      error
	stopDeadline time.Time
	stopHasDL    bool
}

func newVPNStubEngine(state engine.State) *vpnStubEngine {
	return &vpnStubEngine{status: engine.Status{State: state, StrategyID: "general", Backend: "fake"}}
}

func (e *vpnStubEngine) Start(context.Context, string) error { return nil }

func (e *vpnStubEngine) Stop(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopCalls++
	e.stopDeadline, e.stopHasDL = ctx.Deadline()
	if e.stopErr != nil {
		return e.stopErr
	}
	e.status.State = engine.StateOff
	return nil
}

func (e *vpnStubEngine) SetStrategy(string) error                        { return nil }
func (e *vpnStubEngine) SetGameFilter(contract.GameFilterSettings) error { return nil }
func (e *vpnStubEngine) SetObserver(engine.Observer)                     {}

func (e *vpnStubEngine) Status() engine.Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

func (e *vpnStubEngine) Logs() []string { return nil }

func (e *vpnStubEngine) stopCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopCalls
}

func (e *vpnStubEngine) setStopErr(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopErr = err
}

func (e *vpnStubEngine) setState(state engine.State) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status.State = state
}

func TestVPNMonitorStopsEngineWhenVPNIsActive(t *testing.T) {
	stub := newVPNStubEngine(engine.StateOn)
	var stopped []engine.Status
	var logs []string
	monitor := &VPNMonitor{
		Engine:      stub,
		Active:      func() bool { return true },
		StopTimeout: 50 * time.Millisecond,
		OnStop:      func(status engine.Status) { stopped = append(stopped, status) },
		Log:         func(message string) { logs = append(logs, message) },
	}

	if !monitor.Check(context.Background()) {
		t.Fatal("Check() = false, want true after stopping the engine")
	}
	if calls := stub.stopCount(); calls != 1 {
		t.Fatalf("Stop calls = %d, want 1", calls)
	}
	if got := stub.Status().State; got != engine.StateOff {
		t.Fatalf("engine state = %q, want off", got)
	}
	if len(stopped) != 1 {
		t.Fatalf("OnStop calls = %d, want 1", len(stopped))
	}
	if stopped[0].State != engine.StateOn || stopped[0].StrategyID != "general" {
		t.Fatalf("OnStop status = %+v, want the pre-stop On snapshot", stopped[0])
	}
	if len(logs) == 0 {
		t.Fatal("Log was not called for the successful stop")
	}

	// The stop must use its own timeout, not the caller's context: a long
	// parent deadline must not leak into Engine.Stop.
	stub.mu.Lock()
	deadline, hasDeadline := stub.stopDeadline, stub.stopHasDL
	stub.mu.Unlock()
	if !hasDeadline {
		t.Fatal("Stop received a context without a deadline")
	}
	remaining := time.Until(deadline)
	if remaining > 2*time.Second {
		t.Fatalf("Stop deadline is %v away, want the fresh StopTimeout bound", remaining)
	}
}

func TestVPNMonitorLeavesEngineAloneWhenVPNIsInactive(t *testing.T) {
	stub := newVPNStubEngine(engine.StateOn)
	stopped := 0
	monitor := &VPNMonitor{
		Engine: stub,
		Active: func() bool { return false },
		OnStop: func(engine.Status) { stopped++ },
	}
	if monitor.Check(context.Background()) {
		t.Fatal("Check() = true with the VPN inactive")
	}
	if calls := stub.stopCount(); calls != 0 {
		t.Fatalf("Stop calls = %d, want 0", calls)
	}
	if stopped != 0 {
		t.Fatalf("OnStop calls = %d, want 0", stopped)
	}
	if got := stub.Status().State; got != engine.StateOn {
		t.Fatalf("engine state = %q, want on", got)
	}
}

func TestVPNMonitorIgnoresStatesWithNothingToStop(t *testing.T) {
	for _, state := range []engine.State{engine.StateOff, engine.StateError, engine.StateStarting, engine.StateStopping} {
		t.Run(string(state), func(t *testing.T) {
			stub := newVPNStubEngine(state)
			monitor := &VPNMonitor{
				Engine: stub,
				Active: func() bool { return true },
				OnStop: func(engine.Status) { t.Fatal("OnStop called for a non-On state") },
			}
			if monitor.Check(context.Background()) {
				t.Fatalf("Check() = true for state %q", state)
			}
			if calls := stub.stopCount(); calls != 0 {
				t.Fatalf("Stop calls = %d for state %q, want 0", calls, state)
			}
		})
	}
}

func TestVPNMonitorSkipsWhileProbeIsBusy(t *testing.T) {
	stub := newVPNStubEngine(engine.StateOn)
	monitor := &VPNMonitor{
		Engine:    stub,
		Active:    func() bool { return true },
		ProbeBusy: func() bool { return true },
		OnStop:    func(engine.Status) { t.Fatal("OnStop called while the probe is busy") },
	}
	if monitor.Check(context.Background()) {
		t.Fatal("Check() = true while the probe owns the engine")
	}
	if calls := stub.stopCount(); calls != 0 {
		t.Fatalf("Stop calls = %d, want 0", calls)
	}
}

func TestVPNMonitorRetriesAfterStopError(t *testing.T) {
	stub := newVPNStubEngine(engine.StateOn)
	stub.setStopErr(engine.ErrBusy)
	stopped := 0
	var logs []string
	monitor := &VPNMonitor{
		Engine: stub,
		Active: func() bool { return true },
		OnStop: func(engine.Status) { stopped++ },
		Log:    func(message string) { logs = append(logs, message) },
	}

	if monitor.Check(context.Background()) {
		t.Fatal("Check() = true although Stop returned ErrBusy")
	}
	if stopped != 0 {
		t.Fatalf("OnStop calls = %d after a failed stop, want 0", stopped)
	}
	if got := stub.Status().State; got != engine.StateOn {
		t.Fatalf("engine state after failed stop = %q, want on", got)
	}
	if len(logs) == 0 {
		t.Fatal("stop failure was not logged")
	}

	// Next tick: the transition has settled and the stop succeeds.
	stub.setStopErr(nil)
	if !monitor.Check(context.Background()) {
		t.Fatal("Check() = false on retry, want true")
	}
	if calls := stub.stopCount(); calls != 2 {
		t.Fatalf("Stop calls = %d, want 2", calls)
	}
	if stopped != 1 {
		t.Fatalf("OnStop calls = %d, want 1", stopped)
	}
	if got := stub.Status().State; got != engine.StateOff {
		t.Fatalf("engine state after retry = %q, want off", got)
	}

	// A generic error is also retried, never panicking the loop.
	stub.setState(engine.StateOn)
	boom := errors.New("boom")
	stub.setStopErr(boom)
	if monitor.Check(context.Background()) {
		t.Fatal("Check() = true although Stop returned an error")
	}
	if stopped != 1 {
		t.Fatalf("OnStop calls = %d after generic error, want 1", stopped)
	}
}

func TestVPNMonitorRunStopsEngineWhenVPNComesUp(t *testing.T) {
	stub := newVPNStubEngine(engine.StateOn)
	var mu sync.Mutex
	vpnUp := false
	stopped := make(chan engine.Status, 1)
	monitor := &VPNMonitor{
		Engine:      stub,
		Active:      func() bool { mu.Lock(); defer mu.Unlock(); return vpnUp },
		Interval:    5 * time.Millisecond,
		StopTimeout: 200 * time.Millisecond,
		OnStop:      func(status engine.Status) { stopped <- status },
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.Run(ctx)
	}()

	// VPN off: the running engine must stay untouched for several ticks.
	time.Sleep(30 * time.Millisecond)
	if calls := stub.stopCount(); calls != 0 {
		t.Fatalf("Stop calls while VPN is inactive = %d, want 0", calls)
	}

	mu.Lock()
	vpnUp = true
	mu.Unlock()

	select {
	case status := <-stopped:
		if status.State != engine.StateOn {
			t.Fatalf("OnStop status = %+v, want pre-stop On", status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("monitor did not stop the engine after the VPN came up")
	}
	if got := stub.Status().State; got != engine.StateOff {
		t.Fatalf("engine state = %q, want off", got)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}
}

func TestVPNMonitorDefaultsToSenAWGDetection(t *testing.T) {
	t.Run("VPN up via env override", func(t *testing.T) {
		t.Setenv("SENBOOST_SENAWG_RUNNING", "1")
		stub := newVPNStubEngine(engine.StateOn)
		stopped := 0
		monitor := &VPNMonitor{
			Engine: stub,
			OnStop: func(engine.Status) { stopped++ },
		}
		if !monitor.Check(context.Background()) {
			t.Fatal("Check() = false with SENBOOST_SENAWG_RUNNING=1")
		}
		if calls := stub.stopCount(); calls != 1 {
			t.Fatalf("Stop calls = %d, want 1", calls)
		}
		if stopped != 1 {
			t.Fatalf("OnStop calls = %d, want 1", stopped)
		}
	})

	t.Run("VPN down via env override", func(t *testing.T) {
		t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
		stub := newVPNStubEngine(engine.StateOn)
		monitor := &VPNMonitor{Engine: stub}
		if monitor.Check(context.Background()) {
			t.Fatal("Check() = true with SENBOOST_SENAWG_RUNNING=0")
		}
		if calls := stub.stopCount(); calls != 0 {
			t.Fatalf("Stop calls = %d, want 0", calls)
		}
	})
}

func TestVPNMonitorCheckSkipsWhenContextCancelled(t *testing.T) {
	stub := newVPNStubEngine(engine.StateOn)
	monitor := &VPNMonitor{
		Engine: stub,
		Active: func() bool { return true },
		OnStop: func(engine.Status) { t.Fatal("OnStop called with a cancelled context") },
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if monitor.Check(ctx) {
		t.Fatal("Check() = true with a cancelled context")
	}
	if calls := stub.stopCount(); calls != 0 {
		t.Fatalf("Stop calls = %d, want 0", calls)
	}
}
