package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/strategies"
)

func fakeAssets(t *testing.T) (root, binDir string) {
	t.Helper()
	root = t.TempDir()
	binDir = filepath.Join(root, "bin")
	for _, dir := range []string{binDir, filepath.Join(root, "lists"), filepath.Join(root, "lua")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(binDir, "winws2.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, binDir
}

func TestWinws2Assets(t *testing.T) {
	root, binDir := fakeAssets(t)
	gotBin, gotExe, err := winws2Assets(root)
	if err != nil {
		t.Fatal(err)
	}
	if gotBin != binDir {
		t.Fatalf("binDir = %q, want %q", gotBin, binDir)
	}
	if gotExe != filepath.Join(binDir, "winws2.exe") {
		t.Fatalf("exe = %q", gotExe)
	}

	if _, _, err := winws2Assets(filepath.Join(root, "missing")); err == nil {
		t.Fatal("expected an error when winws2.exe is missing")
	}
	if _, _, err := winws2Assets(""); err == nil {
		t.Fatal("expected an error for an empty assets dir")
	}
}

func TestBuildWinws2ArgsALT(t *testing.T) {
	root, binDir := fakeAssets(t)
	strategy, ok := strategies.Get("alt")
	if !ok {
		t.Fatal("alt is missing")
	}
	opts := winws2Options(root, binDir)

	args, err := buildWinws2Args(strategy, opts)
	if err != nil {
		t.Fatal(err)
	}

	bin := withTrailingSeparator(binDir)
	lists := withTrailingSeparator(filepath.Join(root, "lists"))
	lua := withTrailingSeparator(filepath.Join(root, "lua"))
	wantPrefix := []string{
		"--wf-tcp-out=80,443,2053,2083,2087,2096,8443,12",
		"--wf-udp-out=443,19294-19344,50000-50100,12",
		"--wf-tcp-empty=1",
		"--ipcache-hostname=1",
		`--lua-init=@` + lua + `wssize-compensate.lua`,
		`--lua-init=@` + lua + `wssize-retry.lua`,
		`--lua-init=@` + lua + `blobs.lua`,
		`--lua-init=@` + lua + `zapret-lib.lua`,
		`--lua-init=@` + lua + `zapret-antidpi.lua`,
		"--template=i",
		`--ipset-exclude=` + lists + `ipset-exclude.txt`,
	}
	if len(args) < len(wantPrefix) {
		t.Fatalf("args = %d, want >= %d", len(args), len(wantPrefix))
	}
	for i, want := range wantPrefix {
		if args[i] != want {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want)
		}
	}
	if strings.Contains(strings.Join(args, " "), "%BIN%") {
		t.Fatalf("BIN placeholder survived (binDir %q)", bin)
	}
	for _, arg := range args {
		if strings.Contains(arg, "%") {
			t.Fatalf("unresolved placeholder %q", arg)
		}
		if strings.Contains(arg, `"`) {
			t.Fatalf("literal batch quote in argv %q", arg)
		}
	}
	joined := strings.Join(args, "\n")
	if !strings.Contains(joined, "--name=GooglevideoWS") {
		t.Fatal("YoutubeWS profile is missing")
	}
	if !strings.Contains(joined, "--name=Domain Quic") {
		t.Fatal("quoted profile name was not normalized to one argv element")
	}
}

func TestBuildWinws2ArgsWithoutYoutubeWS(t *testing.T) {
	root, binDir := fakeAssets(t)
	strategy, _ := strategies.Get("general")
	opts := winws2Options(root, binDir)
	opts.YoutubeWS = false

	args, err := buildWinws2Args(strategy, opts)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, "\n")
	for _, unwanted := range []string{"GooglevideoWS", "wssize", "--wf-tcp-empty=1", "--ipcache-hostname=1"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("unexpected %q with YoutubeWS disabled", unwanted)
		}
	}
	if strings.Contains(joined, "%") {
		t.Fatal("unresolved placeholder with YoutubeWS disabled")
	}
	if args[len(args)-1] != "--lua-desync=fake:blob=ACTIVE_GAME:repeats=12:payload=all" {
		t.Fatalf("last arg = %q", args[len(args)-1])
	}
}

func TestBuildWinws2ArgsRejectsEmptyStrategy(t *testing.T) {
	root, binDir := fakeAssets(t)
	if _, err := buildWinws2Args(strategies.Strategy{}, winws2Options(root, binDir)); err == nil {
		t.Fatal("expected an error for an empty strategy")
	}
}

func withTrailingSeparator(dir string) string {
	if strings.HasSuffix(dir, string(os.PathSeparator)) {
		return dir
	}
	return dir + string(os.PathSeparator)
}
