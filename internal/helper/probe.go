package helper

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/strategies"
)

// ProbeEngine is the engine subset the probe runner drives.
type ProbeEngine interface {
	Start(ctx context.Context, strategyID string) error
	Stop(ctx context.Context) error
	SetStrategy(strategyID string) error
	Status() engine.Status
}

// ProbeSuite runs the connectivity checks while a strategy is active.
// RunWithProgress may call onProgress concurrently from check goroutines with
// the number of finished checks and the suite total.
type ProbeSuite interface {
	Run(ctx context.Context) []contract.ProbeCheckResult
	RunWithProgress(ctx context.Context, onProgress func(completed, total int)) []contract.ProbeCheckResult
	Count() int
}

// ProbeStrategy is one catalog strategy the runner walks through.
type ProbeStrategy struct {
	ID   string
	Name string
}

// ProbeConfig wires a ProbeRunner.
type ProbeConfig struct {
	Engine     ProbeEngine
	Config     *config.Store
	Suite      ProbeSuite
	Strategies []ProbeStrategy
	// Settle is the pause after the engine reports on before checks start.
	Settle time.Duration
	// Broadcast receives every state snapshot; nil disables events.
	Broadcast func(contract.ProbeState)
	// Logger receives probe lifecycle diagnostics (start, per-strategy result
	// with score/error, done with best/applied, cancel, SenAWG abort) at info
	// and per-check details at debug. Nil disables logging.
	Logger *slog.Logger
}

const (
	defaultProbeSettle = 300 * time.Millisecond
	probeStopTimeout   = 5 * time.Second
	// probeRestartTimeout bounds engine restarts after a run or a cancel.
	probeRestartTimeout = 30 * time.Second
)

// ProbeRunner runs the auto-strategy probe: it starts every strategy one by
// one, runs the check suite against each, picks the best one and applies it.
// All state transitions are serialized under one mutex and emitted through
// Broadcast; Start/Cancel return immediately while the run happens in a
// goroutine owned by the runner.
type ProbeRunner struct {
	eng        ProbeEngine
	cfg        *config.Store
	suite      ProbeSuite
	strategies []ProbeStrategy
	settle     time.Duration
	broadcast  func(contract.ProbeState)

	// log is set once by SetLogger before a run starts; atomic so logging a
	// result never requires r.mu.
	log atomic.Pointer[slog.Logger]

	mu     sync.Mutex
	state  contract.ProbeState
	cancel context.CancelFunc
	done   chan struct{}

	// progressMu serializes check-progress update+emit pairs coming from the
	// suite's check goroutines so snapshots arrive in monotonic order.
	progressMu sync.Mutex
}

// NewProbeRunner creates an idle runner. Nil Strategies fall back to the full
// embedded catalog in catalog order; zero Settle uses 300ms.
func NewProbeRunner(cfg ProbeConfig) *ProbeRunner {
	list := cfg.Strategies
	if list == nil {
		list = catalogProbeStrategies()
	}
	settle := cfg.Settle
	if settle <= 0 {
		settle = defaultProbeSettle
	}
	r := &ProbeRunner{
		eng:        cfg.Engine,
		cfg:        cfg.Config,
		suite:      cfg.Suite,
		strategies: list,
		settle:     settle,
		broadcast:  cfg.Broadcast,
	}
	r.state = contract.ProbeState{Status: contract.ProbeIdle, Results: []contract.ProbeStrategyResult{}}
	if cfg.Logger != nil {
		r.log.Store(cfg.Logger)
	}
	return r
}

// SetLogger attaches the logger that receives probe lifecycle diagnostics
// (nil disables logging).
func (r *ProbeRunner) SetLogger(l *slog.Logger) {
	r.log.Store(l)
}

// logf writes one diagnostic record when a logger is attached.
func (r *ProbeRunner) logf(level slog.Level, msg string, args ...any) {
	l := r.log.Load()
	if l == nil {
		return
	}
	l.Log(context.Background(), level, msg, args...)
}

