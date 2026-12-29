package engine

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

const (
	winws2LogLimit    = 200
	winws2StopTimeout = 5 * time.Second
)

// Winws2 runs the zapret2 engine (winws2.exe) as a child of the helper.
//
// winws2 needs WinDivert and cygwin1.dll from its own directory, so the process
// runs with cmd.Dir set to <assets>/bin. A job object owns the process tree:
// terminating the job (or the helper handing over its handle on exit) also
// kills any grandchildren winws2 spawned.
type Winws2 struct {
	mu       sync.Mutex
	observer Observer
	status   Status
	logs     []string
	lastLog  string

	assetsDir  string
	gameFilter contract.GameFilterSettings

	proc     *winws2Process
	job      windows.Handle
	done     chan struct{}
	stopping bool
}

// NewWinws2 creates a winws2 engine in the off state.
func NewWinws2(cfg Config) *Winws2 {
	w := &Winws2{
		status:     Status{State: StateOff, Backend: "winws2"},
		assetsDir:  cfg.AssetsDir,
		gameFilter: contract.DefaultGameFilterSettings(),
	}
	if cfg.Observer != nil {
		w.observer = cfg.Observer
	}
	return w
}

func (w *Winws2) SetObserver(o Observer) {
	w.mu.Lock()
	w.observer = o
	w.mu.Unlock()
}

func (w *Winws2) Status() Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

func (w *Winws2) Logs() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, len(w.logs))
	copy(out, w.logs)
	return out
}

// Start validates the strategy and assets, replaces a running winws2 and
// launches the new command line.
func (w *Winws2) Start(ctx context.Context, strategyID string) error {
	if strategyID == "" {
		return ErrNoStrategy
	}
	strategy, ok := strategies.Get(strategyID)
	if !ok {
		err := fmt.Errorf("unknown strategy %q", strategyID)
		w.startFailed(err)
		return err
	}

	binDir, exe, err := winws2Assets(w.assetsDir)
	if err != nil {
		w.startFailed(err)
		return err
	}

	w.mu.Lock()
	gameFilter := w.gameFilter
	w.mu.Unlock()

	args, err := buildWinws2Args(strategy, winws2Options(w.assetsDir, binDir, gameFilter))
	if err != nil {
		w.startFailed(err)
		return err
	}
	if senAWGTunnelRunning() {
		w.startFailed(ErrSenAWGRunning)
		return ErrSenAWGRunning
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	w.mu.Lock()
	if w.status.State == StateStarting || w.status.State == StateStopping {
		w.mu.Unlock()
		return ErrBusy
	}
	prevProc, prevJob, prevDone := w.proc, w.job, w.done
	w.proc, w.job, w.done = nil, 0, nil
	w.stopping = true

	w.status.State = StateStarting
	w.status.Backend = "winws2"
	w.status.StrategyID = strategyID
	w.status.Error = ""
	w.status.StartedAt = nil
	w.status.EnginePID = 0
	if prevProc != nil {
		w.emitLogLocked("stopping previous winws2 process")
	}
	w.emitStateLocked()
	w.mu.Unlock()

	if prevProc != nil {
		w.terminate(prevProc, prevJob)
		waitClosed(prevDone, winws2StopTimeout)
		closeIfValid(prevJob)
	}

	writer := &logWriter{emit: w.appendLog}
	proc, err := startWinws2(exe, args, binDir, writer, helperIsWindowsService())
	if err != nil {
		w.mu.Lock()
		w.stopping = false
		w.status.State = StateError
		w.status.Error = fmt.Sprintf("start winws2: %v", err)
		w.emitLogLocked(w.status.Error)
		w.emitStateLocked()
		w.mu.Unlock()
		return fmt.Errorf("start winws2: %w", err)
	}

	job := assignJob(proc.pid)
	done := make(chan struct{})

	w.mu.Lock()
	w.proc = proc
	w.job = job
	w.done = done
	w.stopping = false
	now := time.Now()
	w.status.State = StateOn
	w.status.StartedAt = &now
	w.status.EnginePID = proc.pid
	w.status.Error = ""
	w.emitLogLocked(fmt.Sprintf("winws2 is on with strategy %s (pid %d)", strategy.Name, proc.pid))
	w.emitStateLocked()
	w.mu.Unlock()

	go w.wait(proc, done)
	// Cancelling the start context (helper shutdown, probe abort) stops the
	// engine, as the previous exec.CommandContext did.
	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				stopCtx, cancel := context.WithTimeout(context.Background(), winws2StopTimeout)
				_ = w.Stop(stopCtx)
				cancel()
			case <-done:
			}
		}()
	}
	return nil
}

