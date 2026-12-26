package strategies

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Placeholders used in the catalog. They mirror the Flowseal batch variables.
const (
	PlaceholderLists = "%LISTS%"
	PlaceholderLua   = "%LUA%"
	PlaceholderBin   = "%BIN%"

	PlaceholderGameFilterTCP = "%GameFilterTCP%"
	PlaceholderGameFilterUDP = "%GameFilterUDP%"

	PlaceholderYoutubeWSOptions = "%YoutubeWSOptions%"
	PlaceholderYoutubeWSProfile = "%YoutubeWSProfile%"
)

// DefaultGameFilter is what Flowseal substitutes when the game filter is off:
// both ranges point at the unused port 12, so no game traffic is captured.
const DefaultGameFilter = "12"

// DefaultGameFilterPorts is the default range Flowseal captures when a game
// filter protocol is enabled without a custom port list.
const DefaultGameFilterPorts = "1024-65535"

// GameFilterRanges maps a Game Filter mode ("off", "tcp-udp", "tcp", "udp")
// and the configured port lists to the %GameFilterTCP% / %GameFilterUDP%
// placeholder values. Protocols not selected by the mode use DefaultGameFilter
// so no traffic is captured for them.
func GameFilterRanges(mode, tcpRange, udpRange string) (tcp, udp string) {
	tcpRange = strings.TrimSpace(tcpRange)
	if tcpRange == "" {
		tcpRange = DefaultGameFilterPorts
	}
	udpRange = strings.TrimSpace(udpRange)
	if udpRange == "" {
		udpRange = DefaultGameFilterPorts
	}
	switch mode {
	case "tcp-udp":
		return tcpRange, udpRange
	case "tcp":
		return tcpRange, DefaultGameFilter
	case "udp":
		return DefaultGameFilter, udpRange
	default:
		return DefaultGameFilter, DefaultGameFilter
	}
}

// Options are the machine-specific values substituted into a strategy.
type Options struct {
	// BinDir holds winws2.exe and the .bin fake payloads. It is currently only
	// referenced by %BIN%, which the 2.0.0 catalog no longer uses, but keeping
	// it makes the expander tolerant of upstream edits.
	BinDir string
	// ListsDir holds list-general.txt, list-google.txt and the ipsets.
	ListsDir string
	// LuaDir holds the zapret2 Lua helpers (blobs.lua, zapret-lib.lua, ...).
	LuaDir string

	// GameFilterTCP/GameFilterUDP replace %GameFilterTCP%/%GameFilterUDP%.
	// Empty means the game filter is disabled. Callers enabling it pass the
	// port range, normally "1024-65535".
	GameFilterTCP string
	GameFilterUDP string

	// YoutubeWS enables the ws-disorder Googlevideo WS profile and its
	// client-hello options. It is the Flowseal default and is intended to be
	// passed as true.
	YoutubeWS bool
}

// googlevideoWSProfile is the GooglevideoWS service.bat profile for the default
// `ws-disorder` mode: base profile followed by the mode's ClientHello actions.
var googlevideoWSProfile = []string{
	"--name=GooglevideoWS",
	"--filter-tcp=443",
	"--hostlist-domains=googlevideo.com",
	"--payload=all",
	"--in-range=-s1",
	"--lua-desync=wssize_first_retry",
	"--lua-desync=wssize_compensate",
	"--in-range=x",
	"--lua-desync=wssize:wsize=1:scale=1",
	"--payload=tls_client_hello",
	"--lua-desync=multidisorder:pos=1,midsld-1:ip_id=zero",
	"--new",
}

// Expand substitutes every placeholder in s.Args for the values in o and
// returns a ready-to-exec argv for winws2.exe. The profile placeholder is
// replaced by the GooglevideoWS block at the first `--name=` argument; when
// YoutubeWS is disabled both the block and its options are dropped.
//
// It returns an error when a required directory is missing or a placeholder is
// left unresolved, so callers never launch a half-expanded command line.
func Expand(s Strategy, o Options) ([]string, error) {
	if len(s.Args) == 0 {
		return nil, fmt.Errorf("strategy %q has no arguments", s.ID)
	}

	binDir, err := normalizeDir("bin", o.BinDir)
	if err != nil {
		return nil, err
	}
	listsDir, err := normalizeDir("lists", o.ListsDir)
	if err != nil {
		return nil, err
	}
	luaDir, err := normalizeDir("lua", o.LuaDir)
	if err != nil {
		return nil, err
	}

	gameTCP := o.GameFilterTCP
	if gameTCP == "" {
		gameTCP = DefaultGameFilter
	}
	gameUDP := o.GameFilterUDP
	if gameUDP == "" {
		gameUDP = DefaultGameFilter
	}

	wsOptions := youtubeWSOptions(luaDir)

	out := make([]string, 0, len(s.Args)+len(googlevideoWSProfile)+len(wsOptions))
	profileInserted := !o.YoutubeWS

	for _, arg := range s.Args {
		// The profile is inserted at the first named profile, not blindly at
		// the placeholder position: that keeps it correct if upstream moves
		// the placeholder.
		if arg == PlaceholderYoutubeWSProfile {
			continue
		}
		if !profileInserted && strings.HasPrefix(arg, "--name=") {
			out = append(out, googlevideoWSProfile...)
			profileInserted = true
		}

		if arg == PlaceholderYoutubeWSOptions {
			if o.YoutubeWS {
				out = append(out, wsOptions...)
			}
			continue
		}

		expanded := arg
		expanded = strings.ReplaceAll(expanded, PlaceholderLists, listsDir)
		expanded = strings.ReplaceAll(expanded, PlaceholderLua, luaDir)
		expanded = strings.ReplaceAll(expanded, PlaceholderBin, binDir)
		expanded = strings.ReplaceAll(expanded, PlaceholderGameFilterTCP, gameTCP)
		expanded = strings.ReplaceAll(expanded, PlaceholderGameFilterUDP, gameUDP)
		// Quotes in the Flowseal catalog are cmd.exe grouping for the .bat
		// files, not part of argv. Go's Windows exec quotes whole arguments
		// that contain spaces; carrying literal quotes makes winws2 read the
		// backslash-escaped quote as part of a path ("bad file").
		expanded = strings.ReplaceAll(expanded, `"`, "")
		if strings.Contains(expanded, "%") {
			return nil, fmt.Errorf("strategy %s: unresolved placeholder in %q", s.ID, expanded)
		}
		out = append(out, expanded)
	}

	// No named profile at all: keep the WS block rather than silently
	// dropping it.
	if !profileInserted {
		out = append(out, googlevideoWSProfile...)
	}

	return out, nil
}

// youtubeWSOptions mirrors service.bat's YoutubeWSOptions: the wssize helpers
// live next to the Lua desync scripts, with absolute paths.
func youtubeWSOptions(luaDir string) []string {
	return []string{
		"--wf-tcp-empty=1",
		"--ipcache-hostname=1",
		`--lua-init=@` + luaDir + `wssize-compensate.lua`,
		`--lua-init=@` + luaDir + `wssize-retry.lua`,
	}
}

// normalizeDir makes dir absolute and appends the platform separator so that
// `%LISTS%name.txt` concatenation works without special cases.
func normalizeDir(name, dir string) (string, error) {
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
