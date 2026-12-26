package helper

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
)

// gameFilterEngine wraps a real fake engine and records SetGameFilter calls,
// so rollback and error paths can be observed.
type gameFilterEngine struct {
	engine.Engine
	mu    sync.Mutex
	calls []contract.GameFilterSettings
	err   error
}

func (g *gameFilterEngine) SetGameFilter(settings contract.GameFilterSettings) error {
	g.mu.Lock()
	g.calls = append(g.calls, settings)
	err := g.err
	g.mu.Unlock()
	if err != nil {
		return err
	}
	return g.Engine.SetGameFilter(settings)
}

func (g *gameFilterEngine) recordedCalls() []contract.GameFilterSettings {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]contract.GameFilterSettings(nil), g.calls...)
}

func newGameFilterDispatch(t *testing.T, eng engine.Engine) (*Dispatch, *config.Store, string) {
	t.Helper()
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "state", "engine.json")
	cfg, err := config.Open(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	store, err := lists.Open(filepath.Join(dir, "lists"))
	if err != nil {
		t.Fatal(err)
	}
	return NewDispatch(eng, cfg, store, "test"), cfg, cfgPath
}

func gameFilterRequest(seq int64, settings contract.GameFilterSettings) contract.Request {
	return contract.Request{Seq: seq, Cmd: contract.CmdGameFilterSet, GameFilter: &settings}
}

func TestDispatchGameFilterSet(t *testing.T) {
	fakeEng := engine.NewFake()
	if concrete, ok := fakeEng.(*engine.Fake); ok {
		concrete.SetTransitionDelay(1)
	}
	rec := &gameFilterEngine{Engine: fakeEng}
	d, cfg, cfgPath := newGameFilterDispatch(t, rec)
	ctx := context.Background()

	ch, unsubscribe := d.Subscribe()
	defer unsubscribe()

	initial := d.Handle(ctx, contract.Request{Seq: 1, Cmd: contract.CmdStatus})
	if !initial.OK || initial.Status == nil || initial.Status.GameFilter != contract.DefaultGameFilterSettings() {
		t.Fatalf("initial status = %+v, want default off Game Filter", initial.Status)
	}

	settings := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: " 80 , 443 ,1024-65535 ", UDPRange: "50000-50100"}
	want := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443,1024-65535", UDPRange: "50000-50100"}
	resp := d.Handle(ctx, gameFilterRequest(2, settings))
	if !resp.OK || resp.Status == nil || resp.Status.GameFilter != want {
		t.Fatalf("gamefilter-set = %+v, want GameFilter %+v", resp, want)
	}
	if cfg.Get().GameFilter != want {
		t.Fatalf("config gameFilter = %+v after set", cfg.Get().GameFilter)
	}
	reloaded, err := config.Open(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Get().GameFilter != want {
		t.Fatalf("gameFilter was not persisted to disk: %+v", reloaded.Get().GameFilter)
	}
	if got := rec.recordedCalls(); len(got) != 1 || got[0] != want {
		t.Fatalf("engine SetGameFilter calls = %+v, want [%+v]", got, want)
	}

	// The last engine:state push must carry the updated GameFilter value.
	var last *contract.EngineStatus
drain:
	for {
		select {
		case push := <-ch:
			if push.Event == contract.EventEngineState && push.Status != nil {
				st := *push.Status
				last = &st
			}
		default:
			break drain
		}
	}
	if last == nil || last.GameFilter != want {
		t.Fatalf("last engine:state push = %+v, want gameFilter %+v", last, want)
	}

	// Status command reports the saved value too.
	statusResp := d.Handle(ctx, contract.Request{Seq: 3, Cmd: contract.CmdStatus})
	if !statusResp.OK || statusResp.Status == nil || statusResp.Status.GameFilter != want {
		t.Fatalf("status after set = %+v", statusResp.Status)
	}

	off := contract.DefaultGameFilterSettings()
	offResp := d.Handle(ctx, gameFilterRequest(4, off))
	if !offResp.OK || offResp.Status == nil || offResp.Status.GameFilter != off {
		t.Fatalf("gamefilter-set off = %+v", offResp)
	}
	if cfg.Get().GameFilter != off {
		t.Fatalf("config gameFilter = %+v after off", cfg.Get().GameFilter)
	}
	reloaded, err = config.Open(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Get().GameFilter != off {
		t.Fatalf("gameFilter off was not persisted: %+v", reloaded.Get().GameFilter)
	}
	if got := rec.recordedCalls(); len(got) != 2 || got[0] != want || got[1] != off {
		t.Fatalf("engine SetGameFilter calls = %+v, want [%+v %+v]", got, want, off)
	}
}

func TestDispatchGameFilterMissingSettings(t *testing.T) {
	fakeEng := engine.NewFake()
	rec := &gameFilterEngine{Engine: fakeEng}
	d, cfg, _ := newGameFilterDispatch(t, rec)

	resp := d.Handle(context.Background(), contract.Request{Seq: 1, Cmd: contract.CmdGameFilterSet})
	if resp.OK || resp.Code != contract.CodeBadRequest {
		t.Fatalf("missing settings = %+v, want BAD_REQUEST", resp)
	}
	if len(rec.recordedCalls()) != 0 {
		t.Fatalf("engine called with missing settings: %+v", rec.recordedCalls())
	}
	if cfg.Get().GameFilter != contract.DefaultGameFilterSettings() {
		t.Fatalf("config changed on missing settings: %+v", cfg.Get().GameFilter)
	}
}

func TestDispatchGameFilterValidation(t *testing.T) {
	tests := []struct {
		name     string
		settings contract.GameFilterSettings
		want     string
	}{
		{
			name:     "unknown mode",
			settings: contract.GameFilterSettings{Mode: "both", TCPRange: "1024-65535", UDPRange: "1024-65535"},
			want:     "неизвестный режим Game Filter",
		},
		{
			name:     "bad tcp range",
			settings: contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "0", UDPRange: "1024-65535"},
			want:     "некорректный диапазон портов TCP",
		},
		{
			name:     "bad udp range even if mode ignores it",
			settings: contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "1024-65535", UDPRange: "65536"},
			want:     "некорректный диапазон портов UDP",
		},
		{
			name:     "empty settings",
			settings: contract.GameFilterSettings{},
			want:     "неизвестный режим Game Filter",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeEng := engine.NewFake()
			rec := &gameFilterEngine{Engine: fakeEng}
			d, cfg, _ := newGameFilterDispatch(t, rec)

			resp := d.Handle(context.Background(), gameFilterRequest(1, tt.settings))
			if resp.OK || resp.Code != contract.CodeBadRequest {
				t.Fatalf("resp = %+v, want BAD_REQUEST", resp)
			}
			if !strings.Contains(resp.Message, tt.want) {
				t.Fatalf("message = %q, want contains %q", resp.Message, tt.want)
			}
			if got := rec.recordedCalls(); len(got) != 0 {
				t.Fatalf("engine called on invalid settings: %+v", got)
			}
			if cfg.Get().GameFilter != contract.DefaultGameFilterSettings() {
				t.Fatalf("config changed on invalid settings: %+v", cfg.Get().GameFilter)
			}
		})
	}
}

