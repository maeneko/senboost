package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/strategies"
)

// fakeProbeEngine is a scriptable ProbeEngine for runner tests.
type fakeProbeEngine struct {
	mu             sync.Mutex
	status         engine.Status
	ops            []string
	startErr       map[string]error
	postStartState map[string]engine.State
	postStartErr   map[string]string
	stopErr        error
}

func newFakeProbeEngine() *fakeProbeEngine {
	return &fakeProbeEngine{
		status:         engine.Status{State: engine.StateOff, StrategyID: "prev", Backend: "fake"},
		startErr:       make(map[string]error),
		postStartState: make(map[string]engine.State),
		postStartErr:   make(map[string]string),
	}
}

func (f *fakeProbeEngine) Start(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "start:"+id)
	if err := f.startErr[id]; err != nil {
		f.status.State = engine.StateError
		f.status.StrategyID = id
		f.status.Error = err.Error()
		return err
	}
	f.status.State = engine.StateOn
	f.status.StrategyID = id
	f.status.Error = ""
	if st, ok := f.postStartState[id]; ok {
		f.status.State = st
		f.status.Error = f.postStartErr[id]
	}
	return nil
}

func (f *fakeProbeEngine) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "stop")
	if f.stopErr != nil {
		return f.stopErr
	}
	f.status.State = engine.StateOff
	f.status.Error = ""
	return nil
}

func (f *fakeProbeEngine) SetStrategy(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, "set:"+id)
	f.status.StrategyID = id
	return nil
}

func (f *fakeProbeEngine) Status() engine.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeProbeEngine) Ops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ops...)
}

func (f *fakeProbeEngine) setState(state engine.State, strategy string) {
	f.mu.Lock()
	f.status.State = state
	f.status.StrategyID = strategy
	f.mu.Unlock()
}

type fakeProbeSuite struct {
	count int
	run   func(ctx context.Context) []contract.ProbeCheckResult
}

func (s *fakeProbeSuite) Count() int { return s.count }

func (s *fakeProbeSuite) Run(ctx context.Context) []contract.ProbeCheckResult {
	if s.run == nil {
		return nil
	}
	return s.run(ctx)
}

// RunWithProgress runs the fake checks and reports each returned check as
// finished, matching the real suite's 1..total callback sequence.
func (s *fakeProbeSuite) RunWithProgress(ctx context.Context, onProgress func(completed, total int)) []contract.ProbeCheckResult {
	res := s.Run(ctx)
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

type probeRecorder struct {
	mu     sync.Mutex
	states []contract.ProbeState
}

func (p *probeRecorder) add(state contract.ProbeState) {
	p.mu.Lock()
	p.states = append(p.states, state)
	p.mu.Unlock()
}

func (p *probeRecorder) all() []contract.ProbeState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]contract.ProbeState(nil), p.states...)
}

