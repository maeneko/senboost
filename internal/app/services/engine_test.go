package services

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/maeneko/senboost/internal/app/events"
	"github.com/maeneko/senboost/internal/app/helperclient"
	"github.com/maeneko/senboost/internal/contract"
	helper "github.com/maeneko/senboost/internal/helper"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
	"github.com/maeneko/senboost/internal/helper/server"
	"github.com/maeneko/senboost/internal/strategies"
)

func TestStrategiesExposesCatalog(t *testing.T) {
	service := NewEngineService(Deps{})
	list := service.Strategies()
	// The picker shows the platform catalog: the Linux nfqws catalog on
	// linux, the Windows winws2 catalog everywhere else.
	wantCatalog := strategies.WindowsAll()
	if runtime.GOOS == "linux" {
		wantCatalog = strategies.LinuxAll()
	}
	if len(list) != len(wantCatalog) {
		t.Fatalf("strategies = %d, want %d on %s", len(list), len(wantCatalog), runtime.GOOS)
	}
	seen := make(map[string]string, len(list))
	for _, item := range list {
		if item.ID == "" || item.Name == "" {
			t.Fatalf("empty strategy entry: %+v", item)
		}
		if item.Profiles < 1 {
			t.Fatalf("strategy %q profiles = %d, want >= 1", item.ID, item.Profiles)
		}
		seen[item.ID] = item.Name
	}
	if seen["alt"] != "ALT" || seen["general"] != "Стандартная" {
		t.Fatalf("unexpected names: alt=%q general=%q", seen["alt"], seen["general"])
	}
	for _, want := range wantCatalog {
		if seen[want.ID] != want.Name {
			t.Fatalf("catalog strategy %q = %q, want %q", want.ID, seen[want.ID], want.Name)
		}
	}
}

func TestEngineServiceSetGameFilterUpdatesBus(t *testing.T) {
	t.Setenv("SENBOOST_NO_SPAWN", "1")
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")

	addr := filepath.Join("/tmp", fmt.Sprintf("senboost-svc-test-%d.sock", time.Now().UnixNano()))
	if runtime.GOOS == "windows" {
		addr = fmt.Sprintf(`\\.\pipe\senboost-svc-test-%d`, time.Now().UnixNano())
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
	if concrete, ok := fakeEng.(*engine.Fake); ok {
		concrete.SetTransitionDelay(time.Millisecond)
	}
	dispatch := helper.NewDispatch(fakeEng, cfg, store, contract.HelperVersion)
	srv := server.New(addr, dispatch, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx) }()
	defer srv.Close()

	client := helperclient.New(addr)
	defer client.Close()

	bus := events.New()
	var mu sync.Mutex
	var emitted []contract.EngineStatus
	bus.SetEmitter(func(name string, data any) {
		if name != contract.EventEngineState {
			return
		}
		if status, ok := data.(contract.EngineStatus); ok {
			mu.Lock()
			emitted = append(emitted, status)
			mu.Unlock()
		}
	})
	service := NewEngineService(Deps{Client: client, Bus: bus})

	settings := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443", UDPRange: "50000-50100"}
	status, err := service.SetGameFilter(settings)
	if err != nil {
		t.Fatalf("SetGameFilter: %v", err)
	}
	if status.GameFilter != settings {
		t.Fatalf("returned gameFilter = %+v, want %+v", status.GameFilter, settings)
	}
	if got := bus.State().GameFilter; got != settings {
		t.Fatalf("bus state gameFilter = %+v, want %+v", got, settings)
	}
	mu.Lock()
	count := len(emitted)
	last := contract.EngineStatus{}
	if count > 0 {
		last = emitted[count-1]
	}
	mu.Unlock()
	if count == 0 || last.GameFilter != settings {
		t.Fatalf("emitted engine:state = %+v, want gameFilter %+v", emitted, settings)
	}
}