// probeDuration renders the run duration from the snapshot timestamps.
func probeDuration(started, finished *time.Time) time.Duration {
	if started == nil || finished == nil {
		return 0
	}
	if d := finished.Sub(*started); d > 0 {
		return d.Round(time.Millisecond)
	}
	return 0
}

func catalogProbeStrategies() []ProbeStrategy {
	all := strategies.All()
	out := make([]ProbeStrategy, len(all))
	for i, s := range all {
		out[i] = ProbeStrategy{ID: s.ID, Name: s.Name}
	}
	return out
}

// State returns a deep copy of the current snapshot.
func (r *ProbeRunner) State() contract.ProbeState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneProbeState(r.state)
}

// Running reports whether a probe run is in progress.
func (r *ProbeRunner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Status == contract.ProbeRunning
}

func cloneProbeState(s contract.ProbeState) contract.ProbeState {
	out := s
	if s.StartedAt != nil {
		t := *s.StartedAt
		out.StartedAt = &t
	}
	if s.FinishedAt != nil {
		t := *s.FinishedAt
		out.FinishedAt = &t
	}
	out.Results = make([]contract.ProbeStrategyResult, len(s.Results))
	for i, res := range s.Results {
		cp := res
		// Keep Checks a non-nil empty slice: JSON encodes a nil slice as null,
		// and the UI expects an array for every result (a strategy that did
		// not start carries "checks": [] rather than null).
		cp.Checks = make([]contract.ProbeCheckResult, len(res.Checks))
		copy(cp.Checks, res.Checks)
		out.Results[i] = cp
	}
	return out
}

func (r *ProbeRunner) emit() {
	r.mu.Lock()
	snap := cloneProbeState(r.state)
	emit := r.broadcast
	r.mu.Unlock()
	if emit != nil {
		emit(snap)
	}
}

// Start reserves the runner and launches a probe run in the background. It
// returns the initial running snapshot; a start while another run is active
// or while the engine is transitional fails with CodeBusy.
func (r *ProbeRunner) Start() (contract.ProbeState, error) {
	r.mu.Lock()
	if r.state.Status == contract.ProbeRunning {
		st := cloneProbeState(r.state)
		r.mu.Unlock()
		r.logf(slog.LevelInfo, "probe start refused: already running")
		return st, contract.NewError(contract.CodeBusy, "проверка стратегий уже идёт")
	}
	if r.eng == nil || r.cfg == nil || r.suite == nil {
		st := cloneProbeState(r.state)
		r.mu.Unlock()
		r.logf(slog.LevelWarn, "probe start refused: unavailable")
		return st, contract.NewError(contract.CodeEngineFailed, "проверка стратегий недоступна")
	}
	engStatus := r.eng.Status()
	if engStatus.State == engine.StateStarting || engStatus.State == engine.StateStopping {
		st := cloneProbeState(r.state)
		r.mu.Unlock()
		r.logf(slog.LevelInfo, "probe start refused: engine busy", "engineState", string(engStatus.State))
		return st, contract.NewError(contract.CodeBusy, "движок занят")
	}
	prev := r.cfg.Get().StrategyID
	wasRunning := engStatus.State == engine.StateOn

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.cancel = cancel
	r.done = done
	now := time.Now()
	r.state = contract.ProbeState{
		Status:     contract.ProbeRunning,
		StartedAt:  &now,
		Total:      len(r.strategies),
		CheckTotal: r.suiteSize(),
		Results:    []contract.ProbeStrategyResult{},
		WasRunning: wasRunning,
	}
	snap := cloneProbeState(r.state)
	r.mu.Unlock()

	r.emit()
	r.logf(slog.LevelInfo, "probe started",
		"previous", prev, "wasRunning", wasRunning,
		"strategies", len(r.strategies), "checksPerStrategy", r.suiteSize())
	go func() {
		defer close(done)
		defer cancel()
		defer r.clearRun(done)
		r.run(ctx, prev, wasRunning)
	}()
	return snap, nil
}