func openProbeConfig(t *testing.T, initial string) *config.Store {
	t.Helper()
	store, err := config.Open(filepath.Join(t.TempDir(), "engine.json"))
	if err != nil {
		t.Fatal(err)
	}
	if initial != "" && initial != store.Get().StrategyID {
		if err := store.SetStrategy(initial); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func checks(passed []bool, latencies []int64) []contract.ProbeCheckResult {
	out := make([]contract.ProbeCheckResult, len(passed))
	for i, ok := range passed {
		lat := int64(10)
		if i < len(latencies) {
			lat = latencies[i]
		}
		detail := ""
		if !ok {
			detail = "таймаут"
		}
		out[i] = contract.ProbeCheckResult{
			ID:        fmt.Sprintf("check-%d", i+1),
			Class:     contract.ProbeClassTLS,
			Label:     fmt.Sprintf("Проверка %d", i+1),
			OK:        ok,
			LatencyMs: lat,
			Detail:    detail,
		}
	}
	return out
}

// suiteByStrategy answers checks based on the strategy the engine currently has
// active, so one fake suite serves every strategy of the runner.
func suiteByStrategy(count int, eng *fakeProbeEngine, byID map[string][]contract.ProbeCheckResult) *fakeProbeSuite {
	return &fakeProbeSuite{
		count: count,
		run: func(ctx context.Context) []contract.ProbeCheckResult {
			id := eng.Status().StrategyID
			return byID[id]
		},
	}
}

func newProbeTestRunner(t *testing.T, eng *fakeProbeEngine, cfg *config.Store, list []ProbeStrategy, suite ProbeSuite) (*ProbeRunner, *probeRecorder) {
	t.Helper()
	rec := &probeRecorder{}
	runner := NewProbeRunner(ProbeConfig{
		Engine:     eng,
		Config:     cfg,
		Suite:      suite,
		Strategies: list,
		Settle:     time.Millisecond,
		Broadcast:  rec.add,
	})
	return runner, rec
}

var threeStrategies = []ProbeStrategy{
	{ID: "a", Name: "Alpha"},
	{ID: "b", Name: "Beta"},
	{ID: "c", Name: "Gamma"},
}

func waitProbe(t *testing.T, r *ProbeRunner, pred func(contract.ProbeState) bool) contract.ProbeState {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := r.State()
		if pred(st) {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("probe condition not met, last state %+v", r.State())
	return contract.ProbeState{}
}

func assertSameStartedAt(t *testing.T, start, final contract.ProbeState) {
	t.Helper()
	if start.StartedAt == nil {
		t.Fatalf("start snapshot has nil StartedAt: %+v", start)
	}
	if final.StartedAt == nil {
		t.Fatalf("final snapshot has nil StartedAt: %+v", final)
	}
	if !final.StartedAt.Equal(*start.StartedAt) {
		t.Fatalf("final StartedAt = %v, want %v", *final.StartedAt, *start.StartedAt)
	}
}

func waitProbeDone(t *testing.T, r *ProbeRunner) contract.ProbeState {
	t.Helper()
	return waitProbe(t, r, func(s contract.ProbeState) bool { return s.Status != contract.ProbeRunning })
}

func TestDefaultProbeRunnerUsesCatalog(t *testing.T) {
	r := NewProbeRunner(ProbeConfig{})
	all := strategies.All()
	if len(r.strategies) != len(all) || len(all) == 0 {
		t.Fatalf("strategies = %d, catalog = %d", len(r.strategies), len(all))
	}
	if r.strategies[0].ID != all[0].ID || r.strategies[0].Name != all[0].Name {
		t.Fatalf("first strategy = %+v, want %+v", r.strategies[0], all[0])
	}
	if r.settle != defaultProbeSettle {
		t.Fatalf("settle = %v, want %v", r.settle, defaultProbeSettle)
	}
	st := r.State()
	if st.Status != contract.ProbeIdle || st.Results == nil {
		t.Fatalf("initial state = %+v", st)
	}
}

func TestProbeRunnerPicksBestByScoreThenLatency(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(3, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, true, false}, []int64{10, 10}),
		"b": checks([]bool{true, true, true}, []int64{50, 40, 30}),
		"c": checks([]bool{true, true, true}, []int64{100, 90, 80}),
	})
	runner, rec := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)

	start, err := runner.Start()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if start.Status != contract.ProbeRunning || start.Total != 3 || start.Completed != 0 || len(start.Results) != 0 {
		t.Fatalf("start snapshot = %+v", start)
	}
	if start.WasRunning || start.StartedAt == nil || start.FinishedAt != nil {
		t.Fatalf("start flags = %+v", start)
	}

	final := waitProbeDone(t, runner)
	assertSameStartedAt(t, start, final)
	if final.Status != contract.ProbeDone {
		t.Fatalf("final status = %q, want done (%+v)", final.Status, final)
	}
	if final.Completed != 3 || final.Total != 3 || len(final.Results) != 3 {
		t.Fatalf("final counters = %+v", final)
	}
	if final.BestStrategyID != "b" || final.BestName != "Beta" {
		t.Fatalf("best = %q/%q, want b/Beta", final.BestStrategyID, final.BestName)
	}
	if !final.Applied || final.WasRunning || final.Error != "" {
		t.Fatalf("final apply flags = %+v", final)
	}
	if final.Current != "" || final.CurrentName != "" || final.FinishedAt == nil {
		t.Fatalf("final current/finished = %+v", final)
	}
	for i, wantID := range []string{"a", "b", "c"} {
		if final.Results[i].StrategyID != wantID {
			t.Errorf("results[%d] = %q, want %q", i, final.Results[i].StrategyID, wantID)
		}
		if final.Results[i].Total != 3 || !final.Results[i].Started {
			t.Errorf("results[%d] = %+v", i, final.Results[i])
		}
	}
	if final.Results[0].Score != 2 || final.Results[1].Score != 3 || final.Results[2].Score != 3 {
		t.Fatalf("scores = %d, %d, %d", final.Results[0].Score, final.Results[1].Score, final.Results[2].Score)
	}
	if cfg.Get().StrategyID != "b" {
		t.Fatalf("persisted strategy = %q, want b", cfg.Get().StrategyID)
	}
	ops := eng.Ops()
	wantOps := []string{"start:a", "stop", "start:b", "stop", "start:c", "stop", "set:b"}
	if len(ops) != len(wantOps) {
		t.Fatalf("engine ops = %v, want %v", ops, wantOps)
	}
	for i := range wantOps {
		if ops[i] != wantOps[i] {
			t.Fatalf("engine ops = %v, want %v", ops, wantOps)
		}
	}
	engStatus := eng.Status()
	if engStatus.State != engine.StateOff || engStatus.StrategyID != "b" {
		t.Fatalf("engine final status = %+v", engStatus)
	}

	events := rec.all()
	if len(events) < 4 {
		t.Fatalf("events = %d, want at least start/current/result/done", len(events))
	}
	if events[0].Status != contract.ProbeRunning {
		t.Errorf("first event status = %q, want running", events[0].Status)
	}
	if last := events[len(events)-1]; last.Status != contract.ProbeDone || last.BestStrategyID != "b" {
		t.Errorf("last event = %+v", last)
	}
	sawCurrent, sawCompleted := false, false
	for _, ev := range events {
		if ev.Status == contract.ProbeRunning && ev.Current == "a" && ev.CurrentName == "Alpha" {
			sawCurrent = true
		}
		if ev.Status == contract.ProbeRunning && ev.Completed == 1 && len(ev.Results) == 1 {
			sawCompleted = true
		}
	}
	if !sawCurrent || !sawCompleted {
		t.Errorf("events missing current/completed transitions: current=%v completed=%v", sawCurrent, sawCompleted)
	}
}

func TestProbeRunnerScoreBeatsLatency(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(3, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, true, true}, []int64{500, 500, 500}),
		"b": checks([]bool{true, true, false}, []int64{10, 10}),
	})
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.BestStrategyID != "a" || final.Results[0].Score != 3 || final.Results[1].Score != 2 {
		t.Fatalf("best = %q results = %+v", final.BestStrategyID, final.Results)
	}
}

