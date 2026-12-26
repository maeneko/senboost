package helper

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
)

func waitDispatchProbe(t *testing.T, d *Dispatch, pred func(contract.ProbeState) bool) contract.ProbeState {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp := d.Handle(context.Background(), contract.Request{Seq: 99, Cmd: contract.CmdProbeState})
		if resp.OK && resp.Probe != nil && pred(*resp.Probe) {
			return *resp.Probe
		}
		time.Sleep(5 * time.Millisecond)
	}
	resp := d.Handle(context.Background(), contract.Request{Seq: 99, Cmd: contract.CmdProbeState})
	t.Fatalf("probe condition not met, last response %+v", resp.Probe)
	return contract.ProbeState{}
}

func TestDispatchProbeCommandsAndBusyGuard(t *testing.T) {
	fakeEng := engine.NewFake()
	concrete, ok := fakeEng.(*engine.Fake)
	if !ok {
		t.Fatalf("engine.NewFake() = %T, want *engine.Fake", fakeEng)
	}
	concrete.SetTransitionDelay(time.Millisecond)
	var blockSuite atomic.Bool
	suite := &fakeProbeSuite{
		count: 2,
		run: func(ctx context.Context) []contract.ProbeCheckResult {
			if blockSuite.Load() {
				<-ctx.Done()
				return checks([]bool{false, false}, nil)
			}
			if concrete.Status().StrategyID == "b" {
				return checks([]bool{true, true}, []int64{10, 5})
			}
			return checks([]bool{true, false}, []int64{20})
		},
	}

	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	dir := t.TempDir()
	cfg, err := config.Open(filepath.Join(dir, "engine.json"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := lists.Open(filepath.Join(dir, "lists"))
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatch(fakeEng, cfg, store, "test")
	d.SetProbe(d.NewProbeRunner(ProbeConfig{
		Suite:      suite,
		Strategies: []ProbeStrategy{{ID: "a", Name: "Alpha"}, {ID: "b", Name: "Beta"}},
		Settle:     time.Millisecond,
	}))
	ctx := context.Background()

	stateResp := d.Handle(ctx, contract.Request{Seq: 1, Cmd: contract.CmdProbeState})
	if !stateResp.OK || stateResp.Probe == nil || stateResp.Probe.Status != contract.ProbeIdle {
		t.Fatalf("probe-state = %+v", stateResp)
	}

	ch, unsubscribe := d.Subscribe()
	defer unsubscribe()

	startResp := d.Handle(ctx, contract.Request{Seq: 2, Cmd: contract.CmdProbeStart})
	if !startResp.OK || startResp.Probe == nil || startResp.Probe.Status != contract.ProbeRunning || startResp.Probe.Total != 2 {
		t.Fatalf("probe-start = %+v", startResp)
	}

	for _, cmd := range []contract.Request{
		{Seq: 3, Cmd: contract.CmdUp, StrategyID: "a"},
		{Seq: 4, Cmd: contract.CmdDown},
		{Seq: 5, Cmd: contract.CmdSetStrategy, StrategyID: "a"},
		{Seq: 12, Cmd: contract.CmdGameFilterSet, GameFilter: &contract.GameFilterSettings{
			Mode: contract.GameFilterTCPUDP, TCPRange: "1024-65535", UDPRange: "1024-65535",
		}},
	} {
		resp := d.Handle(ctx, cmd)
		if resp.OK || resp.Code != contract.CodeBusy {
			t.Fatalf("%s during probe = %+v, want BUSY", cmd.Cmd, resp)
		}
		if cmd.Cmd == contract.CmdGameFilterSet && !strings.Contains(resp.Message, "Идёт подбор стратегии") {
			t.Fatalf("probe busy message = %q, want Russian hint", resp.Message)
		}
	}
	autoResp := d.Handle(ctx, contract.Request{Seq: 6, Cmd: contract.CmdAutostartSet, Enabled: true})
	if !autoResp.OK {
		t.Fatalf("autostart-set during probe = %+v, want allowed", autoResp)
	}
	if !cfg.Get().AutoStart {
		t.Fatalf("autoStart was not persisted")
	}
	if second := d.Handle(ctx, contract.Request{Seq: 7, Cmd: contract.CmdProbeStart}); second.OK || second.Code != contract.CodeBusy {
		t.Fatalf("second probe-start = %+v, want BUSY", second)
	}

	final := waitDispatchProbe(t, d, func(s contract.ProbeState) bool { return s.Status == contract.ProbeDone })
	if final.BestStrategyID != "b" || !final.Applied || len(final.Results) != 2 || final.Completed != 2 {
		t.Fatalf("final probe = %+v", final)
	}
	if cfg.Get().StrategyID != "b" {
		t.Fatalf("persisted strategy = %q, want b", cfg.Get().StrategyID)
	}

	var probePushes []contract.ProbeState
	enginePushes := 0
drain:
	for {
		select {
		case push := <-ch:
			if push.Event == contract.EventProbeState && push.Probe != nil {
				if !push.OK {
					t.Errorf("probe push OK = false: %+v", push)
				}
				probePushes = append(probePushes, *push.Probe)
			}
			if push.Event == contract.EventEngineState && push.Status != nil {
				enginePushes++
			}
		default:
			break drain
		}
	}
	if len(probePushes) == 0 {
		t.Fatal("no probe:state pushes on the watch stream")
	}
	if probePushes[0].Status != contract.ProbeRunning {
		t.Errorf("first probe push status = %q, want running", probePushes[0].Status)
	}
	if last := probePushes[len(probePushes)-1]; last.Status != contract.ProbeDone || last.BestStrategyID != "b" {
		t.Errorf("last probe push = %+v", last)
	}
	if enginePushes == 0 {
		t.Error("engine:state pushes missing during probe")
	}

	// Cancel path: block the suite so the run cannot finish on its own.
	blockSuite.Store(true)
	if resp := d.Handle(ctx, contract.Request{Seq: 8, Cmd: contract.CmdProbeStart}); !resp.OK || resp.Probe.Status != contract.ProbeRunning {
		t.Fatalf("probe-start before cancel = %+v", resp)
	}
	cancelResp := d.Handle(ctx, contract.Request{Seq: 9, Cmd: contract.CmdProbeCancel})
	if !cancelResp.OK || cancelResp.Probe == nil {
		t.Fatalf("probe-cancel = %+v", cancelResp)
	}
	cancelled := waitDispatchProbe(t, d, func(s contract.ProbeState) bool { return s.Status == contract.ProbeCancelled })
	if cancelled.Applied || len(cancelled.Results) != 0 {
		t.Fatalf("cancelled probe = %+v", cancelled)
	}
	if cfg.Get().StrategyID != "b" {
		t.Fatalf("strategy after cancel = %q, want b", cfg.Get().StrategyID)
	}
	// After the run is over the engine commands work again.
	if resp := d.Handle(ctx, contract.Request{Seq: 10, Cmd: contract.CmdUp, StrategyID: "a"}); !resp.OK || resp.Status == nil || resp.Status.State != contract.StateOn {
		t.Fatalf("up after cancel = %+v", resp)
	}
	if resp := d.Handle(ctx, contract.Request{Seq: 11, Cmd: contract.CmdDown}); !resp.OK || resp.Status == nil || resp.Status.State != contract.StateOff {
		t.Fatalf("down after cancel = %+v", resp)
	}
}

func TestDispatchProbeCommandsWithoutRunner(t *testing.T) {
	cfg, err := config.Open(filepath.Join(t.TempDir(), "engine.json"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := lists.Open(filepath.Join(t.TempDir(), "lists"))
	if err != nil {
		t.Fatal(err)
	}
	d := NewDispatch(engine.NewFake(), cfg, store, "test")
	d.Probe = nil
	for _, cmd := range []string{contract.CmdProbeState, contract.CmdProbeStart, contract.CmdProbeCancel} {
		resp := d.Handle(context.Background(), contract.Request{Seq: 1, Cmd: cmd})
		if resp.OK || resp.Code != contract.CodeEngineFailed {
			t.Fatalf("%s without runner = %+v, want ENGINE_FAILED", cmd, resp)
		}
	}
}
