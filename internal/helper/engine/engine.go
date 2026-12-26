package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// State mirrors contract.EngineState without importing the contract package:
// the engine is a leaf used only by the helper and its callers translate the
// snapshot into the wire contract.
type State string

const (
	StateOff      State = "off"
	StateStarting State = "starting"
	StateOn       State = "on"
	StateStopping State = "stopping"
	StateError    State = "error"
)

// ErrBusy is returned when a start/stop request races a transitional state.
var ErrBusy = errors.New("engine is busy")

// ErrNoStrategy is returned when a strategy id is empty.
var ErrNoStrategy = errors.New("strategy id is required")

// Status is an immutable snapshot of the engine.
type Status struct {
	State      State
	Backend    string
	StrategyID string
	StartedAt  *time.Time
	Error      string
	AutoStart  bool
	EnginePID  int
}

// Observer receives asynchronous engine lifecycle notifications. Calls are
// delivered from the goroutine that caused the change; implementations must
// not block for long.
type Observer interface {
	EngineStateChanged(Status)
	EngineLog(line string)
}

// Engine is the traffic engine abstraction. Stage 0 ships only the fake
// implementation; winws/nfqws/utunws land behind the same interface.
type Engine interface {
	Start(ctx context.Context, strategyID string) error
	Stop(ctx context.Context) error
	SetStrategy(strategyID string) error
	// SetGameFilter applies Flowseal's Game Filter mode and port ranges.
	SetGameFilter(settings contract.GameFilterSettings) error
	Status() Status
	Logs() []string
	SetObserver(Observer)
}

// gameFilterLogLine renders the human-readable engine log line for a Game
// Filter setting.
func gameFilterLogLine(settings contract.GameFilterSettings) string {
	if settings.Mode == contract.GameFilterOff || settings.Mode == "" {
		return "game filter disabled"
	}
	return fmt.Sprintf("game filter: %s tcp=%s udp=%s", settings.Mode, settings.TCPRange, settings.UDPRange)
}