func TestProbeRunnerUsesDynamicTotals(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(6, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, false, true, true, false, true}, nil),
		"b": checks([]bool{true, true, true, true, true, true}, nil),
	})
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.Total != 2 || final.Completed != 2 {
		t.Fatalf("state counters = %+v", final)
	}
	if len(final.Results) != 2 || final.Results[0].Total != 6 || final.Results[0].Score != 4 || final.Results[1].Score != 6 {
		t.Fatalf("results = %+v", final.Results)
	}
	if final.BestStrategyID != "b" {
		t.Fatalf("best = %q", final.BestStrategyID)
	}
}

func TestProbeRunnerRestartsEngineWhenItWasRunning(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	eng.setState(engine.StateOn, "prev")
	suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, false}, nil),
		"b": checks([]bool{true, true}, nil),
	})
	runner, rec := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
	start, err := runner.Start()
	if err != nil {
		t.Fatal(err)
	}
	if !start.WasRunning {
		t.Fatalf("start snapshot = %+v, want WasRunning", start)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || !final.Applied || !final.WasRunning || final.BestStrategyID != "b" {
		t.Fatalf("final = %+v", final)
	}
	if cfg.Get().StrategyID != "b" {
		t.Fatalf("persisted = %q", cfg.Get().StrategyID)
	}
	ops := eng.Ops()
	if len(ops) == 0 || ops[0] != "stop" {
		t.Fatalf("first op = %v, want stop of the running engine", ops)
	}
	if last := ops[len(ops)-1]; last != "start:b" {
		t.Fatalf("last op = %q, want start:b (ops %v)", last, ops)
	}
	status := eng.Status()
	if status.State != engine.StateOn || status.StrategyID != "b" {
		t.Fatalf("engine final = %+v, want on with b", status)
	}
	if events := rec.all(); len(events) == 0 || !events[0].WasRunning {
		t.Fatalf("first event = %+v", events)
	}
}

func TestProbeRunnerAllChecksFailLeavesStrategy(t *testing.T) {
	t.Run("engine off", func(t *testing.T) {
		cfg := openProbeConfig(t, "prev")
		eng := newFakeProbeEngine()
		suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{
			"a": checks([]bool{false, false}, nil),
			"b": checks([]bool{false, false}, nil),
		})
		runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
		if _, err := runner.Start(); err != nil {
			t.Fatal(err)
		}
		final := waitProbeDone(t, runner)
		if final.Status != contract.ProbeDone || final.Applied {
			t.Fatalf("final = %+v, want done without apply", final)
		}
		if final.BestStrategyID != "a" {
			t.Errorf("best = %q, want first started strategy named", final.BestStrategyID)
		}
		if final.Message == "" {
			t.Errorf("message is empty")
		}
		if cfg.Get().StrategyID != "prev" {
			t.Fatalf("persisted = %q, want prev", cfg.Get().StrategyID)
		}
		ops := eng.Ops()
		if len(ops) == 0 || ops[len(ops)-1] != "set:prev" {
			t.Fatalf("ops = %v, want trailing set:prev", ops)
		}
		if status := eng.Status(); status.State != engine.StateOff || status.StrategyID != "prev" {
			t.Fatalf("engine status = %+v", status)
		}
	})

	t.Run("engine was running restarts previous", func(t *testing.T) {
		cfg := openProbeConfig(t, "prev")
		eng := newFakeProbeEngine()
		eng.setState(engine.StateOn, "prev")
		// Every strategy scores zero so nothing is applied.
		suite := &fakeProbeSuite{count: 2, run: func(ctx context.Context) []contract.ProbeCheckResult {
			return checks([]bool{false, false}, nil)
		}}
		runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
		if _, err := runner.Start(); err != nil {
			t.Fatal(err)
		}
		final := waitProbeDone(t, runner)
		if final.Status != contract.ProbeDone || final.Applied || final.Message == "" {
			t.Fatalf("final = %+v, want done without apply", final)
		}
		if cfg.Get().StrategyID != "prev" {
			t.Fatalf("persisted = %q, want prev", cfg.Get().StrategyID)
		}
		status := eng.Status()
		if status.State != engine.StateOn || status.StrategyID != "prev" {
			t.Fatalf("engine status = %+v, want on with prev", status)
		}
		ops := eng.Ops()
		if len(ops) == 0 || ops[len(ops)-1] != "start:prev" {
			t.Fatalf("ops = %v, want trailing start:prev", ops)
		}
	})
}

func TestProbeRunnerStartFailureAndStateError(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	eng.startErr["a"] = errors.New("ошибка запуска a")
	eng.postStartState["b"] = engine.StateError
	eng.postStartErr["b"] = "процесс завершился"
	suite := suiteByStrategy(1, eng, map[string][]contract.ProbeCheckResult{
		"c": checks([]bool{true}, []int64{25}),
	})
	runner, _ := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || len(final.Results) != 3 {
		t.Fatalf("final = %+v", final)
	}
	r0, r1, r2 := final.Results[0], final.Results[1], final.Results[2]
	if r0.Started || r0.Score != 0 || r0.Total != 1 || r0.Error != "ошибка запуска a" || len(r0.Checks) != 0 {
		t.Errorf("result a = %+v", r0)
	}
	if r1.Started || r1.Score != 0 || r1.Error != "процесс завершился" {
		t.Errorf("result b = %+v", r1)
	}
	if !r2.Started || r2.Score != 1 || r2.Total != 1 || r2.Error != "" || len(r2.Checks) != 1 {
		t.Errorf("result c = %+v", r2)
	}
	if final.BestStrategyID != "c" || !final.Applied {
		t.Errorf("final best/apply = %+v", final)
	}
	if cfg.Get().StrategyID != "c" {
		t.Errorf("persisted = %q, want c", cfg.Get().StrategyID)
	}
}

