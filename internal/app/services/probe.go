package services

import (
	"context"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// ProbeService exposes the helper's auto-strategy probe to the UI. Progress
// arrives as probe:state events relayed by the event bus; the methods here
// fetch the snapshot and start or cancel a run.
type ProbeService struct {
	deps Deps
}

// NewProbeService creates the probe service.
func NewProbeService(deps Deps) *ProbeService { return &ProbeService{deps: deps} }

func (s *ProbeService) requestContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

// State returns the helper's current probe snapshot.
func (s *ProbeService) State() (contract.ProbeState, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	st, err := s.deps.Client.ProbeState(ctx)
	if err != nil {
		s.deps.log("app").Warn("probe state request failed", "error", err)
		return st, err
	}
	return st, nil
}

// Start begins probing every strategy; the helper answers with the running
// snapshot and streams progress as probe:state events.
func (s *ProbeService) Start() (contract.ProbeState, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	s.deps.log("app").Info("probe start requested")
	st, err := s.deps.Client.ProbeStart(ctx)
	if err != nil {
		s.deps.log("app").Error("probe start failed", "error", err)
		return st, err
	}
	s.deps.log("app").Info("probe started", "status", string(st.Status), "total", st.Total, "checkTotal", st.CheckTotal)
	return st, nil
}

// Cancel stops the running probe and restores the previous strategy.
func (s *ProbeService) Cancel() (contract.ProbeState, error) {
	ctx, cancel := s.requestContext()
	defer cancel()
	s.deps.log("app").Info("probe cancel requested")
	st, err := s.deps.Client.ProbeCancel(ctx)
	if err != nil {
		s.deps.log("app").Warn("probe cancel failed", "error", err)
		return st, err
	}
	s.deps.log("app").Info("probe cancel sent", "status", string(st.Status))
	return st, nil
}
