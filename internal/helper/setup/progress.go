package setup

import (
	"encoding/json"
	"os"
	"sync"

	"github.com/maeneko/senboost/internal/contract"
)

// Reporter writes JSONL setup progress to a file. A nil/disabled reporter is
// a no-op, which keeps `senboost-helper setup` usable from a shell.
type Reporter struct {
	mu   sync.Mutex
	file *os.File
	path string
}

// NewReporter opens (or creates) the progress file. An empty path returns a
// disabled reporter.
func NewReporter(path string) (*Reporter, error) {
	if path == "" {
		return &Reporter{}, nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	return &Reporter{file: f, path: path}, nil
}

// Report appends one progress line.
func (r *Reporter) Report(p contract.SetupProgress) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return
	}
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	_, _ = r.file.Write(append(data, '\n'))
	_ = r.file.Sync()
}

// Step reports an intermediate step.
func (r *Reporter) Step(step string, percent int, message string) {
	r.Report(contract.SetupProgress{Step: step, Percent: percent, Message: message})
}

// Finish reports the terminal line.
func (r *Reporter) Finish(err error) {
	p := contract.SetupProgress{Step: "done", Percent: 100, Done: true}
	if err != nil {
		p.Error = err.Error()
		p.Message = "установка не завершена"
	} else {
		p.Message = "установка завершена"
	}
	r.Report(p)
}

// Close closes the underlying file.
func (r *Reporter) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}
