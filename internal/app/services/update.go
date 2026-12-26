package services

import (
	"context"

	"github.com/maeneko/senboost/internal/contract"
)

// UpdateService exposes the in-app updater to the settings screen.
type UpdateService struct {
	deps Deps
}

// NewUpdateService creates the update service.
func NewUpdateService(deps Deps) *UpdateService { return &UpdateService{deps: deps} }

// State returns the current updater snapshot.
func (s *UpdateService) State() contract.UpdateState {
	if s.deps.Update == nil {
		return contract.UpdateState{Status: contract.UpdateIdle, Current: s.deps.Version}
	}
	return s.deps.Update.State()
}

// Check starts a fresh update check in the background and returns the snapshot
// right away; the result arrives as an update:state event. A check that is
// already running is not restarted.
func (s *UpdateService) Check() contract.UpdateState {
	if s.deps.Update == nil {
		return s.State()
	}
	return s.deps.Update.CheckAsync(context.Background())
}

// Update downloads and verifies the available update, then launches the
// installer. Every step reports through update:state events; the call itself
// returns as soon as the work is scheduled.
func (s *UpdateService) Update() error {
	if s.deps.Update == nil {
		return contract.NewError(contract.CodeUpdateUnavailable, "Обновление недоступно.")
	}
	return s.deps.Update.StartUpdate(context.Background())
}