// Stop terminates the engine, waiting up to five seconds for the process tree
// to exit. It is a no-op when the engine is already off.
func (w *Winws2) Stop(ctx context.Context) error {
	w.mu.Lock()
	if w.status.State == StateStarting || w.status.State == StateStopping {
		w.mu.Unlock()
		return ErrBusy
	}
	if w.proc == nil {
		w.stopping = false
		w.status.State = StateOff
		w.status.EnginePID = 0
		w.status.StartedAt = nil
		w.status.Error = ""
		w.emitStateLocked()
		w.mu.Unlock()
		return nil
	}
	w.status.State = StateStopping
	w.stopping = true
	proc, job, done := w.proc, w.job, w.done
	w.emitLogLocked("stopping winws2")
	w.emitStateLocked()
	w.mu.Unlock()

	w.terminate(proc, job)
	waitClosed(done, winws2StopTimeout)

	w.mu.Lock()
	if w.stopping {
		w.stopping = false
		w.status.State = StateOff
		w.status.EnginePID = 0
		w.status.StartedAt = nil
		w.status.Error = ""
		w.emitLogLocked("winws2 is off")
		w.emitStateLocked()
	}
	w.mu.Unlock()
	return nil
}

// SetStrategy stores the strategy and restarts a running engine on it.
func (w *Winws2) SetStrategy(strategyID string) error {
	if strategyID == "" {
		return ErrNoStrategy
	}
	if _, ok := strategies.Get(strategyID); !ok {
		return fmt.Errorf("unknown strategy %q", strategyID)
	}

	w.mu.Lock()
	restart := w.status.State == StateOn
	w.status.StrategyID = strategyID
	if !restart {
		w.emitLogLocked("strategy set to " + strategyID)
		w.emitStateLocked()
	}
	w.mu.Unlock()

	if restart {
		return w.Start(context.Background(), strategyID)
	}
	return nil
}

// SetGameFilter stores Flowseal's Game Filter settings and restarts a running
// engine on its current strategy so the new port ranges apply immediately. On
// a restart failure the settings are rolled back to the exact previous value.
func (w *Winws2) SetGameFilter(settings contract.GameFilterSettings) error {
	w.mu.Lock()
	if w.status.State == StateStarting || w.status.State == StateStopping {
		w.mu.Unlock()
		return ErrBusy
	}
	prev := w.gameFilter
	w.gameFilter = settings
	restart := w.status.State == StateOn
	strategyID := w.status.StrategyID
	w.emitLogLocked(gameFilterLogLine(settings))
	w.emitStateLocked()
	w.mu.Unlock()

	if !restart {
		return nil
	}
	if err := w.Start(context.Background(), strategyID); err != nil {
		w.mu.Lock()
		w.gameFilter = prev
		w.mu.Unlock()
		return err
	}
	return nil
}

