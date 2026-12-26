package engine

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// Existing fake-engine tests are deterministic even when a SenAWG tunnel is
// active on the developer's machine; tests that need the conflict set the override.
func TestMain(m *testing.M) {
	_ = os.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	os.Exit(m.Run())
}

func TestSenAWGTunnelRunningOverride(t *testing.T) {
	t.Setenv("SENBOOST_SENAWG_RUNNING", "1")
	if !senAWGTunnelRunning() {
		t.Fatal("senAWGTunnelRunning() = false with test override")
	}
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	if senAWGTunnelRunning() {
		t.Fatal("senAWGTunnelRunning() = true with test override off")
	}
}

func TestFakeStartBlockedBySenAWG(t *testing.T) {
	t.Setenv("SENBOOST_SENAWG_RUNNING", "1")
	engine := newFake()
	engine.SetTransitionDelay(1 * time.Millisecond)
	err := engine.Start(context.Background(), "alt")
	if !errors.Is(err, ErrSenAWGRunning) {
		t.Fatalf("Start() error = %v, want ErrSenAWGRunning", err)
	}
	if status := engine.Status(); status.State != StateError || status.Error != ErrSenAWGRunning.Error() {
		t.Fatalf("Status() = %+v, want error %q", status, ErrSenAWGRunning.Error())
	}
}