func TestDispatchGameFilterEngineErrorKeepsConfig(t *testing.T) {
	fakeEng := engine.NewFake()
	rec := &gameFilterEngine{Engine: fakeEng, err: engine.ErrBusy}
	d, cfg, _ := newGameFilterDispatch(t, rec)
	settings := contract.GameFilterSettings{Mode: contract.GameFilterTCPUDP, TCPRange: "80", UDPRange: "53"}

	resp := d.Handle(context.Background(), gameFilterRequest(1, settings))
	if resp.OK || resp.Code != contract.CodeEngineFailed || !strings.Contains(resp.Message, "engine is busy") {
		t.Fatalf("gamefilter-set with busy engine = %+v", resp)
	}
	if cfg.Get().GameFilter != contract.DefaultGameFilterSettings() {
		t.Fatalf("config changed although the engine refused: %+v", cfg.Get().GameFilter)
	}
	if got := rec.recordedCalls(); len(got) != 1 || got[0] != settings {
		t.Fatalf("engine calls = %+v, want [%+v]", got, settings)
	}
}

func TestDispatchGameFilterPersistFailureRollsBackEngine(t *testing.T) {
	fakeEng := engine.NewFake()
	rec := &gameFilterEngine{Engine: fakeEng}
	d, cfg, cfgPath := newGameFilterDispatch(t, rec)
	ctx := context.Background()

	prev := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443", UDPRange: "50000-50100"}
	if resp := d.Handle(ctx, gameFilterRequest(1, prev)); !resp.OK {
		t.Fatalf("initial gamefilter-set = %+v", resp)
	}

	// Replacing the state directory with a file makes the config save fail
	// (the store recreates missing directories, so removing it is not enough).
	stateDir := filepath.Dir(cfgPath)
	if err := os.RemoveAll(stateDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateDir, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}

	next := contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: "1024-65535", UDPRange: "5353"}
	resp := d.Handle(ctx, gameFilterRequest(2, next))
	if resp.OK || resp.Code != contract.CodeEngineFailed || !strings.Contains(resp.Message, "persist gameFilter") {
		t.Fatalf("gamefilter-set with failing save = %+v", resp)
	}
	if cfg.Get().GameFilter != prev {
		t.Fatalf("in-memory config = %+v after persist failure, want %+v", cfg.Get().GameFilter, prev)
	}
	if got := rec.recordedCalls(); len(got) != 3 || got[0] != prev || got[1] != next || got[2] != prev {
		t.Fatalf("engine calls = %+v, want [%+v %+v %+v]", got, prev, next, prev)
	}
}