func (r *ProbeRunner) clearRun(done chan struct{}) {
	r.mu.Lock()
	if r.done == done {
		r.done = nil
		r.cancel = nil
	}
	r.mu.Unlock()
}

// Cancel asks the running probe to stop. It is a no-op when nothing runs; the
// final cancelled snapshot is emitted by the run goroutine once the engine is
// stopped and the previous strategy is restored.
func (r *ProbeRunner) Cancel() (contract.ProbeState, error) {
	r.mu.Lock()
	st := cloneProbeState(r.state)
	if r.state.Status != contract.ProbeRunning {
		r.mu.Unlock()
		r.logf(slog.LevelDebug, "probe cancel ignored: not running", "status", string(st.Status))
		return st, nil
	}
	cancel := r.cancel
	current := r.state.Current
	r.mu.Unlock()
	r.logf(slog.LevelInfo, "probe cancel requested", "current", current, "completed", st.Completed, "total", st.Total)
	if cancel != nil {
		cancel()
	}
	return st, nil
}

func (r *ProbeRunner) run(ctx context.Context, prev string, wasRunning bool) {
	if wasRunning {
		if err := r.eng.Stop(ctx); err != nil {
			if ctx.Err() != nil {
				r.finishCancelled(prev, wasRunning, nil)
				return
			}
			r.failRun("Не удалось остановить обход перед проверкой: " + probeErrorText(err))
			return
		}
	}

	results := make([]contract.ProbeStrategyResult, 0, len(r.strategies))
	for _, strat := range r.strategies {
		if ctx.Err() != nil {
			r.finishCancelled(prev, wasRunning, results)
			return
		}
		r.setCurrent(strat)
		started := time.Now()
		res, fatal := r.runStrategy(ctx, strat)
		duration := time.Since(started).Round(time.Millisecond)
		r.logf(slog.LevelInfo, "probe strategy finished",
			"strategy", strat.ID, "name", strat.Name, "started", res.Started,
			"score", res.Score, "total", res.Total, "error", res.Error, "duration", duration)
		for _, check := range res.Checks {
			r.logf(slog.LevelDebug, "probe check",
				"strategy", strat.ID, "check", check.ID, "label", check.Label,
				"ok", check.OK, "skipped", check.Skipped, "latencyMs", check.LatencyMs, "detail", check.Detail)
		}
		if ctx.Err() != nil {
			r.stopEngineFresh()
			r.finishCancelled(prev, wasRunning, results)
			return
		}
		if fatal != nil {
			r.logf(slog.LevelError, "probe aborted: SenAWG VPN blocks the engine",
				"strategy", strat.ID, "error", fatal)
			r.finishSenAWGError(prev, wasRunning, results, fatal)
			return
		}
		results = append(results, res)
		r.appendResult(res)
	}
	if ctx.Err() != nil {
		r.finishCancelled(prev, wasRunning, results)
		return
	}
	r.finishDone(ctx, prev, wasRunning, results)
}

// runStrategy starts one strategy, waits the settle delay, runs the suite and
// stops the engine again. An interrupted run returns an empty partial result;
// the caller discards it when ctx is cancelled. A non-nil fatal error means
// the probe cannot continue at all (SenAWG is blocking the engine).
func (r *ProbeRunner) runStrategy(ctx context.Context, strat ProbeStrategy) (contract.ProbeStrategyResult, error) {
	res := contract.ProbeStrategyResult{
		StrategyID: strat.ID,
		Name:       strat.Name,
		Checks:     []contract.ProbeCheckResult{},
		Total:      r.suiteSize(),
	}
	if err := r.eng.Start(ctx, strat.ID); err != nil {
		if errors.Is(err, engine.ErrSenAWGRunning) {
			return res, err
		}
		res.Error = probeErrorText(err)
		return res, nil
	}
	if err := sleepCtx(ctx, r.settle); err != nil {
		r.stopEngineFresh()
		return res, nil
	}
	status := r.eng.Status()
	if status.State != engine.StateOn {
		res.Error = "движок не запустился"
		if status.Error != "" {
			res.Error = probeErrorText(errors.New(status.Error))
		}
		r.stopEngineFresh()
		return res, nil
	}

	checks := r.suite.RunWithProgress(ctx, r.onCheckProgress)
	if ctx.Err() != nil {
		r.stopEngineFresh()
		return res, nil
	}
	res.Started = true
	res.Checks = checks
	res.Score, res.Total = scoreChecks(checks)

	if err := r.eng.Stop(ctx); err != nil {
		if ctx.Err() != nil {
			r.stopEngineFresh()
			return res, nil
		}
		res.Error = probeErrorText(err)
		r.stopEngineFresh()
	}
	return res, nil
}

