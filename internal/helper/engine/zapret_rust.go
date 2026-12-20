package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const zapretRustRepoDir = "zapret-discord-youtube-linux"

// resolveZapretRust locates the zapret-rust binary and its cache inside the
// installed engine directory, and verifies the selected strategy file exists.
// It understands both <assets>/zapret-rust and <assets>/linux/zapret-rust.
func resolveZapretRust(assetsDir, strategyFile string) (binPath, cacheDir string, err error) {
	if assetsDir == "" {
		return "", "", errors.New("zapret-rust assets directory is not configured")
	}
	if strategyFile == "" || filepath.Base(strategyFile) != strategyFile {
		return "", "", fmt.Errorf("invalid strategy file %q", strategyFile)
	}
	for _, dir := range []string{assetsDir, filepath.Join(assetsDir, "linux")} {
		bin := filepath.Join(dir, "zapret-rust")
		cache := filepath.Join(dir, "cache")
		if !isRegularFile(bin) || !isDir(cache) {
			continue
		}
		if _, err := resolveZapretRustStrategy(cache, strategyFile); err != nil {
			return "", "", err
		}
		return bin, cache, nil
	}
	return "", "", fmt.Errorf("zapret-rust engine not found in %s", assetsDir)
}

func resolveZapretRustStrategy(cacheDir, strategyFile string) (string, error) {
	candidates := []string{
		filepath.Join(cacheDir, "custom-strategies", strategyFile),
		filepath.Join(cacheDir, zapretRustRepoDir, "custom-strategies", strategyFile),
		filepath.Join(cacheDir, zapretRustRepoDir, strategyFile),
	}
	for _, candidate := range candidates {
		if isRegularFile(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("strategy %q not found in zapret-rust cache %s", strategyFile, cacheDir)
}

func zapretRustArgs(cacheDir, strategyFile string) []string {
	return []string{
		"--cache-dir", cacheDir,
		"--run",
		"--strategy", strategyFile,
	}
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
