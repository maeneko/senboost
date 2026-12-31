package setup

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// Reporter writes JSONL setup progress to a file. A nil/disabled reporter is
// a no-op, which keeps `senboost-helper setup` usable from a shell. An
// optional persistent installer log in the target directory mirrors every
// progress line for after-the-fact diagnostics.
type Reporter struct {
	mu   sync.Mutex
	file *os.File
	path string

	log       *InstallerLog
	logWarned bool

	// eventLog, when set, mirrors the installer log lines into the persistent
	// helper log (logs/helper.log) so setup sessions are visible in one place.
	eventLog *slog.Logger
}

// SetLogger attaches the persistent logger that receives every mirrored step
// and free-form line (nil disables the mirror).
func (r *Reporter) SetLogger(l *slog.Logger) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.eventLog = l
	r.mu.Unlock()
}

// logEvent writes one already-formatted installer line to the persistent
// logger. Result/error lines are logged at ERROR, everything else at INFO.
func (r *Reporter) logEvent(message string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	l := r.eventLog
	r.mu.Unlock()
	if l == nil {
		return
	}
	msg := strings.TrimSpace(message)
	if msg == "" {
		return
	}
	if strings.HasPrefix(msg, "result: error") || strings.Contains(msg, " error:") || strings.Contains(msg, "failed") {
		l.Error(msg)
		return
	}
	l.Info(msg)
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

// EnableInstallerLog attaches the persistent installer log in targetDir (the
// target folder): a session header line is appended and every Report/Step/
// Finish call is mirrored there. create has the OpenInstallerLog meaning
// (setup creates the target dir, remove/service commands only log into an
// existing one).
//
// Logging is best-effort by design: when the log cannot be opened the error
// is returned for the caller to warn about and the reporter keeps working
// without a log. A missing target dir with create=false is not an error and
// returns nil.
func (r *Reporter) EnableInstallerLog(targetDir, command string, create bool) error {
	return r.EnableInstallerLogAt(targetDir, targetDir, command, create)
}

// EnableInstallerLogAt attaches the installer logs with a primary folder that
// can differ from the operation's target: primaryDir/installer.log receives
// the session lines (first install: the folder holding the setup file; update
// and service commands: the install target) and target is only recorded in
// the session header. An empty primaryDir means temp diagnostic log only
// (uninstall): no target log is opened and no directory is created.
func (r *Reporter) EnableInstallerLogAt(primaryDir, target, command string, create bool) error {
	if r == nil {
		return nil
	}
	log, err := OpenInstallerLog(primaryDir, create)
	if err != nil {
		return err
	}
	if log == nil {
		return nil
	}
	r.mu.Lock()
	old := r.log
	r.log = log
	r.logWarned = false
	r.mu.Unlock()
	_ = old.Close()

	log.Info("===== senboost-helper %s %s (%s/%s) target=%s =====",
		command, contract.HelperVersion, runtime.GOOS, runtime.GOARCH, target)
	return nil
}

// Report appends one progress line.
func (r *Reporter) Report(p contract.SetupProgress) {
	if r == nil {
		return
	}
	r.mu.Lock()
	file := r.file
	if file != nil {
		if data, err := json.Marshal(p); err == nil {
			_, _ = file.Write(append(data, '\n'))
			_ = file.Sync()
		}
	}
	r.mu.Unlock()
	r.mirror(formatProgressLine(p))
}

// Step reports an intermediate step.
func (r *Reporter) Step(step string, percent int, message string) {
	r.Report(contract.SetupProgress{Step: step, Percent: percent, Message: message})
}

// Finish reports the terminal line.
func (r *Reporter) Finish(err error) {
	r.finish(err, "установка завершена")
}

// FinishWith reports the terminal line with a task-specific success message
// (e.g. «служба удалена» for service-only operations).
func (r *Reporter) FinishWith(err error, success string) {
	r.finish(err, success)
}

func (r *Reporter) finish(err error, success string) {
	p := contract.SetupProgress{Step: "done", Percent: 100, Done: true}
	if err != nil {
		p.Error = err.Error()
		p.Message = "установка не завершена"
	} else {
		p.Message = success
	}
	r.Report(p)
	if err != nil {
		r.mirror("result: error: " + err.Error())
	} else {
		r.mirror("result: ok")
	}
}

// Logf appends a free-form line to the attached installer log and mirrors it
// into the persistent helper log (a no-op without a log). Failures are
// ignored: the log never drives control flow.
func (r *Reporter) Logf(format string, args ...any) {
	if r == nil {
		return
	}
	message := fmt.Sprintf(format, args...)
	r.mu.Lock()
	log := r.log
	r.mu.Unlock()
	log.Info("%s", message)
	r.logEvent(message)
}

// mirror appends one timestamped line to the attached installer log, warning
// on stderr at most once when writes fail, and forwards the line to the
// persistent helper log.
func (r *Reporter) mirror(message string) {
	if r == nil {
		return
	}
	r.logEvent(message)
	r.mu.Lock()
	log := r.log
	warned := r.logWarned
	r.mu.Unlock()
	if log == nil {
		return
	}
	if err := log.writeLine(time.Now().Format(time.RFC3339) + " " + message + "\n"); err != nil && !warned {
		r.mu.Lock()
		r.logWarned = true
		r.mu.Unlock()
		fmt.Fprintf(os.Stderr, "senboost-helper: installer log write failed: %v\n", err)
	}
}

// formatProgressLine renders one progress record as the human-readable line
// mirrored into installer.log, e.g.
//
//	step 5% prepare: проверка каталога установки
//	done 100%: установка завершена error: boom
func formatProgressLine(p contract.SetupProgress) string {
	var b strings.Builder
	if p.Done {
		fmt.Fprintf(&b, "done %d%%", p.Percent)
		if p.Step != "" && p.Step != "done" {
			b.WriteString(" " + p.Step)
		}
	} else {
		fmt.Fprintf(&b, "step %d%%", p.Percent)
		if p.Step != "" {
			b.WriteString(" " + p.Step)
		}
	}
	if p.Message != "" {
		b.WriteString(": " + p.Message)
	}
	if p.Error != "" {
		b.WriteString(" error: " + p.Error)
	}
	return b.String()
}

// Close closes the progress file and the attached installer log.
func (r *Reporter) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	file := r.file
	r.file = nil
	log := r.log
	r.log = nil
	r.mu.Unlock()

	var firstErr error
	if file != nil {
		firstErr = file.Close()
	}
	if log != nil {
		if err := log.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