func (r *ProbeRunner) suiteSize() int {
	if r.suite == nil {
		return 0
	}
	return r.suite.Count()
}

// scoreChecks counts non-skipped checks as total and passed non-skipped checks
// as score.
func scoreChecks(checks []contract.ProbeCheckResult) (score, total int) {
	for _, c := range checks {
		if c.Skipped {
			continue
		}
		total++
		if c.OK {
			score++
		}
	}
	return score, total
}

// passedAvgLatency is the mean latency of the passed non-skipped checks; +Inf
// when nothing passed.
func passedAvgLatency(res contract.ProbeStrategyResult) float64 {
	var sum int64
	n := 0
	for _, c := range res.Checks {
		if c.OK && !c.Skipped {
			sum += c.LatencyMs
			n++
		}
	}
	if n == 0 {
		return math.Inf(1)
	}
	return float64(sum) / float64(n)
}

// pickBest returns the index of the best started result: highest score, ties
// broken by lower average latency of passed checks, then catalog order. A
// full pass (score == total) is always the highest score. It returns -1 when
// no strategy started.
func pickBest(results []contract.ProbeStrategyResult) int {
	best := -1
	bestAvg := 0.0
	for i := range results {
		res := &results[i]
		if !res.Started {
			continue
		}
		avg := passedAvgLatency(*res)
		if best < 0 || res.Score > results[best].Score ||
			(res.Score == results[best].Score && avg < bestAvg) {
			best = i
			bestAvg = avg
		}
	}
	return best
}

func (r *ProbeRunner) setCurrent(strat ProbeStrategy) {
	r.mu.Lock()
	r.state.Current = strat.ID
	r.state.CurrentName = strat.Name
	// A new strategy starts with its own check progress at zero, before the
	// engine is started and the settle delay runs.
	r.state.CheckCompleted = 0
	r.state.CheckTotal = r.suiteSize()
	r.mu.Unlock()
	r.emit()
}

// onCheckProgress records one finished check of the current strategy and emits
// a snapshot. The suite calls it concurrently from its check goroutines;
// progressMu serializes the update and the emit so snapshots are monotonic,
// while r.mu is released before broadcast so it cannot deadlock with emit().
func (r *ProbeRunner) onCheckProgress(completed, total int) {
	r.progressMu.Lock()
	defer r.progressMu.Unlock()

	r.mu.Lock()
	if r.state.Status != contract.ProbeRunning {
		r.mu.Unlock()
		return
	}
	if total > 0 && r.state.CheckTotal == 0 {
		r.state.CheckTotal = total
	}
	if r.state.CheckTotal > 0 && completed > r.state.CheckTotal {
		completed = r.state.CheckTotal
	}
	if completed <= r.state.CheckCompleted {
		r.mu.Unlock()
		return
	}
	r.state.CheckCompleted = completed
	snap := cloneProbeState(r.state)
	emit := r.broadcast
	r.mu.Unlock()
	if emit != nil {
		emit(snap)
	}
}

func (r *ProbeRunner) appendResult(res contract.ProbeStrategyResult) {
	r.mu.Lock()
	r.state.Results = append(r.state.Results, res)
	r.state.Completed = len(r.state.Results)
	r.mu.Unlock()
	r.emit()
}