func TestProbeRunnerSectionSkippedChecksCountOnlyNonSkipped(t *testing.T) {
	suite := &fakeProbeSuite{count: 4, run: func(ctx context.Context) []contract.ProbeCheckResult {
		return []contract.ProbeCheckResult{
			{ID: "p1", OK: true},
			{ID: "p2", OK: false, Detail: "таймаут"},
			{ID: "s1", Skipped: true, OK: false},
			{ID: "s2", Skipped: true, OK: true},
		}
	}}
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if len(final.Results) != 1 {
		t.Fatalf("results = %+v", final.Results)
	}
	res := final.Results[0]
	if res.Total != 2 || res.Score != 1 {
		t.Fatalf("score/total = %d/%d, want 1/2", res.Score, res.Total)
	}
	if !final.Applied || final.BestStrategyID != "a" {
		t.Fatalf("final = %+v", final)
	}
}

func TestProbeRunnerCancelRestoresPreviousStrategy(t *testing.T) {
	t.Run("engine was running", func(t *testing.T) {
		cfg := openProbeConfig(t, "prev")
		eng := newFakeProbeEngine()
		eng.setState(engine.StateOn, "prev")
		entered := make(chan struct{})
		var once sync.Once
		suite := &fakeProbeSuite{count: 2, run: func(ctx context.Context) []contract.ProbeCheckResult {
			once.Do(func() { close(entered) })
			<-ctx.Done()
			return checks([]bool{false, false}, nil)
		}}
		runner, rec := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
		start, err := runner.Start()
		if err != nil {
			t.Fatal(err)
		}
		if start.CheckTotal != 2 || start.CheckCompleted != 0 {
			t.Fatalf("start check progress = %d/%d, want 0/2", start.CheckCompleted, start.CheckTotal)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("probe never reached the suite")
		}
		if _, err := runner.Cancel(); err != nil {
			t.Fatalf("Cancel: %v", err)
		}
		final := waitProbeDone(t, runner)
		assertSameStartedAt(t, start, final)
		if final.Status != contract.ProbeCancelled {
			t.Fatalf("final status = %q, want cancelled (%+v)", final.Status, final)
		}
		if len(final.Results) != 0 || final.Completed != 0 || final.Applied || final.BestStrategyID != "" {
			t.Fatalf("cancelled state = %+v", final)
		}
		if final.Current != "" || final.FinishedAt == nil || !final.WasRunning {
			t.Fatalf("cancelled flags = %+v", final)
		}
		if final.CheckCompleted != 0 || final.CheckTotal != 0 {
			t.Fatalf("cancelled check progress = %d/%d, want 0/0", final.CheckCompleted, final.CheckTotal)
		}
		if cfg.Get().StrategyID != "prev" {
			t.Fatalf("persisted = %q, want prev", cfg.Get().StrategyID)
		}
		status := eng.Status()
		if status.State != engine.StateOn || status.StrategyID != "prev" {
			t.Fatalf("engine status = %+v, want on with prev", status)
		}
		ops := eng.Ops()
		if last := ops[len(ops)-1]; last != "start:prev" {
			t.Fatalf("last op = %q, want start:prev (ops %v)", last, ops)
		}
		events := rec.all()
		if last := events[len(events)-1]; last.Status != contract.ProbeCancelled {
			t.Fatalf("last event = %+v, want cancelled", last)
		}
	})

	t.Run("engine was off", func(t *testing.T) {
		cfg := openProbeConfig(t, "prev")
		eng := newFakeProbeEngine()
		entered := make(chan struct{})
		var once sync.Once
		suite := &fakeProbeSuite{count: 2, run: func(ctx context.Context) []contract.ProbeCheckResult {
			once.Do(func() { close(entered) })
			<-ctx.Done()
			return checks([]bool{false, false}, nil)
		}}
		runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)
		start, err := runner.Start()
		if err != nil {
			t.Fatal(err)
		}
		<-entered
		if _, err := runner.Cancel(); err != nil {
			t.Fatal(err)
		}
		final := waitProbeDone(t, runner)
		assertSameStartedAt(t, start, final)
		if final.Status != contract.ProbeCancelled || final.WasRunning {
			t.Fatalf("final = %+v", final)
		}
		if final.CheckCompleted != 0 || final.CheckTotal != 0 {
			t.Fatalf("cancelled check progress = %d/%d, want 0/0", final.CheckCompleted, final.CheckTotal)
		}
		status := eng.Status()
		if status.State != engine.StateOff || status.StrategyID != "prev" {
			t.Fatalf("engine status = %+v, want off with prev", status)
		}
		for _, op := range eng.Ops() {
			if op == "start:prev" {
				t.Fatalf("engine was restarted although it was off: %v", eng.Ops())
			}
		}
		if cfg.Get().StrategyID != "prev" {
			t.Fatalf("persisted = %q", cfg.Get().StrategyID)
		}
	})
}