// wait reaps the process and reports an unexpected exit.
func (w *Winws2) wait(proc *winws2Process, done chan struct{}) {
	_, _ = windows.WaitForSingleObject(proc.proc, windows.INFINITE)
	var code uint32
	_ = windows.GetExitCodeProcess(proc.proc, &code)
	_ = windows.CloseHandle(proc.proc)
	close(done)

	w.mu.Lock()
	if w.proc != proc {
		w.mu.Unlock()
		return
	}
	w.proc = nil
	job := w.job
	w.job = 0
	stoppedByUser := w.stopping || w.status.State == StateStopping
	if stoppedByUser {
		w.mu.Unlock()
		closeIfValid(job)
		return
	}

	w.status.State = StateError
	w.status.EnginePID = 0
	w.status.StartedAt = nil
	exit := fmt.Sprintf("exit status %d", code)
	if code == 0xC0000142 {
		// STATUS_DLL_INIT_FAILED: the loader kills the process before
		// winws2's own code runs, so there is no output at all.
		exit += " (STATUS_DLL_INIT_FAILED)"
	}
	last := w.lastLog
	if last == "" {
		last = "no output"
	}
	w.status.Error = fmt.Sprintf("winws2 exited (%s); last log: %s", exit, last)
	w.emitLogLocked("winws2 stopped unexpectedly: " + exit)
	w.emitStateLocked()
	w.mu.Unlock()

	closeIfValid(job)
}

func (w *Winws2) startFailed(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.emitLogLocked("winws2: " + err.Error())
	if w.status.State == StateOn {
		// Keep the running engine's snapshot intact; the caller still gets
		// the error.
		return
	}
	w.status.State = StateError
	w.status.Error = err.Error()
	w.status.EnginePID = 0
	w.status.StartedAt = nil
	w.emitStateLocked()
}

// terminate kills the whole process tree, preferring the job object.
func (w *Winws2) terminate(proc *winws2Process, job windows.Handle) {
	if job != 0 {
		if err := windows.TerminateJobObject(job, 1); err == nil {
			return
		}
	}
	if proc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), winws2StopTimeout)
	defer cancel()
	// taskkill is a console executable: without CREATE_NO_WINDOW it flashes a
	// console window over the app every time the fallback path stops winws2.
	kill := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(proc.pid))
	kill.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	_ = kill.Run()
}

// assignJob puts winws2 into a kill-on-close job object so stopping the engine
// (or the helper dying) tears down the whole tree. A zero handle means the job
// could not be created; Stop falls back to taskkill.
func assignJob(pid int) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, _ = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	)
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return job
	}
	_ = windows.AssignProcessToJobObject(job, process)
	_ = windows.CloseHandle(process)
	return job
}

func closeIfValid(h windows.Handle) {
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

func waitClosed(done <-chan struct{}, timeout time.Duration) {
	if done == nil {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (w *Winws2) appendLog(line string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Only winws2's own output feeds lastLog: the status lines this package
	// emits ("winws2 is on ...") must never masquerade as the child's last
	// words when it dies before printing anything.
	if trimmed := strings.TrimSpace(strings.TrimRight(line, "\r\n")); trimmed != "" {
		w.lastLog = trimmed
	}
	w.appendLogLocked(line)
}

// appendLogLocked records one log line. Callers must hold w.mu.
func (w *Winws2) appendLogLocked(line string) {
	line = strings.TrimSpace(strings.TrimRight(line, "\r\n"))
	if line == "" {
		return
	}
	entry := time.Now().Format("15:04:05") + " " + line
	w.logs = append(w.logs, entry)
	if len(w.logs) > winws2LogLimit {
		w.logs = w.logs[len(w.logs)-winws2LogLimit:]
	}
	if w.observer != nil {
		w.observer.EngineLog(entry)
	}
}

// emitLogLocked records a helper-side engine message. Callers hold w.mu.
func (w *Winws2) emitLogLocked(line string) {
	w.appendLogLocked(line)
}

func (w *Winws2) emitStateLocked() {
	if w.observer != nil {
		w.observer.EngineStateChanged(w.status)
	}
}

// logWriter splits winws2's stdout/stderr into lines and forwards them to the
// engine log. Long lines without a newline are flushed at 64 KiB.
type logWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (l *logWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		line := string(l.buf[:i])
		l.buf = l.buf[i+1:]
		l.emit(line)
	}
	if len(l.buf) > 64*1024 {
		l.emit(string(l.buf))
		l.buf = nil
	}
	return len(p), nil
}