func (r *ProbeRunner) finishDone(ctx context.Context, prev string, wasRunning bool, results []contract.ProbeStrategyResult) {
	if ctx.Err() != nil {
		r.finishCancelled(prev, wasRunning, results)
		return
	}
	now := time.Now()
	state := contract.ProbeState{
		Status:     contract.ProbeDone,
		StartedAt:  r.startedAtCopy(),
		FinishedAt: &now,
		Completed:  len(results),
		Total:      len(r.strategies),
		Results:    results,
		WasRunning: wasRunning,
	}

	bestIdx := pickBest(results)
	if bestIdx >= 0 {
		best := results[bestIdx]
		state.BestStrategyID = best.StrategyID
		state.BestName = best.Name
	}

	restartCtx, cancel := context.WithTimeout(context.Background(), probeRestartTimeout)
	defer cancel()

	switch {
	case bestIdx < 0 || results[bestIdx].Score == 0:
		// Nothing worked: never overwrite the configured strategy. Clearing the
		// last recommendation makes the next startup fall back to strategyId.
		_ = r.cfg.SetRecommendedStrategy("")
		state.Message = "Рабочая стратегия не найдена — оставлена прежняя."
		if wasRunning && prev != "" {
			if err := r.eng.Start(restartCtx, prev); err != nil {
				state.Error = probeErrorText(err)
				state.Message = "Рабочая стратегия не найдена, прежний обход не запустился."
			}
		} else if prev != "" {
			_ = r.eng.SetStrategy(prev)
		}
	default:
		best := results[bestIdx]
		if err := r.cfg.SetStrategy(best.StrategyID); err != nil {
			state.Error = "не удалось сохранить стратегию: " + err.Error()
			state.Message = "Не удалось сохранить выбранную стратегию."
			if wasRunning && prev != "" {
				if startErr := r.eng.Start(restartCtx, prev); startErr != nil {
					state.Error += "; " + probeErrorText(startErr)
				}
			}
			break
		}
		state.Applied = true
		// Remember the last working recommendation for engine autostart.
		_ = r.cfg.SetRecommendedStrategy(best.StrategyID)
		if wasRunning {
			if err := r.eng.Start(restartCtx, best.StrategyID); err != nil {
				state.Error = probeErrorText(err)
				state.Message = "Стратегия выбрана, но обход не перезапустился."
			} else {
				state.Message = "Выбрана стратегия «" + best.Name + "» — обход перезапущен."
			}
		} else {
			if err := r.eng.SetStrategy(best.StrategyID); err != nil {
				state.Error = probeErrorText(err)
				state.Message = "Стратегия выбрана, но движок не обновился."
			} else {
				state.Message = "Выбрана стратегия «" + best.Name + "»."
			}
		}
	}

	r.mu.Lock()
	r.state = state
	r.mu.Unlock()
	r.emit()
	level := slog.LevelInfo
	if state.Error != "" || state.BestStrategyID == "" {
		level = slog.LevelWarn
	}
	r.logf(level, "probe finished",
		"best", state.BestStrategyID, "bestName", state.BestName, "applied", state.Applied,
		"completed", state.Completed, "total", state.Total,
		"error", state.Error, "message", state.Message,
		"duration", probeDuration(state.StartedAt, state.FinishedAt))
}

