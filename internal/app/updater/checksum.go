package updater

import (
	"bufio"
	"bytes"
	"strings"
)

// parseChecksums reads SHA256SUMS-style lines: "<hash>  <name>",
// "<hash> *<name>" and "<hash>  <path/name>". Every entry is keyed by its
// lowercased basename, so both Windows paths and paths from the build tree
// match the release asset name (and matching is case-insensitive everywhere).
func parseChecksums(data []byte) map[string]string {
	out := make(map[string]string)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(strings.ReplaceAll(scanner.Text(), "\r", ""))
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		if len(hash) != 64 || !isHex(hash) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = baseName(name)
		if name == "" {
			continue
		}
		out[strings.ToLower(name)] = hash
	}
	return out
}

// lookupChecksum returns the hash recorded for name, comparing basenames
// case-insensitively.
func lookupChecksum(checksums map[string]string, name string) string {
	return checksums[strings.ToLower(baseName(name))]
}

func baseName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return name
}

func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
