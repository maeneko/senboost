package services

import (
	"context"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/senawg"
	"github.com/maeneko/senboost/internal/strategies"
)

// StrategyInfo is one entry of the strategy picker.
type StrategyInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Profiles int    `json:"profiles"`
}

// EngineService is bound to the home screen.
type EngineService struct {
	deps Deps

	// SenAWG detection state: transitions are logged once, not on every poll.
	senawgMu      sync.Mutex
	senawgKnown   bool
	senawgRunning bool
}

// NewEngineService creates the engine service.
func NewEngineService(deps Deps) *EngineService { return &EngineService{deps: deps} }

// Strategies lists the built-in Flowseal strategies for the strategy picker.
// The UI shows Name and submits ID; Profiles is the number of winws2 profiles
// (--new blocks) in the strategy, shown as a secondary line in the picker.
func (s *EngineService) Strategies() []StrategyInfo {
	all := strategies.All()
	out := make([]StrategyInfo, len(all))
	for i, strategy := range all {
		profiles := 1
		for _, arg := range strategy.Args {
			if arg == "--new" {
				profiles++
			}
		}
		out[i] = StrategyInfo{ID: strategy.ID, Name: strategy.Name, Profiles: profiles}
	}
	return out
}

func (s *EngineService) requestContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// Status returns the current engine snapshot.
func (s *EngineService) Status() (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, logs, err := s.deps.Client.Status(ctx)
	if err != nil {
		return contract.EngineStatus{}, err
	}
	s.deps.Bus.SetState(status)
	s.deps.Bus.SeedLogs(logs)
	return status, nil
}

// SenAWGRunning reports whether SenAWG's VPN tunnel is active; the engine
// refuses to start while it is, and the home card shows the hint. An open
// SenAWG window with the VPN switched off does not count.
func (s *EngineService) SenAWGRunning() bool {
	running := senawg.Running()
	s.senawgMu.Lock()
	first := !s.senawgKnown
	changed := first || s.senawgRunning != running
	s.senawgKnown = true
	s.senawgRunning = running
	s.senawgMu.Unlock()
	if changed {
		switch {
		case running:
			s.deps.log("app").Info("SenAWG VPN detected", "state", "active")
		case !first:
			s.deps.log("app").Info("SenAWG VPN no longer active")
		}
	}
	return running
}

// Start turns the engine on with the given strategy (empty uses the saved one).
func (s *EngineService) Start(strategyID string) (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, err := s.deps.Client.Up(ctx, strategyID)
	if err != nil {
		s.deps.log("app").Error("engine start failed", "strategy", strategyID, "error", err)
		return contract.EngineStatus{}, err
	}
	s.deps.Bus.SetState(status)
	return status, nil
}

// Stop turns the engine off.
func (s *EngineService) Stop() (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, err := s.deps.Client.Down(ctx)
	if err != nil {
		s.deps.log("app").Error("engine stop failed", "error", err)
		return contract.EngineStatus{}, err
	}
	s.deps.Bus.SetState(status)
	return status, nil
}

// SetStrategy persists the selected strategy without restarting the engine.
func (s *EngineService) SetStrategy(strategyID string) (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, err := s.deps.Client.SetStrategy(ctx, strategyID)
	if err != nil {
		return contract.EngineStatus{}, err
	}
	s.deps.Bus.SetState(status)
	return status, nil
}

// SetAutoStart toggles the helper engine's auto-start flag.
func (s *EngineService) SetAutoStart(enabled bool) (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, err := s.deps.Client.SetAutoStart(ctx, enabled)
	if err != nil {
		return contract.EngineStatus{}, err
	}
	s.deps.Bus.SetState(status)
	return status, nil
}

// SetGameFilter applies Flowseal's Game Filter mode and port ranges.
func (s *EngineService) SetGameFilter(settings contract.GameFilterSettings) (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, err := s.deps.Client.SetGameFilter(ctx, settings)
	if err != nil {
		s.deps.log("app").Warn("game filter update failed", "mode", settings.Mode, "error", err)
		return contract.EngineStatus{}, err
	}
	s.deps.Bus.SetState(status)
	return status, nil
}

// Diagnostics bundles status, logs and link state for the home screen.
func (s *EngineService) Diagnostics() helperclient.Diagnostics {
	ctx, cancel := s.requestContext()
	defer cancel()
	diag := s.deps.Client.Diagnostics(ctx)
	if diag.Link.Connected {
		s.deps.Bus.SetState(diag.Status)
		s.deps.Bus.SeedLogs(diag.Logs)
	}
	return diag
}