func (r *ProbeRunner) finishCancelled(prev string, wasRunning bool, results []contract.ProbeStrategyResult) {
	if results == nil {
		results = []contract.ProbeStrategyResult{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeStopTimeout)
	defer cancel()

	_ = r.eng.Stop(ctx)
	if prev != "" {
		// Config was never switched during the run; persisting prev again is
		// an explicit restore if a cancel raced the apply step.
		_ = r.cfg.SetStrategy(prev)
		_ = r.eng.SetStrategy(prev)
	}
	var errText string
	if wasRunning && prev != "" {
		if err := r.eng.Start(ctx, prev); err != nil {
			errText = probeErrorText(err)
		}
	}
	now := time.Now()
	state := contract.ProbeState{
		Status:     contract.ProbeCancelled,
		StartedAt:  r.startedAtCopy(),
		FinishedAt: &now,
		Completed:  len(results),
		Total:      len(r.strategies),
		Results:    results,
		WasRunning: wasRunning,
		Message:    "Проверка отменена.",
		Error:      errText,
	}
	r.mu.Lock()
	r.state = state
	r.mu.Unlock()
	r.emit()
	r.logf(slog.LevelInfo, "probe cancelled",
		"completed", state.Completed, "total", state.Total, "error", state.Error,
		"duration", probeDuration(state.StartedAt, state.FinishedAt))
}

// finishSenAWGError aborts the probe when another DPI bypass (SenAWG) blocks
// the engine from starting: every remaining strategy would fail the same way.
// The partial results so far are kept, the configured strategy stays on prev
// and a previously running engine is restarted best-effort without masking the
// SenAWG error.
func (r *ProbeRunner) finishSenAWGError(prev string, wasRunning bool, results []contract.ProbeStrategyResult, cause error) {
	if results == nil {
		results = []contract.ProbeStrategyResult{}
	}
	r.stopEngineIfNeeded()
	if prev != "" {
		_ = r.cfg.SetStrategy(prev)
		_ = r.eng.SetStrategy(prev)
	}
	if wasRunning && prev != "" {
		restartCtx, cancel := context.WithTimeout(context.Background(), probeRestartTimeout)
		defer cancel()
		// Best effort: a failed restart must not overwrite the SenAWG error.
		_ = r.eng.Start(restartCtx, prev)
	}
	text := probeErrorText(cause)
	now := time.Now()
	state := contract.ProbeState{
		Status:     contract.ProbeError,
		StartedAt:  r.startedAtCopy(),
		FinishedAt: &now,
		Completed:  len(results),
		Total:      len(r.strategies),
		Results:    results,
		WasRunning: wasRunning,
		Message:    text,
		Error:      text,
	}
	r.mu.Lock()
	r.state = state
	r.mu.Unlock()
	r.emit()
	r.logf(slog.LevelError, "probe aborted: SenAWG VPN error",
		"error", text, "completed", state.Completed, "total", state.Total,
		"duration", probeDuration(state.StartedAt, state.FinishedAt))
}

// startedAtCopy returns a fresh copy of the current run's StartedAt pointer so
// terminal snapshots keep the same run identity without sharing memory.
func (r *ProbeRunner) startedAtCopy() *time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state.StartedAt == nil {
		return nil
	}
	t := *r.state.StartedAt
	return &t
}

func (r *ProbeRunner) stopEngineIfNeeded() {
	if r.eng == nil {
		return
	}
	if r.eng.Status().State == engine.StateOff {
		return
	}
	r.stopEngineFresh()
}

func (r *ProbeRunner) failRun(message string) {
	now := time.Now()
	r.mu.Lock()
	r.state.Status = contract.ProbeError
	r.state.FinishedAt = &now
	r.state.Current = ""
	r.state.CurrentName = ""
	r.state.CheckCompleted = 0
	r.state.CheckTotal = 0
	r.state.Message = message
	r.mu.Unlock()
	r.emit()
	r.logf(slog.LevelError, "probe failed", "error", message)
}

func (r *ProbeRunner) stopEngineFresh() {
	ctx, cancel := context.WithTimeout(context.Background(), probeStopTimeout)
	defer cancel()
	_ = r.eng.Stop(ctx)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func probeErrorText(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, engine.ErrSenAWGRunning):
		return err.Error()
	case errors.Is(err, engine.ErrBusy):
		return "движок занят"
	case errors.Is(err, context.Canceled):
		return "отменено"
	case errors.Is(err, context.DeadlineExceeded):
		return "таймаут"
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return "ошибка запуска движка"
	}
	return msg
}
