package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

// nfqws firewall constants, ported from Sergeydigl3/zapret-discord-youtube-linux
// (src/firewall-backends/00-nftables.sh): the nftables table and chains, the
// NFQUEUE number and the packet mark nfqws uses to skip already-processed
// packets.
const (
	nfqwsQueueNum    = "220"
	nfqwsFWMark      = "0x40000000"
	nfqwsNFTTable    = "zapretunix"
	nfqwsNFTComment  = "Added by zapret script"
	nfqwsExecutable  = "nfqws"
	nfqwsBackendName = "nfqws"
)

// nfqwsOptions are the machine-specific values substituted into a Linux
// catalog strategy. The flow mirrors the Flowseal batch variables: %BIN%,
// %LISTS%, %GameFilterTCP% and %GameFilterUDP%. Empty game filter values mean
// disabled (the Flowseal port 12).
type nfqwsOptions struct {
	// BaseDir is the directory nfqws runs from (the asset root holding nfqws,
	// bin/ and lists/).
	BaseDir string
	// BinDir is the bin/ directory with fake payloads (%BIN%).
	BinDir string
	// ListsDir is the lists/ directory with hostlists and ipsets (%LISTS%).
	ListsDir string
	// GameFilterTCP/GameFilterUDP replace %GameFilterTCP%/%GameFilterUDP%.
	GameFilterTCP string
	GameFilterUDP string
}

// nfqwsOptionsFor maps the asset root and Game Filter settings to the strategy
// substitution options, exactly like the Windows winws2Options: %GameFilterTCP%
// and %GameFilterUDP% expand according to the Game Filter mode and port ranges,
// disabled protocols stay at the Flowseal port 12.
func nfqwsOptionsFor(baseDir string, gameFilter contract.GameFilterSettings) nfqwsOptions {
	tcp, udp := strategies.GameFilterRanges(string(gameFilter.Mode), gameFilter.TCPRange, gameFilter.UDPRange)
	return nfqwsOptions{
		BaseDir:       baseDir,
		BinDir:        filepath.Join(baseDir, "bin"),
		ListsDir:      filepath.Join(baseDir, "lists"),
		GameFilterTCP: tcp,
		GameFilterUDP: udp,
	}
}

// resolveNfqws locates the Linux engine payload inside the asset root: a
// regular nfqws executable plus the bin/ (fake payloads) and lists/
// directories next to it. It understands both <assets>/nfqws and
// <assets>/linux/nfqws.
func resolveNfqws(assetsDir string) (baseDir, binPath string, err error) {
	if assetsDir == "" {
		return "", "", errors.New("nfqws assets directory is not configured")
	}
	for _, dir := range []string{assetsDir, filepath.Join(assetsDir, "linux")} {
		bin := filepath.Join(dir, nfqwsExecutable)
		if !isRegularFile(bin) || !isDir(filepath.Join(dir, "bin")) || !isDir(filepath.Join(dir, "lists")) {
			continue
		}
		return dir, bin, nil
	}
	return "", "", fmt.Errorf("nfqws engine not found in %s (need nfqws, bin/ and lists/)", assetsDir)
}

