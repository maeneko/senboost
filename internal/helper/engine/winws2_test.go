package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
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
	strategy, ok := strategies.WindowsGet("alt")
	if !ok {
		t.Fatal("alt is missing")
	}
	opts := winws2Options(root, binDir, contract.DefaultGameFilterSettings())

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
	strategy, _ := strategies.WindowsGet("general")
	opts := winws2Options(root, binDir, contract.DefaultGameFilterSettings())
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
	if _, err := buildWinws2Args(strategies.Strategy{}, winws2Options(root, binDir, contract.DefaultGameFilterSettings())); err == nil {
		t.Fatal("expected an error for an empty strategy")
	}
}

func TestBuildWinws2ArgsGameFilter(t *testing.T) {
	root, binDir := fakeAssets(t)
	strategy, ok := strategies.WindowsGet("alt")
	if !ok {
		t.Fatal("alt is missing")
	}
	const tcpRange = "20000-30000,4444"
	const udpRange = "40000-40100,5353"

	tests := []struct {
		name     string
		settings contract.GameFilterSettings
		wantTCP  string
		wantUDP  string
	}{
		{
			name:     "off keeps port 12",
			settings: contract.GameFilterSettings{Mode: contract.GameFilterOff, TCPRange: tcpRange, UDPRange: udpRange},
			wantTCP:  "12",
			wantUDP:  "12",
		},
		{
			name:     "tcp-udp uses both ranges",
			settings: contract.GameFilterSettings{Mode: contract.GameFilterTCPUDP, TCPRange: tcpRange, UDPRange: udpRange},
			wantTCP:  tcpRange,
			wantUDP:  udpRange,
		},
		{
			name:     "tcp uses tcp range only",
			settings: contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: tcpRange, UDPRange: udpRange},
			wantTCP:  tcpRange,
			wantUDP:  "12",
		},
		{
			name:     "udp uses udp range only",
			settings: contract.GameFilterSettings{Mode: contract.GameFilterUDP, TCPRange: tcpRange, UDPRange: udpRange},
			wantTCP:  "12",
			wantUDP:  udpRange,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args, err := buildWinws2Args(strategy, winws2Options(root, binDir, tt.settings))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				"--wf-tcp-out=80,443,2053,2083,2087,2096,8443," + tt.wantTCP,
				"--wf-udp-out=443,19294-19344,50000-50100," + tt.wantUDP,
				"--filter-tcp=" + tt.wantTCP,
				"--filter-udp=" + tt.wantUDP,
			} {
				if !hasArg(args, want) {
					t.Errorf("Game Filter args missing %q\nargs: %s", want, strings.Join(args, "\n"))
				}
			}
			for _, arg := range args {
				if strings.Contains(arg, "%") {
					t.Fatalf("unresolved placeholder %q", arg)
				}
			}
		})
	}

	t.Run("default range when enabled", func(t *testing.T) {
		settings := contract.DefaultGameFilterSettings()
		settings.Mode = contract.GameFilterTCPUDP
		args, err := buildWinws2Args(strategy, winws2Options(root, binDir, settings))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			"--wf-tcp-out=80,443,2053,2083,2087,2096,8443," + contract.DefaultGameFilterPorts,
			"--wf-udp-out=443,19294-19344,50000-50100," + contract.DefaultGameFilterPorts,
			"--filter-tcp=" + contract.DefaultGameFilterPorts,
			"--filter-udp=" + contract.DefaultGameFilterPorts,
		} {
			if !hasArg(args, want) {
				t.Errorf("default Game Filter args missing %q\nargs: %s", want, strings.Join(args, "\n"))
			}
		}
	})
}

func hasArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func withTrailingSeparator(dir string) string {
	if strings.HasSuffix(dir, string(os.PathSeparator)) {
		return dir
	}
	return dir + string(os.PathSeparator)
}
