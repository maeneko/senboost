package migrate

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/maeneko/senboost/internal/app/settings"
	"github.com/maeneko/senboost/internal/contract"
)

func boolPtr(v bool) *bool { return &v }

func TestReadAtKeepsNullsAndValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	data := `{"strategyId":"alt12","autoStart":false,"closeToTray":false,"trayHintShown":true}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	imp, ok := ReadAt(path)
	if !ok {
		t.Fatal("settings not read")
	}
	if imp.StrategyID == nil || *imp.StrategyID != "alt12" {
		t.Fatalf("strategy = %v", imp.StrategyID)
	}
	if imp.AutoStart == nil || *imp.AutoStart {
		t.Fatalf("autoStart = %v", imp.AutoStart)
	}
	if imp.CloseToTray == nil || *imp.CloseToTray {
		t.Fatalf("closeToTray = %v", imp.CloseToTray)
	}
	if imp.TrayHintShown == nil || !*imp.TrayHintShown {
		t.Fatalf("trayHintShown = %v", imp.TrayHintShown)
	}

	imp, ok = ReadAt(filepath.Join(t.TempDir(), "missing.json"))
	if ok {
		t.Fatalf("missing file produced %+v", imp)
	}
}

func TestReadAtIgnoresNullAndCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"strategyId":null,"autoStart":null,"closeToTray":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	imp, ok := ReadAt(path)
	if !ok {
		t.Fatal("settings not read")
	}
	if imp.HasHelperFields() {
		t.Fatalf("null fields reported as helper fields: %+v", imp)
	}

	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadAt(path); ok {
		t.Fatal("corrupt file read as settings")
	}
}

func TestApplyUIWritesCloseToTray(t *testing.T) {
	store, err := settings.Open(filepath.Join(t.TempDir(), "ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !store.GetCloseToTray() {
		t.Fatal("default close-to-tray must be true")
	}
	if err := ApplyUI(store, Import{CloseToTray: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	if store.GetCloseToTray() {
		t.Fatal("close-to-tray not applied")
	}
	// nil means "not chosen": the current value must survive.
	if err := ApplyUI(store, Import{}); err != nil {
		t.Fatal(err)
	}
	if store.GetCloseToTray() {
		t.Fatal("nil close-to-tray overwrote the store")
	}
}

type fakeHelper struct {
	strategy  string
	autoStart *bool
	calls     int
}

func (f *fakeHelper) SetStrategy(_ context.Context, id string) (contract.EngineStatus, error) {
	f.strategy = id
	f.calls++
	return contract.EngineStatus{}, nil
}

func (f *fakeHelper) SetAutoStart(_ context.Context, enabled bool) (contract.EngineStatus, error) {
	f.autoStart = &enabled
	f.calls++
	return contract.EngineStatus{}, nil
}

func TestApplyHelperSkipsUnknownStrategyAndKeepsAutoStart(t *testing.T) {
	strategy := "alt12"
	helper := &fakeHelper{}
	imp := Import{StrategyID: &strategy, AutoStart: boolPtr(false)}
	if err := ApplyHelper(context.Background(), helper, imp); err != nil {
		t.Fatal(err)
	}
	if helper.strategy != "alt12" || helper.autoStart == nil || *helper.autoStart {
		t.Fatalf("helper = %+v", helper)
	}

	unknown := "strategy-from-1.9"
	helper = &fakeHelper{}
	if err := ApplyHelper(context.Background(), helper, Import{StrategyID: &unknown}); err != nil {
		t.Fatal(err)
	}
	if helper.calls != 0 {
		t.Fatalf("unknown strategy reached the helper: %+v", helper)
	}
}

func TestMarkIsOneShot(t *testing.T) {
	stateDir := t.TempDir()
	if Done(stateDir) {
		t.Fatal("fresh dir reported as migrated")
	}
	strategy := "alt12"
	if err := Mark(stateDir, Import{StrategyID: &strategy, CloseToTray: boolPtr(false)}, "/tmp/old/settings.json"); err != nil {
		t.Fatal(err)
	}
	if !Done(stateDir) {
		t.Fatal("marker not written")
	}
	if _, ok := Read(stateDir); ok {
		t.Fatal("Read returned settings after the marker")
	}
}