// buildNfqwsArgs turns one Linux catalog strategy into the nfqws argv and the
// firewall port lists. The Flowseal → zapret-linux translation is:
//
//   - %BIN%/ %LISTS%/ %GameFilterTCP%/ %GameFilterUDP% (and %GameFilter%) are
//     expanded with absolute directories (trailing separator included);
//   - cmd.exe quotes are stripped from every token;
//   - the single --wf-tcp=... and --wf-udp=... tokens become the nftables
//     port lists (tcpPorts/udpPorts) and are removed from argv;
//   - --qnum=220 and --dpi-desync-fwmark=0x40000000 are prepended so nfqws
//     listens on the same NFQUEUE number and marks packets with the mark the
//     nftables rules check.
func buildNfqwsArgs(s strategies.Strategy, opts nfqwsOptions) (args []string, tcpPorts, udpPorts string, err error) {
	if s.ID == "" {
		return nil, "", "", errors.New("strategy id is required")
	}
	if len(s.Args) == 0 {
		return nil, "", "", fmt.Errorf("strategy %s has no arguments", s.ID)
	}
	binDir, err := nfqwsDir("bin", opts.BinDir)
	if err != nil {
		return nil, "", "", err
	}
	listsDir, err := nfqwsDir("lists", opts.ListsDir)
	if err != nil {
		return nil, "", "", err
	}
	gameTCP := opts.GameFilterTCP
	if gameTCP == "" {
		gameTCP = strategies.DefaultGameFilter
	}
	gameUDP := opts.GameFilterUDP
	if gameUDP == "" {
		gameUDP = strategies.DefaultGameFilter
	}

	rest := make([]string, 0, len(s.Args))
	tcpSeen, udpSeen := 0, 0
	for _, raw := range s.Args {
		expanded := raw
		expanded = strings.ReplaceAll(expanded, strategies.PlaceholderBin, binDir)
		expanded = strings.ReplaceAll(expanded, strategies.PlaceholderLists, listsDir)
		expanded = strings.ReplaceAll(expanded, strategies.PlaceholderGameFilterTCP, gameTCP)
		expanded = strings.ReplaceAll(expanded, strategies.PlaceholderGameFilterUDP, gameUDP)
		// %GameFilter% is not in the 1.9.9a catalog but appears in older
		// Flowseal bats; it carries the TCP range.
		expanded = strings.ReplaceAll(expanded, "%GameFilter%", gameTCP)
		// cmd.exe quotes group arguments in the .bat files; they are not part
		// of argv for nfqws.
		expanded = strings.ReplaceAll(expanded, `"`, "")
		if strings.Contains(expanded, "%") {
			return nil, "", "", fmt.Errorf("strategy %s: unresolved placeholder in %q", s.ID, expanded)
		}
		if expanded == "" {
			continue
		}
		switch {
		case strings.HasPrefix(expanded, "--wf-tcp="):
			tcpSeen++
			tcpPorts = strings.TrimPrefix(expanded, "--wf-tcp=")
		case strings.HasPrefix(expanded, "--wf-udp="):
			udpSeen++
			udpPorts = strings.TrimPrefix(expanded, "--wf-udp=")
		default:
			rest = append(rest, expanded)
		}
	}
	if tcpSeen != 1 {
		return nil, "", "", fmt.Errorf("strategy %s: want exactly one --wf-tcp=..., got %d", s.ID, tcpSeen)
	}
	if udpSeen != 1 {
		return nil, "", "", fmt.Errorf("strategy %s: want exactly one --wf-udp=..., got %d", s.ID, udpSeen)
	}
	if strings.TrimSpace(tcpPorts) == "" {
		return nil, "", "", fmt.Errorf("strategy %s: --wf-tcp= list is empty", s.ID)
	}
	if strings.TrimSpace(udpPorts) == "" {
		return nil, "", "", fmt.Errorf("strategy %s: --wf-udp= list is empty", s.ID)
	}

	args = make([]string, 0, len(rest)+2)
	args = append(args, "--qnum="+nfqwsQueueNum, "--dpi-desync-fwmark="+nfqwsFWMark)
	args = append(args, rest...)
	return args, tcpPorts, udpPorts, nil
}

// nftRulesScript renders the nftables rules fed to `nft -f -`. It mirrors
// src/firewall-backends/00-nftables.sh of zapret-discord-youtube-linux with no
// interface filter (all interfaces): postrouting queues outgoing first packets
// on the strategy ports, prerouting queues the matching replies so nfqws sees
// both directions. Packets that already carry the nfqws mark are skipped.
func nftRulesScript(tcpPorts, udpPorts string) string {
	var b strings.Builder
	b.WriteString("table inet " + nfqwsNFTTable + " {\n")
	b.WriteString("\tchain post {\n")
	b.WriteString("\t\ttype filter hook postrouting priority mangle; policy accept;\n")
	if tcpPorts != "" {
		b.WriteString("\t\tmeta mark and " + nfqwsFWMark + " == 0 tcp dport {" + tcpPorts + "} ct original packets 1-6 queue num " + nfqwsQueueNum + " bypass comment \"" + nfqwsNFTComment + "\"\n")
	}
	if udpPorts != "" {
		b.WriteString("\t\tmeta mark and " + nfqwsFWMark + " == 0 udp dport {" + udpPorts + "} ct original packets 1-6 queue num " + nfqwsQueueNum + " bypass comment \"" + nfqwsNFTComment + "\"\n")
	}
	b.WriteString("\t}\n")
	b.WriteString("\tchain pre {\n")
	b.WriteString("\t\ttype filter hook prerouting priority filter; policy accept;\n")
	if tcpPorts != "" {
		b.WriteString("\t\ttcp sport {" + tcpPorts + "} ct reply packets 1-3 queue num " + nfqwsQueueNum + " bypass comment \"" + nfqwsNFTComment + "\"\n")
	}
	b.WriteString("\t}\n")
	b.WriteString("}\n")
	return b.String()
}

// nfqwsDir makes dir absolute and appends the path separator so that
// %LISTS%name.txt / %BIN%file.bin concatenation works without special cases.
func nfqwsDir(name, dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("%s directory is required", name)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve %s directory: %w", name, err)
	}
	if !strings.HasSuffix(abs, string(os.PathSeparator)) {
		abs += string(os.PathSeparator)
	}
	return abs, nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func trimLogLine(line string) string {
	return strings.TrimSpace(strings.TrimRight(line, "\r\n"))
}
