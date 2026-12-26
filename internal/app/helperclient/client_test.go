package helperclient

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

	"github.com/maeneko/senboost/internal/contract"
	helper "github.com/maeneko/senboost/internal/helper"
	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/lists"
	"github.com/maeneko/senboost/internal/helper/server"
)

func TestClientLifecycleOverUnixSocket(t *testing.T) {
	t.Setenv("SENBOOST_NO_SPAWN", "1")
	// The fake engine still refuses Up while a SenAWG tunnel is active; keep this
	// lifecycle test independent of what runs on the developer's machine.
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")

	addr := filepath.Join("/tmp", fmt.Sprintf("senboost-test-%d.sock", time.Now().UnixNano()))
	if runtime.GOOS == "windows" {
		addr = fmt.Sprintf(`\\.\pipe\senboost-test-%d`, time.Now().UnixNano())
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
	fake := engine.NewFake()
	if concrete, ok := fake.(*engine.Fake); ok {
		concrete.SetTransitionDelay(time.Millisecond)
	}
	dispatch := helper.NewDispatch(fake, cfg, store, contract.HelperVersion)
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
	var pushes []contract.Push
	client.OnPush(func(push contract.Push) {
		mu.Lock()
		defer mu.Unlock()
		pushes = append(pushes, push)
	})
	client.OnLink(func(state contract.LinkState) {
		mu.Lock()
		defer mu.Unlock()
		// Link changes are recorded through the same client snapshot; no-op.
		_ = state
	})

	status, _, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.State != contract.StateOff || status.Backend != "fake" {
		t.Fatalf("initial status = %+v", status)
	}

	status, err = client.Up(ctx, "fake-a")
	if err != nil {
		t.Fatalf("up: %v", err)
	}
	if status.State != contract.StateOn || status.StrategyID != "fake-a" || status.EnginePID == 0 {
		t.Fatalf("status after up = %+v", status)
	}

	status, err = client.Down(ctx)
	if err != nil {
		t.Fatalf("down: %v", err)
	}
	if status.State != contract.StateOff {
		t.Fatalf("status after down = %+v", status)
	}

	all, err := client.Lists(ctx)
	if err != nil || len(all) == 0 {
		t.Fatalf("lists: %v %v", all, err)
	}
	all, err = client.SaveList(ctx, "youtube", []string{"example.test"})
	if err != nil {
		t.Fatalf("save list: %v", err)
	}
	found := false
	for _, list := range all {
		if list.ID == "youtube" && len(list.Entries) == 1 && list.Entries[0] == "example.test" {
			found = true
		}
	}
	if !found {
		t.Fatalf("list override missing: %+v", all)
	}
	if _, err := client.SetAutoStart(ctx, true); err != nil {
		t.Fatalf("autostart: %v", err)
	}
	settings := contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "80,443", UDPRange: "50000-50100"}
	status, err = client.SetGameFilter(ctx, settings)
	if err != nil {
		t.Fatalf("game filter set: %v", err)
	}
	if status.GameFilter != settings {
		t.Fatalf("status after game filter set = %+v, want %+v", status.GameFilter, settings)
	}
	off := contract.DefaultGameFilterSettings()
	status, err = client.SetGameFilter(ctx, off)
	if err != nil {
		t.Fatalf("game filter off: %v", err)
	}
	if status.GameFilter != off {
		t.Fatalf("status after game filter off = %+v, want %+v", status.GameFilter, off)
	}

	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	count := len(pushes)
	mu.Unlock()
	if count == 0 {
		t.Fatal("no watch pushes received")
	}

	if _, err := client.Call(ctx, contract.Request{Cmd: "nope"}); err == nil {
		t.Fatal("unknown command should fail")
	}
}
