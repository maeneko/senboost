package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

// fakeNfqwsAssets builds the Linux payload layout (nfqws + bin/ + lists/)
// inside dir and returns dir.
func fakeNfqwsAssets(t *testing.T, dir string) string {
	t.Helper()
	for _, sub := range []string{"", "bin", "lists"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "nfqws"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolveNfqws(t *testing.T) {
	t.Run("flat layout", func(t *testing.T) {
		root := fakeNfqwsAssets(t, t.TempDir())
		baseDir, binPath, err := resolveNfqws(root)
		if err != nil {
			t.Fatalf("resolveNfqws: %v", err)
		}
		if baseDir != root || binPath != filepath.Join(root, "nfqws") {
			t.Fatalf("got (%q, %q), want (%q, %q)", baseDir, binPath, root, filepath.Join(root, "nfqws"))
		}
	})

	t.Run("linux subdirectory layout", func(t *testing.T) {
		root := t.TempDir()
		dir := fakeNfqwsAssets(t, filepath.Join(root, "linux"))
		baseDir, binPath, err := resolveNfqws(root)
		if err != nil {
			t.Fatalf("resolveNfqws: %v", err)
		}
		if baseDir != dir || binPath != filepath.Join(dir, "nfqws") {
			t.Fatalf("got (%q, %q), want (%q, %q)", baseDir, binPath, dir, filepath.Join(dir, "nfqws"))
		}
	})

	t.Run("errors", func(t *testing.T) {
		if _, _, err := resolveNfqws(""); err == nil {
			t.Fatal("empty assets dir accepted")
		}
		missing := t.TempDir()
		if _, _, err := resolveNfqws(missing); err == nil {
			t.Fatal("missing nfqws accepted")
		}
		noBin := fakeNfqwsAssets(t, t.TempDir())
		if err := os.RemoveAll(filepath.Join(noBin, "bin")); err != nil {
			t.Fatal(err)
		}
		if _, _, err := resolveNfqws(noBin); err == nil {
			t.Fatal("missing bin/ accepted")
		}
		noLists := fakeNfqwsAssets(t, t.TempDir())
		if err := os.RemoveAll(filepath.Join(noLists, "lists")); err != nil {
			t.Fatal(err)
		}
		if _, _, err := resolveNfqws(noLists); err == nil {
			t.Fatal("missing lists/ accepted")
		}
		dirInsteadOfBin := fakeNfqwsAssets(t, t.TempDir())
		if err := os.Remove(filepath.Join(dirInsteadOfBin, "nfqws")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dirInsteadOfBin, "nfqws"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, _, err := resolveNfqws(dirInsteadOfBin); err == nil {
			t.Fatal("directory named nfqws accepted")
		}
	})
}

func TestBuildNfqwsArgsALT(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	strategy, ok := strategies.LinuxGet("alt")
	if !ok {
		t.Fatal("linux alt is missing")
	}
	opts := nfqwsOptionsFor(root, contract.DefaultGameFilterSettings())

	args, tcpPorts, udpPorts, err := buildNfqwsArgs(strategy, opts)
	if err != nil {
		t.Fatalf("buildNfqwsArgs: %v", err)
	}
	if len(args) < 10 {
		t.Fatalf("args = %d, want >= 10: %v", len(args), args)
	}
	if args[0] != "--qnum=220" || args[1] != "--dpi-desync-fwmark=0x40000000" {
		t.Fatalf("args prefix = %v, want --qnum=220 --dpi-desync-fwmark=0x40000000", args[:2])
	}
	if want := "80,443,2053,2083,2087,2096,8443,12"; tcpPorts != want {
		t.Fatalf("tcpPorts = %q, want %q", tcpPorts, want)
	}
	if want := "443,19294-19344,50000-50100,12"; udpPorts != want {
		t.Fatalf("udpPorts = %q, want %q", udpPorts, want)
	}

	bin := withTrailingSeparator(filepath.Join(root, "bin"))
	lists := withTrailingSeparator(filepath.Join(root, "lists"))
	for _, want := range []string{
		"--filter-udp=443",
		"--hostlist=" + lists + "list-general.txt",
		"--hostlist-exclude=" + lists + "list-exclude-user.txt",
		"--dpi-desync-fake-quic=" + bin + "quic_initial_www_google_com.bin",
		"--filter-tcp=12",
		"--filter-udp=12",
		"--new",
		"--dpi-desync=fake",
	} {
		if !hasArg(args, want) {
			t.Fatalf("args missing %q\nargs: %s", want, strings.Join(args, "\n"))
		}
	}
	for _, arg := range args {
		if strings.Contains(arg, "%") {
			t.Fatalf("unresolved placeholder %q", arg)
		}
		if strings.Contains(arg, `"`) {
			t.Fatalf("literal batch quote in argv %q", arg)
		}
		if strings.HasPrefix(arg, "--wf-tcp=") || strings.HasPrefix(arg, "--wf-udp=") {
			t.Fatalf("--wf-* token left in nfqws argv: %q", arg)
		}
	}
}

func TestBuildNfqwsArgsGameFilter(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	strategy, _ := strategies.LinuxGet("alt")
	const tcpRange = "20000-30000,4444"
	const udpRange = "40000-40100,5353"

	tests := []struct {
		name     string
		settings contract.GameFilterSettings
		wantTCP  string
		wantUDP  string
	}{
		{
			name:     "off uses port 12",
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
			args, tcpPorts, udpPorts, err := buildNfqwsArgs(strategy, nfqwsOptionsFor(root, tt.settings))
			if err != nil {
				t.Fatal(err)
			}
			if want := "80,443,2053,2083,2087,2096,8443," + tt.wantTCP; tcpPorts != want {
				t.Fatalf("tcpPorts = %q, want %q", tcpPorts, want)
			}
			if want := "443,19294-19344,50000-50100," + tt.wantUDP; udpPorts != want {
				t.Fatalf("udpPorts = %q, want %q", udpPorts, want)
			}
			for _, want := range []string{
				"--filter-tcp=" + tt.wantTCP,
				"--filter-udp=" + tt.wantUDP,
			} {
				if !hasArg(args, want) {
					t.Errorf("missing %q\nargs: %s", want, strings.Join(args, "\n"))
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
		args, tcpPorts, udpPorts, err := buildNfqwsArgs(strategy, nfqwsOptionsFor(root, settings))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(tcpPorts, contract.DefaultGameFilterPorts) || !strings.HasSuffix(udpPorts, contract.DefaultGameFilterPorts) {
			t.Fatalf("ports = (%q, %q), want default range suffix", tcpPorts, udpPorts)
		}
		for _, want := range []string{
			"--filter-tcp=" + contract.DefaultGameFilterPorts,
			"--filter-udp=" + contract.DefaultGameFilterPorts,
		} {
			if !hasArg(args, want) {
				t.Errorf("missing %q", want)
			}
		}
	})
}

func TestBuildNfqwsArgsUnescapesFakeTLSAuto(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	strategy, ok := strategies.LinuxGet("fake-tls-auto")
	if !ok {
		t.Fatal("linux fake-tls-auto is missing")
	}
	args, _, _, err := buildNfqwsArgs(strategy, nfqwsOptionsFor(root, contract.DefaultGameFilterSettings()))
	if err != nil {
		t.Fatalf("buildNfqwsArgs: %v", err)
	}
	bangs := 0
	for _, arg := range args {
		if arg == "--dpi-desync-fake-tls=!" {
			bangs++
		}
		if strings.Contains(arg, "^") {
			t.Fatalf("cmd escape survived in argv: %q", arg)
		}
	}
	if bangs == 0 {
		t.Fatalf("--dpi-desync-fake-tls=! missing from args of %s", strategy.ID)
	}
}

func TestBuildNfqwsArgsAllLinuxStrategies(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	opts := nfqwsOptionsFor(root, contract.DefaultGameFilterSettings())
	all := strategies.LinuxAll()
	if len(all) != 20 {
		t.Fatalf("linux catalog has %d strategies, want 20", len(all))
	}
	for _, s := range all {
		args, tcpPorts, udpPorts, err := buildNfqwsArgs(s, opts)
		if err != nil {
			t.Fatalf("%s: %v", s.ID, err)
		}
		if len(args) < 3 || args[0] != "--qnum=220" || args[1] != "--dpi-desync-fwmark=0x40000000" {
			t.Fatalf("%s: unexpected args prefix %v", s.ID, args[:2])
		}
		if tcpPorts == "" || udpPorts == "" {
			t.Fatalf("%s: empty port lists (%q, %q)", s.ID, tcpPorts, udpPorts)
		}
		if got := nftRulesScript(tcpPorts, udpPorts); !strings.Contains(got, "table inet zapretunix") {
			t.Fatalf("%s: bad nft script", s.ID)
		}
		for _, arg := range args {
			if strings.Contains(arg, "%") || strings.Contains(arg, `"`) {
				t.Fatalf("%s: bad arg %q", s.ID, arg)
			}
		}
	}
}

func TestBuildNfqwsArgsErrors(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	opts := nfqwsOptionsFor(root, contract.DefaultGameFilterSettings())

	minimal := strategies.Strategy{ID: "test", Args: []string{"--wf-tcp=80", "--wf-udp=53", "--filter-tcp=80"}}

	t.Run("empty strategy", func(t *testing.T) {
		if _, _, _, err := buildNfqwsArgs(strategies.Strategy{}, opts); err == nil {
			t.Fatal("empty strategy accepted")
		}
		if _, _, _, err := buildNfqwsArgs(strategies.Strategy{ID: "empty"}, opts); err == nil {
			t.Fatal("strategy without args accepted")
		}
	})
	t.Run("baseline minimal strategy works and drops quote-only tokens", func(t *testing.T) {
		s := minimal
		s.Args = []string{"--wf-tcp=80", `""`, "--wf-udp=53", "--filter-tcp=80"}
		args, tcpPorts, udpPorts, err := buildNfqwsArgs(s, opts)
		if err != nil {
			t.Fatal(err)
		}
		if tcpPorts != "80" || udpPorts != "53" {
			t.Fatalf("ports = (%q, %q)", tcpPorts, udpPorts)
		}
		if len(args) != 3 || args[2] != "--filter-tcp=80" {
			t.Fatalf("args = %v, want qnum, fwmark, --filter-tcp=80 only", args)
		}
	})
	t.Run("missing --wf-tcp", func(t *testing.T) {
		s := strategies.Strategy{ID: "no-tcp", Args: []string{"--wf-udp=53", "--filter-udp=53"}}
		if _, _, _, err := buildNfqwsArgs(s, opts); err == nil {
			t.Fatal("strategy without --wf-tcp accepted")
		}
	})
	t.Run("missing --wf-udp", func(t *testing.T) {
		s := strategies.Strategy{ID: "no-udp", Args: []string{"--wf-tcp=80", "--filter-tcp=80"}}
		if _, _, _, err := buildNfqwsArgs(s, opts); err == nil {
			t.Fatal("strategy without --wf-udp accepted")
		}
	})
	t.Run("duplicate --wf-tcp", func(t *testing.T) {
		s := strategies.Strategy{ID: "two-tcp", Args: []string{"--wf-tcp=80", "--wf-tcp=443", "--wf-udp=53"}}
		if _, _, _, err := buildNfqwsArgs(s, opts); err == nil {
			t.Fatal("strategy with two --wf-tcp accepted")
		}
	})
	t.Run("empty port list", func(t *testing.T) {
		s := strategies.Strategy{ID: "empty-ports", Args: []string{"--wf-tcp=", "--wf-udp=53"}}
		if _, _, _, err := buildNfqwsArgs(s, opts); err == nil {
			t.Fatal("empty --wf-tcp= list accepted")
		}
	})
	t.Run("unresolved placeholder", func(t *testing.T) {
		s := strategies.Strategy{ID: "placeholder", Args: []string{"--wf-tcp=80", "--wf-udp=53", "--hostlist=%LUA%foo.lua"}}
		if _, _, _, err := buildNfqwsArgs(s, opts); err == nil {
			t.Fatal("unresolved placeholder accepted")
		}
	})
	t.Run("missing dirs", func(t *testing.T) {
		if _, _, _, err := buildNfqwsArgs(minimal, nfqwsOptions{BaseDir: root}); err == nil {
			t.Fatal("empty BinDir/ListsDir accepted")
		}
	})
}

func TestBuildNfqwsArgsReplacesLegacyGameFilterPlaceholder(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	opts := nfqwsOptionsFor(root, contract.GameFilterSettings{Mode: contract.GameFilterTCP, TCPRange: "2000-3000"})
	s := strategies.Strategy{ID: "legacy", Args: []string{"--wf-tcp=%GameFilter%", "--wf-udp=53", "--filter-tcp=%GameFilter%"}}
	args, tcpPorts, udpPorts, err := buildNfqwsArgs(s, opts)
	if err != nil {
		t.Fatal(err)
	}
	if tcpPorts != "2000-3000" || udpPorts != "53" {
		t.Fatalf("ports = (%q, %q)", tcpPorts, udpPorts)
	}
	if !hasArg(args, "--filter-tcp=2000-3000") {
		t.Fatalf("args = %v", args)
	}
}

func TestNFTRulesScript(t *testing.T) {
	t.Run("tcp and udp", func(t *testing.T) {
		want := `table inet zapretunix {
	chain post {
		type filter hook postrouting priority mangle; policy accept;
		meta mark and 0x40000000 == 0 tcp dport {80,443,2053} ct original packets 1-6 queue num 220 bypass comment "Added by zapret script"
		meta mark and 0x40000000 == 0 udp dport {443,19294-19344} ct original packets 1-6 queue num 220 bypass comment "Added by zapret script"
	}
	chain pre {
		type filter hook prerouting priority filter; policy accept;
		tcp sport {80,443,2053} ct reply packets 1-3 queue num 220 bypass comment "Added by zapret script"
	}
}
`
		if got := nftRulesScript("80,443,2053", "443,19294-19344"); got != want {
			t.Fatalf("nftRulesScript(tcp+udp) mismatch:\n got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("udp only", func(t *testing.T) {
		want := `table inet zapretunix {
	chain post {
		type filter hook postrouting priority mangle; policy accept;
		meta mark and 0x40000000 == 0 udp dport {443} ct original packets 1-6 queue num 220 bypass comment "Added by zapret script"
	}
	chain pre {
		type filter hook prerouting priority filter; policy accept;
	}
}
`
		if got := nftRulesScript("", "443"); got != want {
			t.Fatalf("nftRulesScript(udp only) mismatch:\n got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("custom ranges", func(t *testing.T) {
		got := nftRulesScript("80,20000-30000,4444", "53,40000-40100")
		for _, want := range []string{
			`tcp dport {80,20000-30000,4444} ct original packets 1-6 queue num 220 bypass`,
			`udp dport {53,40000-40100} ct original packets 1-6 queue num 220 bypass`,
			`tcp sport {80,20000-30000,4444} ct reply packets 1-3 queue num 220 bypass`,
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("script missing %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "udp sport") {
			t.Fatalf("unexpected udp prerouting rule:\n%s", got)
		}
		if strings.Count(got, "queue num 220") != 3 {
			t.Fatalf("queue rule count = %d, want 3:\n%s", strings.Count(got, "queue num 220"), got)
		}
	})

	t.Run("no ports", func(t *testing.T) {
		got := nftRulesScript("", "")
		if strings.Contains(got, "queue num") {
			t.Fatalf("rules emitted without ports:\n%s", got)
		}
		if !strings.Contains(got, "chain post") || !strings.Contains(got, "chain pre") {
			t.Fatalf("chains missing:\n%s", got)
		}
	})
}

func TestNfqwsOptionsFor(t *testing.T) {
	root := fakeNfqwsAssets(t, t.TempDir())
	opts := nfqwsOptionsFor(root, contract.DefaultGameFilterSettings())
	if opts.BaseDir != root || opts.BinDir != filepath.Join(root, "bin") || opts.ListsDir != filepath.Join(root, "lists") {
		t.Fatalf("nfqwsOptionsFor() = %+v", opts)
	}
	if opts.GameFilterTCP != strategies.DefaultGameFilter || opts.GameFilterUDP != strategies.DefaultGameFilter {
		t.Fatalf("off game filter = (%q, %q), want port 12", opts.GameFilterTCP, opts.GameFilterUDP)
	}
	settings := contract.GameFilterSettings{Mode: contract.GameFilterTCPUDP, TCPRange: "20000-30000", UDPRange: "40000-40100"}
	opts = nfqwsOptionsFor(root, settings)
	if opts.GameFilterTCP != "20000-30000" || opts.GameFilterUDP != "40000-40100" {
		t.Fatalf("tcp-udp game filter = (%q, %q)", opts.GameFilterTCP, opts.GameFilterUDP)
	}
}
