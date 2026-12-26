package services

import (
	"errors"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
)

func TestUpdateServiceWithoutUpdater(t *testing.T) {
	service := NewUpdateService(Deps{Version: "1.0.0"})
	state := service.State()
	if state.Status != contract.UpdateIdle || state.Current != "1.0.0" {
		t.Fatalf("state = %+v", state)
	}
	if got := service.Check(); got.Status != contract.UpdateIdle {
		t.Fatalf("check = %+v", got)
	}
	var pe *contract.Error
	if err := service.Update(); !errors.As(err, &pe) || pe.Code != contract.CodeUpdateUnavailable {
		t.Fatalf("update error = %v, want UPDATE_UNAVAILABLE", err)
	}
}
