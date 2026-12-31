// Package dispatch translates contract requests into engine, config and list
// operations and fans state/log/lists changes out to watch subscribers.
package helper

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
	"github.com/maeneko/senboost/internal/logging"
	"github.com/maeneko/senboost/internal/probe"
)

// Dispatch implements the helper command surface.
type Dispatch struct {
	Engine  engine.Engine
	Config  *config.Store
	Lists   *lists.Store
	Version string
	// Probe runs the auto-strategy probe over the catalog; tests may replace
	// it with a runner on fake strategies.
	Probe *ProbeRunner
	// Shutdown stops the helper process after the shutdown response is sent.
	Shutdown func()
	// RefuseShutdown makes CmdShutdown fail instead of acknowledging it. The
	// Windows service sets it so quitting the GUI cannot stop the helper (and
	// with it the bypass): only the SCM or an elevated setup does.
	RefuseShutdown bool

	mu      sync.Mutex
	subs    map[int]chan contract.Push
	nextSub int

	// baseLog is the persistent logger injected by the runtime. Until
	// SetLogger is called (unit tests) diagnostics are discarded.
	baseLog atomic.Pointer[slog.Logger]

	// statusMu guards lastStatus, the latest engine snapshot cached for the
	// engine log attributes. EngineLog is emitted while the engine holds its
	// own lock, so the snapshot must be stored by EngineStateChanged instead
	// of calling Engine.Status() from the logging path.
	statusMu   sync.Mutex
	lastStatus engine.Status
}

// SetLogger attaches the persistent logger: dispatch failures go to
// [dispatch], engine state and log lines to [engine], and the probe lifecycle
// to [probe]. Passing nil discards diagnostics.
func (d *Dispatch) SetLogger(l *slog.Logger) {
	if l == nil {
		d.baseLog.Store(nil)
	} else {
		d.baseLog.Store(l)
	}
	if d.Probe != nil {
		if l == nil {
			d.Probe.SetLogger(nil)
		} else {
			d.Probe.SetLogger(l.With("component", "probe"))
		}
	}
}

// component returns the logger tagged with tag, or a discarding logger.
func (d *Dispatch) component(tag string) *slog.Logger {
	l := d.baseLog.Load()
	if l == nil {
		return logging.Discard()
	}
	return l.With("component", tag)
}

// NewDispatch wires the engine to its stores, starts forwarding engine
// notifications to subscribers and prepares the auto-strategy probe runner.
func NewDispatch(eng engine.Engine, cfg *config.Store, store *lists.Store, version string) *Dispatch {
	d := &Dispatch{
		Engine:  eng,
		Config:  cfg,
		Lists:   store,
		Version: version,
		subs:    make(map[int]chan contract.Push),
	}
	d.Probe = d.NewProbeRunner(ProbeConfig{
		Suite: probe.DefaultSuite(probe.DefaultConfig()),
	})
	eng.SetObserver(d)
	return d
}

// NewProbeRunner builds a probe runner wired to this dispatch's engine,
// config store and event stream. Unset Engine, Config and Broadcast fields
// fall back to the dispatch's own; tests inject a fake suite and strategy
// list this way.
func (d *Dispatch) NewProbeRunner(cfg ProbeConfig) *ProbeRunner {
	if cfg.Engine == nil {
		cfg.Engine = d.Engine
	}
	if cfg.Config == nil {
		cfg.Config = d.Config
	}
	if cfg.Broadcast == nil {
		cfg.Broadcast = d.broadcastProbe
	}
	return NewProbeRunner(cfg)
}

// SetProbe replaces the probe runner (tests and future injected suites). The
// probe inherits the dispatch logger when one is installed.
func (d *Dispatch) SetProbe(r *ProbeRunner) {
	d.Probe = r
	if r != nil {
		if l := d.baseLog.Load(); l != nil {
			r.SetLogger(l.With("component", "probe"))
		}
	}
}

// broadcastProbe fans a probe snapshot out as probe:state.
func (d *Dispatch) broadcastProbe(state contract.ProbeState) {
	d.broadcast(contract.Push{OK: true, Event: contract.EventProbeState, Probe: &state})
}

// Subscribe registers a watch stream. The returned channel receives pushes;
// unsubscribe must be called when the connection closes.
func (d *Dispatch) Subscribe() (<-chan contract.Push, func()) {
	ch := make(chan contract.Push, 256)
	d.mu.Lock()
	id := d.nextSub
	d.nextSub++
	d.subs[id] = ch
	d.mu.Unlock()
	return ch, func() {
		d.mu.Lock()
		delete(d.subs, id)
		d.mu.Unlock()
	}
}

