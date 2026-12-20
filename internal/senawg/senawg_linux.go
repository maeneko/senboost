//go:build linux

package senawg

import (
	"os"
	"path/filepath"
	"strconv"
)

func scan() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		dir := filepath.Join("/proc", entry.Name())
		if data, err := os.ReadFile(filepath.Join(dir, "comm")); err == nil && isProcessName(string(data)) {
			return true
		}
		if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil && isProcessName(exe) {
			return true
		}
	}
	return false
}