func TestProbeRunnerBusyAndCancelIdle(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	suite := &fakeProbeSuite{count: 1, run: func(ctx context.Context) []contract.ProbeCheckResult {
		once.Do(func() { close(entered) })
		<-release
		return checks([]bool{true}, nil)
	}}
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)

	if st, err := runner.Cancel(); err != nil || st.Status != contract.ProbeIdle {
		t.Fatalf("Cancel when idle = %+v, %v", st, err)
	}
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	<-entered
	st, err := runner.Start()
	var pe *contract.Error
	if !errors.As(err, &pe) || pe.Code != contract.CodeBusy {
		t.Fatalf("second Start error = %v, want BUSY", err)
	}
	if st.Status != contract.ProbeRunning {
		t.Fatalf("second Start snapshot = %+v", st)
	}
	close(release)
	waitProbeDone(t, runner)

	eng.setState(engine.StateStarting, "a")
	if _, err := runner.Start(); !errors.As(err, &pe) || pe.Code != contract.CodeBusy {
		t.Fatalf("Start during engine transition error = %v, want BUSY", err)
	}
	eng.setState(engine.StateStopping, "a")
	if _, err := runner.Start(); !errors.As(err, &pe) || pe.Code != contract.CodeBusy {
		t.Fatalf("Start during stopping error = %v, want BUSY", err)
	}
}

func TestPickBest(t *testing.T) {
	results := []contract.ProbeStrategyResult{
		{StrategyID: "not-started", Started: false, Score: 5, Checks: []contract.ProbeCheckResult{{OK: true, LatencyMs: 1}}},
		{StrategyID: "a", Started: true, Score: 1, Checks: []contract.ProbeCheckResult{{OK: true, LatencyMs: 100}}},
		{StrategyID: "b", Started: true, Score: 1, Checks: []contract.ProbeCheckResult{{OK: true, LatencyMs: 50}}},
		{StrategyID: "c", Started: true, Score: 0, Checks: []contract.ProbeCheckResult{{OK: false}}},
	}
	if got := pickBest(results); got != 2 {
		t.Fatalf("pickBest = %d, want 2 (b: same score, lower latency)", got)
	}
	if got := pickBest([]contract.ProbeStrategyResult{{StrategyID: "x"}}); got != -1 {
		t.Fatalf("pickBest without started = %d, want -1", got)
	}
	if got := pickBest([]contract.ProbeStrategyResult{
		{StrategyID: "a", Started: true, Score: 2, Checks: []contract.ProbeCheckResult{{OK: true, LatencyMs: 90}, {OK: true, LatencyMs: 90}}},
		{StrategyID: "b", Started: true, Score: 2, Checks: []contract.ProbeCheckResult{{OK: true, LatencyMs: 10}, {OK: true, LatencyMs: 10}}},
	}); got != 1 {
		t.Fatalf("pickBest latency tie-break = %d, want 1", got)
	}
}

func TestScoreChecks(t *testing.T) {
	score, total := scoreChecks([]contract.ProbeCheckResult{
		{OK: true},
		{OK: false},
		{Skipped: true, OK: false},
		{Skipped: true, OK: true},
	})
	if score != 1 || total != 2 {
		t.Fatalf("score/total = %d/%d, want 1/2", score, total)
	}
}

func runningCheckProgress(events []contract.ProbeState, strategy string) []int {
	var out []int
	for _, ev := range events {
		if ev.Status == contract.ProbeRunning && ev.Current == strategy {
			out = append(out, ev.CheckCompleted)
		}
	}
	return out
}

func TestProbeRunnerCheckProgressAdvancesPerStrategy(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(6, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, true, true, true, true, true}, nil),
		"b": checks([]bool{true, false, true, true, true, true}, nil),
	})
	runner, rec := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "Alpha"}, {ID: "b", Name: "Beta"}}, suite)

	start, err := runner.Start()
	if err != nil {
		t.Fatal(err)
	}
	if start.CheckCompleted != 0 || start.CheckTotal != 6 {
		t.Fatalf("start check progress = %d/%d, want 0/6", start.CheckCompleted, start.CheckTotal)
	}

	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || final.Completed != 2 || final.Total != 2 {
		t.Fatalf("final = %+v", final)
	}
	if final.CheckCompleted != 0 || final.CheckTotal != 0 {
		t.Fatalf("final check progress = %d/%d, want 0/0", final.CheckCompleted, final.CheckTotal)
	}

	events := rec.all()
	last := events[len(events)-1]
	if last.Status != contract.ProbeDone || last.Completed != 2 || last.Total != 2 || last.CheckCompleted != 0 || last.CheckTotal != 0 {
		t.Fatalf("last event = %+v", last)
	}
	for _, ev := range events {
		if ev.Status == contract.ProbeRunning && ev.CheckTotal != 6 {
			t.Fatalf("running event CheckTotal = %d, want 6: %+v", ev.CheckTotal, ev)
		}
	}

	want := []int{0, 1, 2, 3, 4, 5, 6}
	for _, strat := range []string{"a", "b"} {
		seq := runningCheckProgress(events, strat)
		if len(seq) == 0 {
			t.Fatalf("no running events for strategy %s", strat)
		}
		prev := -1
		var distinct []int
		for _, v := range seq {
			if v < prev {
				t.Errorf("strategy %s CheckCompleted went backwards: %v", strat, seq)
			}
			if v > prev {
				distinct = append(distinct, v)
			}
			prev = v
		}
		if len(distinct) != len(want) {
			t.Errorf("strategy %s CheckCompleted values = %v, want %v", strat, distinct, want)
			continue
		}
		for i := range want {
			if distinct[i] != want[i] {
				t.Errorf("strategy %s CheckCompleted values = %v, want %v", strat, distinct, want)
				break
			}
		}
	}

	// Each suite check produces at most one progress increment: six increments
	// per strategy, no more.
	for _, strat := range []string{"a", "b"} {
		increments := 0
		seq := runningCheckProgress(events, strat)
		for i := 1; i < len(seq); i++ {
			if seq[i] > seq[i-1] {
				increments++
			}
		}
		if increments != 6 {
			t.Errorf("strategy %s progress increments = %d, want 6", strat, increments)
		}
	}
}