// EngineStateChanged implements engine.Observer. It caches the snapshot for
// the engine log attributes and writes state transitions to [engine].
func (d *Dispatch) EngineStateChanged(status engine.Status) {
	d.statusMu.Lock()
	d.lastStatus = status
	d.statusMu.Unlock()

	st := d.toContract(status)
	d.broadcast(contract.Push{OK: true, Event: contract.EventEngineState, Status: &st})

	log := d.component("engine")
	switch status.State {
	case engine.StateOn:
		log.Info("engine state: on", "strategy", status.StrategyID, "backend", status.Backend, "pid", status.EnginePID)
	case engine.StateOff:
		log.Info("engine state: off", "strategy", status.StrategyID, "backend", status.Backend, "pid", status.EnginePID)
	case engine.StateError:
		log.Error("engine state: error", "strategy", status.StrategyID, "backend", status.Backend, "error", status.Error)
	default:
		log.Debug("engine state: "+string(status.State), "strategy", status.StrategyID, "backend", status.Backend)
	}
}

// EngineLog implements engine.Observer. Every line the engine emits (start,
// is on, stopped, unexpected exit with exit code and last log, nft errors,
// SenAWG block) is routed into the persistent logger with the last known
// strategy/backend/pid, and fanned out to watch subscribers.
func (d *Dispatch) EngineLog(line string) {
	d.broadcast(contract.Push{OK: true, Event: contract.EventEngineLog, Lines: []string{line}})

	d.statusMu.Lock()
	st := d.lastStatus
	d.statusMu.Unlock()
	attrs := []any{"strategy", st.StrategyID, "backend", st.Backend, "pid", st.EnginePID}
	log := d.component("engine")
	lower := strings.ToLower(line)
	if strings.Contains(lower, "unexpectedly") || strings.Contains(lower, "error") ||
		strings.Contains(lower, "failed") || strings.Contains(lower, "nft") {
		log.Error(line, attrs...)
		return
	}
	log.Info(line, attrs...)
}

func (d *Dispatch) broadcast(push contract.Push) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, ch := range d.subs {
		select {
		case ch <- push:
		default:
			// Slow watcher: drop this push rather than block the engine.
		}
	}
}

// probeBusy reports whether cmd would interfere with a running probe.
func (d *Dispatch) probeBusy(cmd string) bool {
	switch cmd {
	case contract.CmdUp, contract.CmdDown, contract.CmdSetStrategy, contract.CmdGameFilterSet:
		return d.Probe != nil && d.Probe.Running()
	}
	return false
}

// probeErrorResponse keeps the protocol error code and message of the runner.
func probeErrorResponse(seq int64, err error) contract.Response {
	var pe *contract.Error
	if errors.As(err, &pe) {
		return contract.NewError(pe.Code, "%s", pe.Message).Response(seq)
	}
	return contract.NewError(contract.ErrorCodeOf(err), "%s", err.Error()).Response(seq)
}

// Handle executes one request. watch is acked by the server, which then
// consumes the subscription channel. Failed requests are written to
// [dispatch] with the command name, error code and error text; successful
// requests are logged at debug.
func (d *Dispatch) Handle(ctx context.Context, req contract.Request) contract.Response {
	resp := d.handle(ctx, req)
	log := d.component("dispatch")
	if !resp.OK {
		msg := "request failed"
		if req.Cmd == contract.CmdShutdown {
			msg = "shutdown refused"
		}
		log.Warn(msg, "cmd", req.Cmd, "code", string(resp.Code), "error", resp.Message, "seq", req.Seq)
		return resp
	}
	log.Debug("request ok", "cmd", req.Cmd, "seq", req.Seq)
	return resp
}

