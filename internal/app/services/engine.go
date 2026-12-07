package services

import (
	"context"
	"time"

	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/contract"
)

// EngineService is bound to the home screen.
type EngineService struct {
	deps Deps
}

// NewEngineService creates the engine service.
func NewEngineService(deps Deps) *EngineService { return &EngineService{deps: deps} }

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

// Start turns the engine on with the given strategy (empty uses the saved one).
func (s *EngineService) Start(strategyID string) (contract.EngineStatus, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	status, err := s.deps.Client.Up(ctx, strategyID)
	if err != nil {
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
