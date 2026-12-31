// Package logging provides the shared file logger used by the SenBoost GUI and
// helper: a rotating, best-effort log file plus an slog.Handler that writes one
// human-readable, parseable line per record. It depends only on the standard
// library so both the Wails app and the privileged helper can import it.
//
// Line format (local time with milliseconds):
//
//	2026-12-30 23:10:05.123 INFO  [app] message key=value ...
//
// The bracket tag is the record's "component" attribute (or the default from
// Options). Values containing spaces or quotes are rendered as Go-quoted
// strings; newlines inside messages and values are escaped as \n so every
// record stays on one line.
package logging

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
)

const (
	// EnvLevel overrides the log level: debug, info, warn or error.
	EnvLevel = "SENBOOST_LOG_LEVEL"
	// DefaultMaxBytes is the default rotation threshold of one log file.
	DefaultMaxBytes int64 = 2 * 1024 * 1024
	// DefaultMaxFiles is the default number of retained files: the active
	// .log plus .log.1 and .log.2.
	DefaultMaxFiles = 3
	// DefaultFileName is used when Options.FileName is empty.
	DefaultFileName = "app"
	// DefaultComponent is used when neither Options.Component nor a
	// "component" attribute names one.
	DefaultComponent = "app"
	// TimeLayout is the timestamp prefix of every line.
	TimeLayout = "2006-01-02 15:04:05.000"
)

// Options configures Open.
type Options struct {
	// Dir is the directory holding the log file (<Dir>/<FileName>.log).
	Dir string
	// FileName is the base name without ".log"; empty means "app".
	FileName string
	// Component is the default bracket tag of records; empty means "app".
	Component string
	// Level is the minimum level when SENBOOST_LOG_LEVEL is not set:
	// debug, info (default), warn or error.
	Level string
	// MaxBytes is the rotation threshold; zero means DefaultMaxBytes.
	MaxBytes int64
	// MaxFiles is the number of retained files including the active one;
	// zero means DefaultMaxFiles (3: .log, .log.1, .log.2).
	MaxFiles int
	// Mirror optionally receives a copy of every line (for example stderr in
	// console/terminal mode, where systemd also reads it into the journal).
	Mirror io.Writer
	// Warn receives the one-time warning when the log file cannot be opened or
	// written; nil means os.Stderr.
	Warn io.Writer
}

// Logger is a file logger with an embedded *slog.Logger. Writing a record is
// always best-effort: failures are warned about once and never returned to the
// caller.
type Logger struct {
	*slog.Logger
	sink *sink
	path string
}

// Open creates the rotating log file <Dir>/<FileName>.log and returns a logger
// writing to it (and to Options.Mirror when set). The returned logger is never
// nil: when the file cannot be opened the error is returned, a warning is
// written once to Options.Warn, and the logger keeps working with the mirror
// (or silently when there is none).
func Open(opts Options) (*Logger, error) {
	if opts.FileName == "" {
		opts.FileName = DefaultFileName
	}
	if opts.Component == "" {
		opts.Component = DefaultComponent
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = DefaultMaxFiles
	}
	if opts.Warn == nil {
		opts.Warn = os.Stderr
	}
	s := &sink{
		dir:      opts.Dir,
		fileName: opts.FileName + ".log",
		maxBytes: opts.MaxBytes,
		maxFiles: opts.MaxFiles,
		warn:     opts.Warn,
	}
	if opts.Mirror != nil {
		s.mirrors = append(s.mirrors, opts.Mirror)
	}
	openErr := s.open()
	path := ""
	if opts.Dir != "" {
		path = filepath.Join(opts.Dir, s.fileName)
	}
	h := &handler{sink: s, level: resolveLevel(opts.Level), tag: opts.Component}
	return &Logger{Logger: slog.New(h), sink: s, path: path}, openErr
}

// Close closes the underlying file. It is safe to call on a nil logger and to
// call more than once.
func (l *Logger) Close() error {
	if l == nil || l.sink == nil {
		return nil
	}
	l.sink.mu.Lock()
	defer l.sink.mu.Unlock()
	if l.sink.file == nil {
		return nil
	}
	err := l.sink.file.Close()
	l.sink.file = nil
	return err
}

// Path returns the full path of the active log file ("" when Dir was empty).
func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Component returns an *slog.Logger whose records are tagged [tag] in the log
// file instead of the logger's default component.
func (l *Logger) Component(tag string) *slog.Logger {
	if l == nil || l.Logger == nil {
		return Discard()
	}
	return l.Logger.With("component", tag)
}

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.Level(100)}))

