package logging

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

// LogPanic records a recovered panic value together with the current
// goroutine's stack at ERROR level. component, when non-empty, becomes the
// bracket tag of the record; nil logger falls back to slog.Default().
func LogPanic(component string, logger *slog.Logger, recovered any) {
	if logger == nil {
		logger = slog.Default()
	}
	if component != "" {
		logger = logger.With("component", component)
	}
	logger.Error(fmt.Sprintf("PANIC %v", recovered), "stack", string(debug.Stack()))
}

// Recover must be deferred directly: `defer logging.Recover("server", logger)`.
// It logs the panic and the stack trace and lets the goroutine exit instead of
// crashing the whole process. Use RecoverFatal on the main goroutine.
func Recover(component string, logger *slog.Logger) {
	if r := recover(); r != nil {
		LogPanic(component, logger, r)
	}
}

// RecoverFatal logs the panic like Recover and then re-panics, so the runtime
// still terminates the process (after the stack reached the log file). Use it
// on the main goroutine.
func RecoverFatal(component string, logger *slog.Logger) {
	if r := recover(); r != nil {
		LogPanic(component, logger, r)
		panic(r)
	}
}

// Go runs fn in a new goroutine and logs any panic in it (with the goroutine
// name and a stack trace) instead of crashing the process. name is recorded as
// the goroutine attribute and included in the PANIC message.
func Go(logger *slog.Logger, name string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				l := logger
				if l == nil {
					l = slog.Default()
				}
				msg := fmt.Sprintf("PANIC %v", r)
				if name != "" {
					msg = fmt.Sprintf("PANIC in %s: %v", name, r)
					l = l.With("goroutine", name)
				}
				l.Error(msg, "stack", string(debug.Stack()))
			}
		}()
		fn()
	}()
}