// concurrentProgressSuite invokes onProgress concurrently and out of order to
// prove the runner serializes updates and never emits regressing counts.
type concurrentProgressSuite struct {
	count int
	inner *fakeProbeSuite
}

func (s *concurrentProgressSuite) Count() int { return s.count }

func (s *concurrentProgressSuite) Run(ctx context.Context) []contract.ProbeCheckResult {
	return s.inner.Run(ctx)
}

func (s *concurrentProgressSuite) RunWithProgress(ctx context.Context, onProgress func(completed, total int)) []contract.ProbeCheckResult {
	res := s.inner.Run(ctx)
	if onProgress != nil {
		var wg sync.WaitGroup
		for _, done := range []int{3, 1, 4, 2} {
			wg.Add(1)
			go func(done int) {
				defer wg.Done()
				onProgress(done, s.count)
			}(done)
		}
		wg.Wait()
	}
	return res
}

func TestProbeRunnerProgressMonotonicUnderConcurrentCallbacks(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	inner := &fakeProbeSuite{count: 4, run: func(ctx context.Context) []contract.ProbeCheckResult {
		return checks([]bool{true, true, true, true}, nil)
	}}
	suite := &concurrentProgressSuite{count: 4, inner: inner}
	runner, rec := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)

	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || final.CheckCompleted != 0 || final.CheckTotal != 0 {
		t.Fatalf("final = %+v", final)
	}
	seq := runningCheckProgress(rec.all(), "a")
	if len(seq) == 0 || seq[0] != 0 {
		t.Fatalf("strategy a progress sequence = %v, want start at 0", seq)
	}
	prev := 0
	max := 0
	for _, v := range seq {
		if v < prev {
			t.Fatalf("CheckCompleted regressed: %v", seq)
		}
		if v > 4 {
			t.Fatalf("CheckCompleted = %d above CheckTotal 4: %v", v, seq)
		}
		prev = v
		if v > max {
			max = v
		}
	}
	if max != 4 {
		t.Fatalf("progress sequence = %v, want to reach 4", seq)
	}
}

func TestProbeRunnerFailRunResetsCheckProgress(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	eng.setState(engine.StateOn, "prev")
	eng.stopErr = errors.New("cannot stop")
	suite := &fakeProbeSuite{count: 6, run: func(ctx context.Context) []contract.ProbeCheckResult {
		return checks([]bool{true}, nil)
	}}
	runner, rec := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)

	start, err := runner.Start()
	if err != nil {
		t.Fatal(err)
	}
	if start.CheckTotal != 6 || start.CheckCompleted != 0 {
		t.Fatalf("start check progress = %d/%d, want 0/6", start.CheckCompleted, start.CheckTotal)
	}
	final := waitProbeDone(t, runner)
	assertSameStartedAt(t, start, final)
	if final.Status != contract.ProbeError {
		t.Fatalf("final = %+v, want error", final)
	}
	if final.CheckCompleted != 0 || final.CheckTotal != 0 || final.Completed != 0 {
		t.Fatalf("error snapshot counters = %+v", final)
	}
	if final.FinishedAt == nil || final.Message == "" {
		t.Fatalf("error snapshot = %+v", final)
	}
	events := rec.all()
	last := events[len(events)-1]
	if last.Status != contract.ProbeError || last.CheckCompleted != 0 || last.CheckTotal != 0 {
		t.Fatalf("last event = %+v", last)
	}
}

func countStartOps(ops []string) int {
	n := 0
	for _, op := range ops {
		if len(op) > len("start:") && op[:len("start:")] == "start:" {
			n++
		}
	}
	return n
}

func TestProbeRunnerSenAWGAbortsImmediately(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	eng.startErr["a"] = engine.ErrSenAWGRunning
	var suiteCalls int
	suite := &fakeProbeSuite{count: 2, run: func(ctx context.Context) []contract.ProbeCheckResult {
		suiteCalls++
		return checks([]bool{true, true}, nil)
	}}
	runner, rec := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
	start, err := runner.Start()
	if err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	assertSameStartedAt(t, start, final)
	if final.Status != contract.ProbeError {
		t.Fatalf("final status = %q, want error (%+v)", final.Status, final)
	}
	if final.Error != engine.ErrSenAWGRunning.Error() || final.Message != engine.ErrSenAWGRunning.Error() {
		t.Fatalf("final error/message = %q / %q, want %q", final.Error, final.Message, engine.ErrSenAWGRunning.Error())
	}
	if len(final.Results) != 0 || final.Completed != 0 || final.Total != 3 {
		t.Fatalf("final counters/results = %+v", final)
	}
	if final.Current != "" || final.CurrentName != "" || final.CheckCompleted != 0 || final.CheckTotal != 0 {
		t.Fatalf("final current/progress not cleared: %+v", final)
	}
	if final.FinishedAt == nil || final.WasRunning || final.Applied {
		t.Fatalf("final flags = %+v", final)
	}
	if suiteCalls != 0 {
		t.Fatalf("suite calls = %d, want 0", suiteCalls)
	}
	if got := countStartOps(eng.Ops()); got != 1 {
		t.Fatalf("engine Start calls = %d, want 1 (ops %v)", got, eng.Ops())
	}
	if cfg.Get().StrategyID != "prev" {
		t.Fatalf("persisted strategy = %q, want prev", cfg.Get().StrategyID)
	}
	if status := eng.Status(); status.State != engine.StateOff || status.StrategyID != "prev" {
		t.Fatalf("engine status = %+v, want off with prev", status)
	}
	events := rec.all()
	if last := events[len(events)-1]; last.Status != contract.ProbeError || last.Error != engine.ErrSenAWGRunning.Error() {
		t.Fatalf("last event = %+v", last)
	}
}