// Discard returns a logger that drops every record. Packages use it as their
// default until a real logger is injected, which keeps unit tests quiet.
func Discard() *slog.Logger {
	return discardLogger
}

// OrDiscard returns l when set, otherwise a logger that drops every record.
func OrDiscard(l *slog.Logger) *slog.Logger {
	if l == nil {
		return discardLogger
	}
	return l
}

// ParseLevel maps debug/info/warn/error (case-insensitive, "warning" accepted)
// to an slog level. Unknown or empty values map to info.
func ParseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// resolveLevel applies SENBOOST_LOG_LEVEL over Options.Level over the info
// default.
func resolveLevel(option string) slog.Level {
	if env := strings.TrimSpace(os.Getenv(EnvLevel)); env != "" {
		return ParseLevel(env)
	}
	if strings.TrimSpace(option) != "" {
		return ParseLevel(option)
	}
	return slog.LevelInfo
}

// InstallStdLog redirects the standard library log package into l, so existing
// log.Printf / log.Fatal calls land in the log file too. Standard log prefixes
// and flags are cleared because every record already carries a timestamp.
func InstallStdLog(l *slog.Logger) {
	if l == nil {
		return
	}
	log.SetFlags(0)
	log.SetPrefix("")
	log.SetOutput(&stdLogWriter{logger: l})
}

type stdLogWriter struct {
	logger *slog.Logger
}

func (w *stdLogWriter) Write(p []byte) (int, error) {
	text := strings.TrimRight(string(p), "\r\n")
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			w.logger.Info(line)
		}
	}
	return len(p), nil
}

// SessionHeader logs one "session header" INFO record identifying the process:
// version, platform/arch, pid, mode and the state directory, plus extra
// key/value attributes supplied by the caller (for example args, setup mode or
// the log file path).
func SessionHeader(l *slog.Logger, version, mode string, attrs ...any) {
	if l == nil {
		l = slog.Default()
	}
	args := []any{
		"version", version,
		"platform", runtime.GOOS + "/" + runtime.GOARCH,
		"pid", os.Getpid(),
		"mode", mode,
		"stateDir", appdir.StateDir(),
	}
	args = append(args, attrs...)
	l.Info("session header", args...)
}

// handler is the slog.Handler writing formatted records to a sink.
type handler struct {
	sink   *sink
	level  slog.Level
	tag    string
	attrs  []slog.Attr
	groups []string
}

func (h *handler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *handler) Handle(_ context.Context, r slog.Record) error {
	t := r.Time
	if t.IsZero() {
		t = time.Now()
	}
	tag := h.tag
	attrs := make([]formattedAttr, 0, len(h.attrs)+r.NumAttrs())

	prefix := ""
	for _, g := range h.groups {
		prefix = joinKey(prefix, g)
	}
	var add func(keyPrefix string, a slog.Attr)
	add = func(keyPrefix string, a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			return
		}
		key := a.Key
		if keyPrefix != "" {
			key = joinKey(keyPrefix, key)
		}
		if a.Value.Kind() == slog.KindGroup {
			for _, ga := range a.Value.Group() {
				add(key, ga)
			}
			return
		}
		if key == "component" && a.Value.Kind() == slog.KindString {
			tag = a.Value.String()
			return
		}
		attrs = append(attrs, formattedAttr{k: key, v: formatValue(a.Value)})
	}
	for _, a := range h.attrs {
		add(prefix, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		add(prefix, a)
		return true
	})
	if tag == "" {
		tag = DefaultComponent
	}

	var b strings.Builder
	b.Grow(128 + len(r.Message))
	b.WriteString(t.Local().Format(TimeLayout))
	b.WriteByte(' ')
	b.WriteString(levelPad(r.Level))
	b.WriteString(" [")
	b.WriteString(tag)
	b.WriteString("] ")
	b.WriteString(singleLine(r.Message))
	for _, a := range attrs {
		b.WriteByte(' ')
		b.WriteString(a.k)
		b.WriteByte('=')
		b.WriteString(a.v)
	}
	b.WriteByte('\n')
	_, _ = h.sink.Write([]byte(b.String()))
	return nil
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	cp := *h
	cp.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &cp
}

func (h *handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	cp := *h
	cp.groups = append(append([]string(nil), h.groups...), name)
	return &cp
}

type formattedAttr struct {
	k, v string
}

