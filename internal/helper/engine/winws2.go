package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

// winws2Executable is the zapret2 engine shipped by Flowseal 2.0.0.
const winws2Executable = "winws2.exe"

// winws2Assets locates the engine inside the zapret2 asset root and returns
// the directory winws2.exe must run from plus the executable path.
func winws2Assets(dir string) (binDir, exe string, err error) {
	if dir == "" {
		return "", "", errors.New("zapret2 assets directory is not configured")
	}
	binDir = filepath.Join(dir, "bin")
	exe = filepath.Join(binDir, winws2Executable)
	info, statErr := os.Stat(exe)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return "", "", fmt.Errorf("%s is missing: install the zapret2 assets (resources/zapret2 or scripts/fetch-zapret2.mjs)", exe)
		}
		return "", "", fmt.Errorf("check %s: %w", exe, statErr)
	}
	if info.IsDir() {
		return "", "", fmt.Errorf("%s is a directory, not the winws2 executable", exe)
	}
	return binDir, exe, nil
}

// buildWinws2Args expands one catalog strategy into a winws2 argv. It is pure
// so it can be tested on any platform, including hosts that cannot run the
// Windows engine.
func buildWinws2Args(s strategies.Strategy, opts strategies.Options) ([]string, error) {
	if s.ID == "" {
		return nil, errors.New("strategy id is required")
	}
	args, err := strategies.Expand(s, opts)
	if err != nil {
		return nil, fmt.Errorf("expand strategy %s: %w", s.ID, err)
	}
	if len(args) == 0 {
		return nil, fmt.Errorf("strategy %s expanded to an empty command line", s.ID)
	}
	return args, nil
}

// winws2Options maps the asset root to the strategy expander options. Lists
// and Lua scripts live at the top level of the Flowseal release tree.
// %GameFilterTCP% and %GameFilterUDP% expand according to the Game Filter mode
// and port ranges; disabled protocols stay at the Flowseal port 12.
func winws2Options(dir, binDir string, gameFilter contract.GameFilterSettings) strategies.Options {
	tcp, udp := strategies.GameFilterRanges(string(gameFilter.Mode), gameFilter.TCPRange, gameFilter.UDPRange)
	return strategies.Options{
		BinDir:        binDir,
		ListsDir:      filepath.Join(dir, "lists"),
		LuaDir:        filepath.Join(dir, "lua"),
		GameFilterTCP: tcp,
		GameFilterUDP: udp,
		YoutubeWS:     true,
	}
}
