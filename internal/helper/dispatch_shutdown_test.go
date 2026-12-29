package helper

import (
	"context"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/engine"
)

func TestDispatchShutdownDefaultAcknowledges(t *testing.T) {
	d, _, _ := newGameFilterDispatch(t, engine.NewFake())
	called := 0
	d.Shutdown = func() { called++ }

	resp := d.Handle(context.Background(), contract.Request{Seq: 7, Cmd: contract.CmdShutdown})
	if !resp.OK {
		t.Fatalf("shutdown = %+v, want OK in console mode", resp)
	}
	// Handle only acknowledges; the server invokes Shutdown after flushing.
	if called != 0 {
		t.Fatalf("Shutdown called %d times by Handle, want 0", called)
	}
}

func TestDispatchShutdownRefusedInServiceMode(t *testing.T) {
	d, _, _ := newGameFilterDispatch(t, engine.NewFake())
	d.RefuseShutdown = true
	called := 0
	d.Shutdown = func() { called++ }

	resp := d.Handle(context.Background(), contract.Request{Seq: 8, Cmd: contract.CmdShutdown})
	if resp.OK {
		t.Fatalf("shutdown = %+v, want refusal when RefuseShutdown is set", resp)
	}
	if resp.Code != contract.CodeNoAccess {
		t.Fatalf("shutdown code = %q, want %q", resp.Code, contract.CodeNoAccess)
	}
	if called != 0 {
		t.Fatalf("Shutdown called %d times, want 0", called)
	}
}
