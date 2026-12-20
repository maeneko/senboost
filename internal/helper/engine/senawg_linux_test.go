//go:build linux

package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/maeneko/senboost/internal/strategies"
)

func TestZapretRustStartBlockedBySenAWG(t *testing.T) {
	t.Setenv("SENBOOST_SENAWG_RUNNING", "1")

	root := t.TempDir()
	repo := filepath.Join(root, "cache", "zapret-discord-youtube-linux")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "zapret-rust"), []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	strategy, ok := strategies.Get("general")
	if !ok {
		t.Fatal("general strategy missing")
	}
	if err := os.WriteFile(filepath.Join(repo, strategy.File), []byte("@echo off\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	engine := NewZapretRust(Config{AssetsDir: root})
	err := engine.Start(context.Background(), strategy.ID)
	if !errors.Is(err, ErrSenAWGRunning) {
		t.Fatalf("Start() error = %v, want ErrSenAWGRunning", err)
	}
	if status := engine.Status(); status.State != StateError || status.Error != ErrSenAWGRunning.Error() {
		t.Fatalf("Status() = %+v, want error %q", status, ErrSenAWGRunning.Error())
	}
}