func TestProbeRunnerSenAWGMidRunKeepsPrecedingResults(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	eng.startErr["b"] = engine.ErrSenAWGRunning
	var suiteCalls int
	suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, false}, nil),
	})
	inner := suite.run
	suite.run = func(ctx context.Context) []contract.ProbeCheckResult {
		suiteCalls++
		return inner(ctx)
	}
	runner, _ := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
	start, err := runner.Start()
	if err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	assertSameStartedAt(t, start, final)
	if final.Status != contract.ProbeError || final.Error != engine.ErrSenAWGRunning.Error() {
		t.Fatalf("final = %+v", final)
	}
	if len(final.Results) != 1 || final.Completed != 1 || final.Total != 3 {
		t.Fatalf("final counters/results = %+v", final)
	}
	if final.Results[0].StrategyID != "a" || !final.Results[0].Started {
		t.Fatalf("preceding result = %+v", final.Results[0])
	}
	if suiteCalls != 1 {
		t.Fatalf("suite calls = %d, want 1", suiteCalls)
	}
	// start:a, start:b and no start:c.
	if got := countStartOps(eng.Ops()); got != 2 {
		t.Fatalf("engine Start calls = %d, want 2 (ops %v)", got, eng.Ops())
	}
	for _, op := range eng.Ops() {
		if op == "start:c" {
			t.Fatalf("probe iterated past the failing strategy: %v", eng.Ops())
		}
	}
	if final.Current != "" || final.CurrentName != "" || final.CheckCompleted != 0 || final.CheckTotal != 0 {
		t.Fatalf("final current/progress not cleared: %+v", final)
	}
	if cfg.Get().StrategyID != "prev" {
		t.Fatalf("persisted strategy = %q, want prev", cfg.Get().StrategyID)
	}
	if status := eng.Status(); status.State != engine.StateOff || status.StrategyID != "prev" {
		t.Fatalf("engine status = %+v, want off with prev", status)
	}
}

func TestProbeRunnerSenAWGRestartsPreviousWhenWasRunning(t *testing.T) {
	t.Run("restart succeeds", func(t *testing.T) {
		cfg := openProbeConfig(t, "prev")
		eng := newFakeProbeEngine()
		eng.setState(engine.StateOn, "prev")
		eng.startErr["a"] = engine.ErrSenAWGRunning
		suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{})
		runner, _ := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
		start, err := runner.Start()
		if err != nil {
			t.Fatal(err)
		}
		if !start.WasRunning {
			t.Fatalf("start snapshot = %+v, want WasRunning", start)
		}
		final := waitProbeDone(t, runner)
		assertSameStartedAt(t, start, final)
		if final.Status != contract.ProbeError || final.Error != engine.ErrSenAWGRunning.Error() || !final.WasRunning {
			t.Fatalf("final = %+v", final)
		}
		ops := eng.Ops()
		if last := ops[len(ops)-1]; last != "start:prev" {
			t.Fatalf("last op = %q, want start:prev (ops %v)", last, ops)
		}
		if cfg.Get().StrategyID != "prev" {
			t.Fatalf("persisted strategy = %q, want prev", cfg.Get().StrategyID)
		}
		if status := eng.Status(); status.State != engine.StateOn || status.StrategyID != "prev" {
			t.Fatalf("engine status = %+v, want on with prev", status)
		}
	})

	t.Run("restart failure keeps SenAWG error", func(t *testing.T) {
		cfg := openProbeConfig(t, "prev")
		eng := newFakeProbeEngine()
		eng.setState(engine.StateOn, "prev")
		eng.startErr["a"] = engine.ErrSenAWGRunning
		eng.startErr["prev"] = errors.New("рестарт не удался")
		suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{})
		runner, _ := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
		start, err := runner.Start()
		if err != nil {
			t.Fatal(err)
		}
		final := waitProbeDone(t, runner)
		assertSameStartedAt(t, start, final)
		if final.Status != contract.ProbeError {
			t.Fatalf("final status = %q, want error", final.Status)
		}
		if final.Error != engine.ErrSenAWGRunning.Error() || final.Message != engine.ErrSenAWGRunning.Error() {
			t.Fatalf("final error/message = %q / %q, want SenAWG text", final.Error, final.Message)
		}
		ops := eng.Ops()
		if last := ops[len(ops)-1]; last != "start:prev" {
			t.Fatalf("last op = %q, want attempted start:prev (ops %v)", last, ops)
		}
		if cfg.Get().StrategyID != "prev" {
			t.Fatalf("persisted strategy = %q, want prev", cfg.Get().StrategyID)
		}
	})
}

