package helperclient

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	helper "github.com/maeneko/senboost/internal/helper"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
	"github.com/maeneko/senboost/internal/helper/server"
)

type clientProbeSuite struct {
	count int
	run   func(ctx context.Context) []contract.ProbeCheckResult
}

func (s *clientProbeSuite) Count() int { return s.count }

func (s *clientProbeSuite) Run(ctx context.Context) []contract.ProbeCheckResult { return s.run(ctx) }

func (s *clientProbeSuite) RunWithProgress(ctx context.Context, onProgress func(completed, total int)) []contract.ProbeCheckResult {
	res := s.run(ctx)
	if onProgress != nil {
		total := s.count
		if total <= 0 {
			total = len(res)
		}
		for i := range res {
			onProgress(i+1, total)
		}
	}
	return res
}

func probeChecks(passed []bool) []contract.ProbeCheckResult {
	out := make([]contract.ProbeCheckResult, len(passed))
	for i, ok := range passed {
		out[i] = contract.ProbeCheckResult{ID: fmt.Sprintf("c%d", i), Class: contract.ProbeClassTLS, Label: "C", OK: ok, LatencyMs: 10}
	}
	return out
}

func TestClientProbeCommands(t *testing.T) {
	t.Setenv("SENBOOST_NO_SPAWN", "1")
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")

	addr := filepath.Join("/tmp", fmt.Sprintf("senboost-probe-test-%d.sock", time.Now().UnixNano()))
	if runtime.GOOS == "windows" {
		addr = fmt.Sprintf(`\\.\pipe\senboost-probe-test-%d`, time.Now().UnixNano())
	}
	_ = os.Remove(addr)
	defer os.Remove(addr)

	stateDir := t.TempDir()
	cfg, err := config.Open(filepath.Join(stateDir, "engine.json"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := lists.Open(filepath.Join(stateDir, "lists"))
	if err != nil {
		t.Fatal(err)
	}
	fakeEng := engine.NewFake()
	concrete, ok := fakeEng.(*engine.Fake)
	if !ok {
		t.Fatalf("engine.NewFake() = %T", fakeEng)
	}
	concrete.SetTransitionDelay(time.Millisecond)

	var blockSuite atomic.Bool
	suite := &clientProbeSuite{
		count: 2,
		run: func(ctx context.Context) []contract.ProbeCheckResult {
			if blockSuite.Load() {
				<-ctx.Done()
				return probeChecks([]bool{false, false})
			}
			if concrete.Status().StrategyID == "b" {
				return probeChecks([]bool{true, true})
			}
			return probeChecks([]bool{true, false})
		},
	}

	dispatch := helper.NewDispatch(fakeEng, cfg, store, contract.HelperVersion)
	dispatch.SetProbe(dispatch.NewProbeRunner(helper.ProbeConfig{
		Suite:      suite,
		Strategies: []helper.ProbeStrategy{{ID: "a", Name: "Alpha"}, {ID: "b", Name: "Beta"}},
		Settle:     time.Millisecond,
	}))

	srv := server.New(addr, dispatch, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	defer srv.Close()

	client := New(addr)
	defer client.Close()

	var mu sync.Mutex
	var probePushes []contract.ProbeState
	client.OnPush(func(push contract.Push) {
		if push.Event == contract.EventProbeState && push.Probe != nil {
			mu.Lock()
			probePushes = append(probePushes, *push.Probe)
			mu.Unlock()
		}
	})

	callCtx, callCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer callCancel()

	state, err := client.ProbeState(callCtx)
	if err != nil {
		t.Fatalf("ProbeState: %v", err)
	}
	if state.Status != contract.ProbeIdle {
		t.Fatalf("initial probe state = %+v, want idle", state)
	}

	started, err := client.ProbeStart(callCtx)
	if err != nil {
		t.Fatalf("ProbeStart: %v", err)
	}
	if started.Status != contract.ProbeRunning || started.Total != 2 {
		t.Fatalf("started probe = %+v", started)
	}
	if _, err := client.ProbeStart(callCtx); err == nil {
		t.Fatal("second ProbeStart succeeded, want BUSY")
	} else {
		var pe *contract.Error
		if !errors.As(err, &pe) || pe.Code != contract.CodeBusy {
			t.Fatalf("second ProbeStart error = %v, want BUSY", err)
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	var final contract.ProbeState
	for time.Now().Before(deadline) {
		st, err := client.ProbeState(callCtx)
		if err != nil {
			t.Fatalf("ProbeState poll: %v", err)
		}
		if st.Status == contract.ProbeDone {
			final = st
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if final.Status != contract.ProbeDone {
		t.Fatalf("probe did not finish, last %+v", final)
	}
	if final.BestStrategyID != "b" || !final.Applied || len(final.Results) != 2 || final.Completed != 2 {
		t.Fatalf("final probe = %+v", final)
	}
	if final.Results[0].StrategyID != "a" || final.Results[1].StrategyID != "b" {
		t.Fatalf("results order = %+v", final.Results)
	}
	if cfg.Get().StrategyID != "b" {
		t.Fatalf("persisted strategy = %q, want b", cfg.Get().StrategyID)
	}

	// Progress must also arrive on the watch stream as probe:state pushes.
	pushDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(pushDeadline) {
		mu.Lock()
		seen := len(probePushes)
		last := contract.ProbeState{}
		if seen > 0 {
			last = probePushes[seen-1]
		}
		mu.Unlock()
		if seen > 0 && last.Status == contract.ProbeDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(probePushes) == 0 || probePushes[len(probePushes)-1].Status != contract.ProbeDone {
		t.Errorf("watch probe:state pushes = %+v", probePushes)
	}
	mu.Unlock()

	// Cancel a blocked run.
	blockSuite.Store(true)
	if _, err := client.ProbeStart(callCtx); err != nil {
		t.Fatalf("ProbeStart before cancel: %v", err)
	}
	if _, err := client.ProbeCancel(callCtx); err != nil {
		t.Fatalf("ProbeCancel: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	cancelled := false
	for time.Now().Before(deadline) {
		st, err := client.ProbeState(callCtx)
		if err != nil {
			t.Fatalf("ProbeState after cancel: %v", err)
		}
		if st.Status == contract.ProbeCancelled {
			cancelled = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cancelled {
		t.Fatalf("probe did not reach cancelled, last %+v", final)
	}
	if cfg.Get().StrategyID != "b" {
		t.Fatalf("strategy after cancel = %q, want b", cfg.Get().StrategyID)
	}
}
