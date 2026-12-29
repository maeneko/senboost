package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// logFn writes one detail line into the installer log. It is best-effort and
// never fails: a broken log must not break the operation being logged.
type logFn func(format string, args ...any)

// noLogf discards detail lines (used when no reporter/log is attached).
func noLogf(string, ...any) {}

// reporterLog returns a detail logger bound to rep's installer log. A nil
// reporter (or a reporter without an attached log) makes every call a no-op.
func reporterLog(rep *Reporter) logFn {
	return func(format string, args ...any) { rep.Logf(format, args...) }
}

// hostSummary describes the process and machine facts useful when diagnosing
// an install from the log.
func hostSummary() string {
	return fmt.Sprintf("host: os=%s arch=%s version=%s pid=%d elevated=%v",
		runtime.GOOS, runtime.GOARCH, contract.HelperVersion, os.Getpid(), isElevated())
}

// elapsedSince renders the duration since start for the closing line.
func elapsedSince(start time.Time) string {
	return time.Since(start).Round(time.Millisecond).String()
}

// orNone renders an optional path for the log.
func orNone(path string) string {
	if path == "" {
		return "none"
	}
	return path
}

// dirExists reports whether path is an existing directory.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// fileDigest returns the lower-case sha256 hex digest and size of path.
func fileDigest(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

// logFileDigest logs "<label> sha256=<hex> size=<n> path=<path>" or why the
// digest could not be computed. Bounded: only the two binaries are hashed.
func logFileDigest(log logFn, label, path string) {
	digest, size, err := fileDigest(path)
	if err != nil {
		log("%s digest: unavailable (%v) path=%s", label, err, path)
		return
	}
	log("%s sha256=%s size=%d path=%s", label, digest, size, path)
}

// joinLimited renders up to max items of list for a bounded log line.
func joinLimited(list []string, max int) string {
	if len(list) <= max {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s, ... (+%d more)", strings.Join(list[:max], ", "), len(list)-max)
}

// manifestSummary renders the previously installed manifest (or why there is
// none) for the installer log.
func manifestSummary(manifest Manifest, err error) string {
	return manifestSummaryLabel("existing manifest", manifest, err)
}

// manifestSummaryLabel is manifestSummary with a custom label prefix.
func manifestSummaryLabel(label string, manifest Manifest, err error) string {
	if err != nil {
		if os.IsNotExist(err) {
			return label + ": none"
		}
		return fmt.Sprintf("%s: unreadable (%v)", label, err)
	}
	return fmt.Sprintf("%s: version=%s installedAt=%s platform=%s serviceLive=%v shortcuts=%v",
		label, manifest.Version, manifest.InstalledAt.Format(time.RFC3339), manifest.Platform, manifest.ServiceLive, manifest.Shortcuts)
}
