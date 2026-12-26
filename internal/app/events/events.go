// Package events is the GUI-side event hub. It keeps a ring buffer of engine
// logs, throttles them and forwards typed payloads to the Wails event bus
// through an injected emitter (the package itself does not import Wails).
package events

import (
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// Emitter is satisfied by a function that calls app.Event.Emit.
type Emitter func(name string, data any)

// LogLimit is the size of the in-memory log ring.
const LogLimit = 200

// Bus fans helper pushes and local UI events out to the frontend.
type Bus struct {
	mu      sync.Mutex
	emitter Emitter

	logs    []string
	pending []string
	timer   *time.Timer

	state contract.EngineStatus
	link  contract.LinkState
	setup contract.SetupProgress
	probe contract.ProbeState
	lists []contract.List
}

// New creates a bus with no emitter; call SetEmitter once the Wails app is
// constructed.
func New() *Bus {
	return &Bus{}
}

// SetEmitter installs the Wails emitter.
func (b *Bus) SetEmitter(fn Emitter) {
	b.mu.Lock()
	b.emitter = fn
	b.mu.Unlock()
}

// HandlePush consumes a watch push.
func (b *Bus) HandlePush(push contract.Push) {
	switch push.Event {
	case contract.EventEngineState:
		if push.Status != nil {
			b.SetState(*push.Status)
		}
	case contract.EventEngineLog:
		b.AddLogs(push.Lines)
	case contract.EventListsChanged:
		b.SetLists(push.Lists)
	case contract.EventProbeState:
		if push.Probe != nil {
			b.EmitProbe(*push.Probe)
		}
	}
}

// SetState caches and emits engine:state.
func (b *Bus) SetState(status contract.EngineStatus) {
	b.mu.Lock()
	b.state = status
	emit := b.emitter
	b.mu.Unlock()
	if emit != nil {
		emit(contract.EventEngineState, status)
	}
}

// State returns the last known engine status.
func (b *Bus) State() contract.EngineStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// EmitLink caches and emits helper:link.
func (b *Bus) EmitLink(link contract.LinkState) {
	b.mu.Lock()
	b.link = link
	emit := b.emitter
	b.mu.Unlock()
	if emit != nil {
		emit(contract.EventHelperLink, link)
	}
}

// Link returns the last known link state.
func (b *Bus) Link() contract.LinkState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.link
}

// AddLogs appends lines to the ring and schedules a throttled engine:log.
func (b *Bus) AddLogs(lines []string) {
	if len(lines) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range lines {
		b.logs = append(b.logs, line)
		b.pending = append(b.pending, line)
	}
	if len(b.logs) > LogLimit {
		b.logs = b.logs[len(b.logs)-LogLimit:]
	}
	if len(b.pending) > LogLimit {
		b.pending = b.pending[len(b.pending)-LogLimit:]
	}
	if b.timer == nil {
		b.timer = time.AfterFunc(120*time.Millisecond, b.flushLogs)
	}
}

// SeedLogs replaces the ring with a status snapshot without emitting.
func (b *Bus) SeedLogs(lines []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(lines) > LogLimit {
		lines = lines[len(lines)-LogLimit:]
	}
	b.logs = append([]string(nil), lines...)
}

// Logs returns a copy of the ring.
func (b *Bus) Logs() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.logs...)
}

func (b *Bus) flushLogs() {
	b.mu.Lock()
	lines := b.pending
	b.pending = nil
	b.timer = nil
	emit := b.emitter
	b.mu.Unlock()
	if len(lines) == 0 || emit == nil {
		return
	}
	emit(contract.EventEngineLog, contract.LogBatch{Lines: lines})
}

// SetLists caches and emits lists:changed.
func (b *Bus) SetLists(lists []contract.List) {
	b.mu.Lock()
	b.lists = lists
	emit := b.emitter
	b.mu.Unlock()
	if emit != nil {
		emit(contract.EventListsChanged, contract.ListsChanged{Lists: lists})
	}
}

// Lists returns the last known lists.
func (b *Bus) Lists() []contract.List {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lists
}

// EmitSetup caches and emits setup:progress.
func (b *Bus) EmitSetup(progress contract.SetupProgress) {
	b.mu.Lock()
	b.setup = progress
	emit := b.emitter
	b.mu.Unlock()
	if emit != nil {
		emit(contract.EventSetupProgress, progress)
	}
}

// Setup returns the last known setup progress.
func (b *Bus) Setup() contract.SetupProgress {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.setup
}

// EmitProbe caches and emits probe:state.
func (b *Bus) EmitProbe(state contract.ProbeState) {
	b.mu.Lock()
	b.probe = state
	emit := b.emitter
	b.mu.Unlock()
	if emit != nil {
		emit(contract.EventProbeState, state)
	}
}

// Probe returns the last known probe snapshot.
func (b *Bus) Probe() contract.ProbeState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.probe
}