func (d *Dispatch) handle(ctx context.Context, req contract.Request) contract.Response {
	if d.probeBusy(req.Cmd) {
		// Starting, stopping or switching the engine mid-probe would corrupt
		// the run; the probe owns the engine until it finishes or is cancelled.
		return contract.NewError(contract.CodeBusy, "Идёт подбор стратегии — дождитесь окончания").Response(req.Seq)
	}
	switch req.Cmd {
	case contract.CmdHello:
		if req.Protocol != 0 && req.Protocol != contract.ProtocolVersion {
			return contract.NewError(contract.CodeProtocolMismatch,
				"helper speaks protocol %d, client announced %d", contract.ProtocolVersion, req.Protocol).Response(req.Seq)
		}
		return contract.Response{
			Seq:           req.Seq,
			OK:            true,
			Protocol:      contract.ProtocolVersion,
			HelperVersion: d.Version,
			HelperPID:     os.Getpid(),
		}

	case contract.CmdStatus:
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status(), Logs: d.Engine.Logs()}

	case contract.CmdUp:
		strategy := req.StrategyID
		if strategy == "" {
			strategy = d.Config.Get().StrategyID
		}
		if err := d.Engine.Start(ctx, strategy); err != nil {
			return contract.NewError(contract.ErrorCodeOf(err), "%s", err.Error()).Response(req.Seq)
		}
		_ = d.Config.SetStrategy(strategy)
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status()}

	case contract.CmdDown:
		if err := d.Engine.Stop(ctx); err != nil {
			return contract.NewError(contract.ErrorCodeOf(err), "%s", err.Error()).Response(req.Seq)
		}
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status()}

	case contract.CmdSetStrategy:
		if req.StrategyID == "" {
			return contract.NewError(contract.CodeBadRequest, "strategyId is required").Response(req.Seq)
		}
		if err := d.Engine.SetStrategy(req.StrategyID); err != nil {
			return contract.NewError(contract.ErrorCodeOf(err), "%s", err.Error()).Response(req.Seq)
		}
		if err := d.Config.SetStrategy(req.StrategyID); err != nil {
			return contract.NewError(contract.CodeEngineFailed, "persist strategy: %s", err.Error()).Response(req.Seq)
		}
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status()}

	case contract.CmdAutostartSet:
		if err := d.Config.SetAutoStart(req.Enabled); err != nil {
			return contract.NewError(contract.CodeEngineFailed, "persist autoStart: %s", err.Error()).Response(req.Seq)
		}
		status := d.status()
		d.broadcast(contract.Push{OK: true, Event: contract.EventEngineState, Status: status})
		return contract.Response{Seq: req.Seq, OK: true, Status: status}

	case contract.CmdGameFilterSet:
		if req.GameFilter == nil {
			return contract.NewError(contract.CodeBadRequest, "не переданы настройки Game Filter").Response(req.Seq)
		}
		settings, err := req.GameFilter.Validate()
		if err != nil {
			return probeErrorResponse(req.Seq, err)
		}
		// Apply to the engine first: if the engine refuses (busy, restart
		// failure), the saved config must stay untouched.
		prev := d.Config.Get().GameFilter
		if err := d.Engine.SetGameFilter(settings); err != nil {
			return contract.NewError(contract.ErrorCodeOf(err), "%s", err.Error()).Response(req.Seq)
		}
		if err := d.Config.SetGameFilter(settings); err != nil {
			// Roll the runtime back to the exact previous settings so engine
			// and config agree again.
			_ = d.Engine.SetGameFilter(prev)
			return contract.NewError(contract.CodeEngineFailed, "persist gameFilter: %s", err.Error()).Response(req.Seq)
		}
		status := d.status()
		d.broadcast(contract.Push{OK: true, Event: contract.EventEngineState, Status: status})
		return contract.Response{Seq: req.Seq, OK: true, Status: status}

	case contract.CmdListsGet:
		all, err := d.Lists.List()
		if err != nil {
			return contract.NewError(contract.CodeEngineFailed, "read lists: %s", err.Error()).Response(req.Seq)
		}
		return contract.Response{Seq: req.Seq, OK: true, Lists: all}

	case contract.CmdListsPut:
		if req.ID == "" {
			return contract.NewError(contract.CodeBadRequest, "id is required").Response(req.Seq)
		}
		if err := d.Lists.Save(req.ID, req.Entries); err != nil {
			return contract.NewError(contract.CodeBadRequest, "save list: %s", err.Error()).Response(req.Seq)
		}
		all, err := d.Lists.List()
		if err != nil {
			return contract.NewError(contract.CodeEngineFailed, "read lists: %s", err.Error()).Response(req.Seq)
		}
		d.broadcast(contract.Push{OK: true, Event: contract.EventListsChanged, Lists: all})
		return contract.Response{Seq: req.Seq, OK: true, Lists: all}

	case contract.CmdProbeState:
		if d.Probe == nil {
			return contract.NewError(contract.CodeEngineFailed, "strategy probe is not available").Response(req.Seq)
		}
		st := d.Probe.State()
		return contract.Response{Seq: req.Seq, OK: true, Probe: &st}

	case contract.CmdProbeStart:
		if d.Probe == nil {
			return contract.NewError(contract.CodeEngineFailed, "strategy probe is not available").Response(req.Seq)
		}
		st, err := d.Probe.Start()
		if err != nil {
			return probeErrorResponse(req.Seq, err)
		}
		return contract.Response{Seq: req.Seq, OK: true, Probe: &st}

	case contract.CmdProbeCancel:
		if d.Probe == nil {
			return contract.NewError(contract.CodeEngineFailed, "strategy probe is not available").Response(req.Seq)
		}
		st, err := d.Probe.Cancel()
		if err != nil {
			return probeErrorResponse(req.Seq, err)
		}
		return contract.Response{Seq: req.Seq, OK: true, Probe: &st}

	case contract.CmdWatch:
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status()}

	case contract.CmdShutdown:
		if d.RefuseShutdown {
			return contract.NewError(contract.CodeNoAccess,
				"служба SenBoost Helper не останавливается из приложения").Response(req.Seq)
		}
		d.component("dispatch").Info("shutdown requested", "cmd", req.Cmd, "seq", req.Seq)
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status()}

	default:
		return contract.NewError(contract.CodeBadRequest, "unknown command %q", req.Cmd).Response(req.Seq)
	}
}

func (d *Dispatch) status() *contract.EngineStatus {
	status := d.toContract(d.Engine.Status())
	return &status
}

func (d *Dispatch) toContract(status engine.Status) contract.EngineStatus {
	cfg := d.Config.Get()
	strategy := status.StrategyID
	if strategy == "" {
		strategy = cfg.StrategyID
	}
	return contract.EngineStatus{
		State:      contract.EngineState(status.State),
		Backend:    status.Backend,
		StrategyID: strategy,
		StartedAt:  status.StartedAt,
		Error:      status.Error,
		AutoStart:  cfg.AutoStart,
		GameFilter: cfg.GameFilter,
		EnginePID:  status.EnginePID,
	}
}
