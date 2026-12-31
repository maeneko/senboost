package services

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maeneko/senboost/internal/logging"
)

func TestReportClientErrorWritesUILog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(logging.EnvLevel, "info")
	logger, err := logging.Open(logging.Options{
		Dir:       dir,
		FileName:  "app",
		Component: "app",
		Warn:      io.Discard,
	})
	if err != nil {
		t.Fatalf("logging.Open() error: %v", err)
	}
	defer logger.Close()

	svc := NewAppService(Deps{Logger: logger.Logger})
	svc.ReportClientError("window.error", "Cannot read properties of null (reading 'filter')", "app.js:10:5\nat render")
	svc.ReportClientError("react.boundary", "", "")
	svc.ReportClientError("warn-noisy", "soft warning", "")

	if err := logger.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatalf("read app.log: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		`ERROR [ui] Cannot read properties of null (reading 'filter') source=window.error details="app.js:10:5\nat render"`,
		`ERROR [ui] unknown UI error source=react.boundary`,
		`WARN  [ui] soft warning source=warn-noisy`,
	} {
		if !strings.Contains(content, want) {
			t.Errorf("app.log missing %q:\n%s", want, content)
		}
	}
}