func joinKey(prefix, key string) string {
	if prefix == "" {
		return key
	}
	if key == "" {
		return prefix
	}
	return prefix + "." + key
}

// levelPad renders the level in five columns: DEBUG, INFO , WARN , ERROR. With
// the separating space before the bracket, INFO yields "INFO  [tag]".
func levelPad(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "DEBUG"
	case level < slog.LevelWarn:
		return "INFO "
	case level < slog.LevelError:
		return "WARN "
	default:
		return "ERROR"
	}
}

func formatValue(v slog.Value) string {
	v = v.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return quoteIfNeeded(v.String())
	case slog.KindBool:
		return strconv.FormatBool(v.Bool())
	case slog.KindInt64:
		return strconv.FormatInt(v.Int64(), 10)
	case slog.KindUint64:
		return strconv.FormatUint(v.Uint64(), 10)
	case slog.KindFloat64:
		return strconv.FormatFloat(v.Float64(), 'g', -1, 64)
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().Format(time.RFC3339Nano)
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			return quoteIfNeeded(err.Error())
		}
		return quoteIfNeeded(fmt.Sprint(v.Any()))
	default:
		return quoteIfNeeded(v.String())
	}
}

// quoteIfNeeded leaves plain tokens unquoted and Go-quotes everything that
// would be ambiguous in the key=value stream (empty strings, whitespace,
// quotes, '=', backslashes or control characters).
func quoteIfNeeded(s string) string {
	if s == "" {
		return `""`
	}
	for _, r := range s {
		if r <= ' ' || r == '"' || r == '=' || r == '\\' || r == 0x7f {
			return strconv.Quote(s)
		}
	}
	return s
}

// singleLine escapes newlines so one record is always exactly one line.
func singleLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r\n", `\n`, "\n", `\n`, "\r", `\r`).Replace(s)
}

// sink is the mutex-serialized rotating file writer shared by the handler and
// std log bridge.
type sink struct {
	mu       sync.Mutex
	dir      string
	fileName string
	path     string
	maxBytes int64
	maxFiles int
	file     *os.File
	size     int64
	mirrors  []io.Writer
	warn     io.Writer
	warned   bool
}

func (s *sink) open() error {
	if s.dir == "" {
		err := errors.New("log directory is empty")
		s.warnOnce("open", err)
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		s.warnOnce("open", err)
		return err
	}
	full := filepath.Join(s.dir, s.fileName)
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.warnOnce("open", err)
		return err
	}
	s.mu.Lock()
	s.file = f
	s.path = full
	if info, statErr := f.Stat(); statErr == nil {
		s.size = info.Size()
	}
	s.mu.Unlock()
	return nil
}

func (s *sink) warnOnce(op string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warnOnceLocked(op, err)
}

func (s *sink) warnOnceLocked(op string, err error) {
	if s.warned || s.warn == nil {
		return
	}
	s.warned = true
	fmt.Fprintf(s.warn, "senboost: log %s: %v\n", op, err)
}

// Write appends one record and mirrors it. It never returns an error so a
// broken log disk can never break the caller.
func (s *sink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != nil {
		if s.maxBytes > 0 && s.size > 0 && s.size+int64(len(p)) > s.maxBytes {
			s.rotateLocked()
		}
		if s.file != nil {
			if n, err := s.file.Write(p); err != nil {
				s.warnOnceLocked("write", err)
			} else {
				s.size += int64(n)
			}
		}
	}
	for _, m := range s.mirrors {
		if m != nil {
			_, _ = m.Write(p)
		}
	}
	return len(p), nil
}

// rotateLocked closes the active file and shifts the backups:
// .log -> .log.1 -> .log.2, dropping the oldest when maxFiles is reached.
func (s *sink) rotateLocked() {
	if s.file != nil {
		_ = s.file.Sync()
		_ = s.file.Close()
		s.file = nil
	}
	full := filepath.Join(s.dir, s.fileName)
	if s.maxFiles <= 1 {
		_ = os.Remove(full)
	} else {
		_ = os.Remove(fmt.Sprintf("%s.%d", full, s.maxFiles-1))
		for i := s.maxFiles - 2; i >= 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", full, i), fmt.Sprintf("%s.%d", full, i+1))
		}
		_ = os.Rename(full, full+".1")
	}
	f, err := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		s.warnOnceLocked("rotate", err)
		s.size = 0
		return
	}
	s.file = f
	s.size = 0
}
