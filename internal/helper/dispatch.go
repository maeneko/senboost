// Package dispatch translates contract requests into engine, config and list
// operations and fans state/log/lists changes out to watch subscribers.
package helper

import (
	"context"
	"os"
	"sync"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
)

// Dispatch implements the helper command surface.
type Dispatch struct {
	Engine  engine.Engine
	Config  *config.Store
	Lists   *lists.Store
	Version string
	// Shutdown stops the helper process after the shutdown response is sent.
	Shutdown func()

	mu      sync.Mutex
	subs    map[int]chan contract.Push
	nextSub int
}

// NewDispatch wires the fake engine to its stores and starts forwarding
// engine notifications to subscribers.
func NewDispatch(eng engine.Engine, cfg *config.Store, store *lists.Store, version string) *Dispatch {
	d := &Dispatch{
		Engine:  eng,
		Config:  cfg,
		Lists:   store,
		Version: version,
		subs:    make(map[int]chan contract.Push),
	}
	eng.SetObserver(d)
	return d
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

// EngineStateChanged implements engine.Observer.
func (d *Dispatch) EngineStateChanged(status engine.Status) {
	st := d.toContract(status)
	d.broadcast(contract.Push{OK: true, Event: contract.EventEngineState, Status: &st})
}

// EngineLog implements engine.Observer.
func (d *Dispatch) EngineLog(line string) {
	d.broadcast(contract.Push{OK: true, Event: contract.EventEngineLog, Lines: []string{line}})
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

// Handle executes one request. watch is acked by the server, which then
// consumes the subscription channel.
func (d *Dispatch) Handle(ctx context.Context, req contract.Request) contract.Response {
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

	case contract.CmdWatch:
		return contract.Response{Seq: req.Seq, OK: true, Status: d.status()}

	case contract.CmdShutdown:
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
		EnginePID:  status.EnginePID,
	}
}