func TestProbeRunnerDonePersistsRecommendedStrategy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.json")
	cfg, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetStrategy("prev"); err != nil {
		t.Fatal(err)
	}
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, false}, nil),
		"b": checks([]bool{true, true}, nil),
		"c": checks([]bool{true, false}, nil),
	})
	runner, _ := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || !final.Applied || final.BestStrategyID != "b" {
		t.Fatalf("final = %+v", final)
	}
	if got := cfg.Get().RecommendedStrategyID; got != "b" {
		t.Fatalf("recommended = %q, want b", got)
	}
	reloaded, err := config.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get().RecommendedStrategyID; got != "b" {
		t.Fatalf("reloaded recommended = %q, want b", got)
	}
	if got := reloaded.Get().StrategyID; got != "b" {
		t.Fatalf("reloaded strategy = %q, want b", got)
	}
}

func TestProbeRunnerAllZeroClearsRecommendedStrategy(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	if err := cfg.SetRecommendedStrategy("c"); err != nil {
		t.Fatal(err)
	}
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(2, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{false, false}, nil),
		"b": checks([]bool{false, false}, nil),
	})
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}}, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || final.Applied {
		t.Fatalf("final = %+v, want done without apply", final)
	}
	if got := cfg.Get().RecommendedStrategyID; got != "" {
		t.Fatalf("recommended = %q, want cleared", got)
	}
	if got := cfg.Get().StrategyID; got != "prev" {
		t.Fatalf("strategy = %q, want prev", got)
	}
}

func TestProbeRunnerCancelKeepsRecommendedStrategy(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	if err := cfg.SetRecommendedStrategy("b"); err != nil {
		t.Fatal(err)
	}
	eng := newFakeProbeEngine()
	entered := make(chan struct{})
	var once sync.Once
	suite := &fakeProbeSuite{count: 2, run: func(ctx context.Context) []contract.ProbeCheckResult {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		return checks([]bool{true, true}, nil)
	}}
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("probe never reached the suite")
	}
	if _, err := runner.Cancel(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeCancelled {
		t.Fatalf("final status = %q, want cancelled", final.Status)
	}
	if got := cfg.Get().RecommendedStrategyID; got != "b" {
		t.Fatalf("recommended = %q, want unchanged b", got)
	}
}

func TestProbeRunnerStopErrorRecorded(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	suite := suiteByStrategy(1, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true}, nil),
	})
	runner, _ := newProbeTestRunner(t, eng, cfg, []ProbeStrategy{{ID: "a", Name: "A"}}, suite)
	// Fail only the in-loop stop, not the fresh stop; the result keeps its
	// score and records the error text.
	eng.mu.Lock()
	eng.stopErr = errors.New("stop failed")
	eng.mu.Unlock()
	// Start will also fail for the second strategy? Only one strategy runs;
	// the final restart is skipped because the engine was off.
	// Clear stopErr before the final SetStrategy path does not call Stop.
	if _, err := runner.Start(); err != nil {
		t.Fatal(err)
	}
	final := waitProbeDone(t, runner)
	if len(final.Results) != 1 {
		t.Fatalf("results = %+v", final.Results)
	}
	res := final.Results[0]
	if res.Score != 1 || res.Total != 1 || res.Error != "stop failed" {
		t.Fatalf("result = %+v, want score 1 with stop error", res)
	}
}

// A strategy that fails to start has no checks. The snapshot broadcast to the
// UI is a clone, and the clone used to turn its empty Checks slice into a nil
// one, which JSON encodes as "checks": null. The UI then crashed on
// result.checks.filter() and went blank, so the clone must keep an array.
func TestProbeSnapshotChecksEncodeAsArray(t *testing.T) {
	cfg := openProbeConfig(t, "prev")
	eng := newFakeProbeEngine()
	eng.startErr["b"] = errors.New("движок занят")
	suite := suiteByStrategy(3, eng, map[string][]contract.ProbeCheckResult{
		"a": checks([]bool{true, true, true}, nil),
		"c": checks([]bool{true, false, true}, nil),
	})
	runner, rec := newProbeTestRunner(t, eng, cfg, threeStrategies, suite)
	if _, err := runner.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	final := waitProbeDone(t, runner)
	if final.Status != contract.ProbeDone || len(final.Results) != 3 {
		t.Fatalf("final = %+v", final)
	}
	if final.Results[1].Started || final.Results[1].Error == "" {
		t.Fatalf("second result should have failed to start: %+v", final.Results[1])
	}
	for _, res := range final.Results {
		if res.Checks == nil {
			t.Fatalf("result %q has nil Checks after clone", res.StrategyID)
		}
	}
	data, err := json.Marshal(final)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"checks":null`) {
		t.Fatalf("snapshot JSON has null checks: %s", data)
	}
	if !strings.Contains(string(data), `"checks":[]`) {
		t.Fatalf("snapshot JSON has no empty checks array: %s", data)
	}
	// Every state broadcast during the run must be safe for the same UI too.
	for _, snap := range rec.all() {
		for _, res := range snap.Results {
			if res.Checks == nil {
				t.Fatalf("broadcast snapshot %q (%s) has nil Checks: %+v", snap.Status, res.StrategyID, res)
			}
		}
	}
}
