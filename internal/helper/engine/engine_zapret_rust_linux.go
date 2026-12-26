//go:build linux

package engine

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

const (
	zapretRustLogLimit    = 200
	zapretRustStopTimeout = 5 * time.Second
	zapretRustBackend     = "zapret-rust"
)

// ZapretRust runs zapret-rust --run --strategy <file> as a child process.
// The wrapper stays in the foreground while nfqws2 runs and handles SIGTERM
// by removing its firewall rules and stopping the daemon.
type ZapretRust struct {
	mu         sync.Mutex
	observer   Observer
	status     Status
	logs       []string
	lastLog    string
	assetsDir  string
	gameFilter contract.GameFilterSettings
	cmd        *exec.Cmd
	done       chan struct{}
	stopping   bool
}

// NewZapretRust creates the Linux engine backed by zapret-rust.
func NewZapretRust(cfg Config) *ZapretRust {
	z := &ZapretRust{
		assetsDir:  cfg.AssetsDir,
		observer:   cfg.Observer,
		gameFilter: contract.DefaultGameFilterSettings(),
		status: Status{
			State:   StateOff,
			Backend: zapretRustBackend,
		},
	}
	return z
}

func (z *ZapretRust) SetObserver(observer Observer) {
	z.mu.Lock()
	z.observer = observer
	z.mu.Unlock()
}

func (z *ZapretRust) Status() Status {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.status
}

func (z *ZapretRust) Logs() []string {
	z.mu.Lock()
	defer z.mu.Unlock()
	out := make([]string, len(z.logs))
	copy(out, z.logs)
	return out
}

func (z *ZapretRust) Start(ctx context.Context, strategyID string) error {
	if strings.TrimSpace(strategyID) == "" {
		return ErrNoStrategy
	}
	strategy, ok := strategies.Get(strategyID)
	if !ok {
		return z.startFailed(fmt.Errorf("unknown strategy %q", strategyID))
	}
	binPath, cacheDir, err := resolveZapretRust(z.assetsDir, strategy.File)
	if err != nil {
		return z.startFailed(err)
	}
	args := zapretRustArgs(cacheDir, strategy.File)
	if senAWGTunnelRunning() {
		return z.startFailed(ErrSenAWGRunning)
	}

	z.mu.Lock()
	if z.status.State == StateStarting || z.status.State == StateStopping {
		z.mu.Unlock()
		return ErrBusy
	}
	prevCmd, prevDone := z.cmd, z.done
	z.stopping = false
	z.status = Status{
		State:      StateStarting,
		Backend:    zapretRustBackend,
		StrategyID: strategyID,
	}
	z.emitLogLocked("starting zapret-rust with strategy " + strategy.File)
	z.emitStateLocked()
	z.mu.Unlock()

	if prevCmd != nil {
		terminateZapretRust(prevCmd, prevDone)
	}

	writer := &zapretLineWriter{emit: func(line string) {
		z.mu.Lock()
		z.appendLogLocked(line)
		z.mu.Unlock()
	}}
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = filepath.Dir(binPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err := cmd.Start(); err != nil {
		return z.startFailed(fmt.Errorf("start zapret-rust: %w", err))
	}

	done := make(chan struct{})
	now := time.Now()
	z.mu.Lock()
	z.cmd = cmd
	z.done = done
	z.stopping = false
	z.status.State = StateOn
	z.status.StartedAt = &now
	z.status.EnginePID = cmd.Process.Pid
	z.status.Error = ""
	z.emitLogLocked(fmt.Sprintf("zapret-rust is on with strategy %s (pid %d)", strategy.File, cmd.Process.Pid))
	z.emitStateLocked()
	z.mu.Unlock()

	go z.wait(cmd, done)
	return nil
}

func (z *ZapretRust) Stop(ctx context.Context) error {
	z.mu.Lock()
	if z.status.State == StateStarting || z.status.State == StateStopping {
		z.mu.Unlock()
		return ErrBusy
	}
	cmd, done := z.cmd, z.done
	if cmd == nil {
		z.stopping = false
		z.status.State = StateOff
		z.status.EnginePID = 0
		z.status.StartedAt = nil
		z.status.Error = ""
		z.emitStateLocked()
		z.mu.Unlock()
		return nil
	}
	z.status.State = StateStopping
	z.stopping = true
	z.emitLogLocked("stopping zapret-rust")
	z.emitStateLocked()
	z.mu.Unlock()

	terminateZapretRust(cmd, done)

	z.mu.Lock()
	if z.stopping {
		z.stopping = false
		z.status.State = StateOff
		z.status.EnginePID = 0
		z.status.StartedAt = nil
		z.status.Error = ""
		z.emitLogLocked("zapret-rust is off")
		z.emitStateLocked()
	}
	z.mu.Unlock()
	return nil
}

func (z *ZapretRust) SetStrategy(strategyID string) error {
	if strings.TrimSpace(strategyID) == "" {
		return ErrNoStrategy
	}
	if _, ok := strategies.Get(strategyID); !ok {
		return fmt.Errorf("unknown strategy %q", strategyID)
	}
	z.mu.Lock()
	restart := z.status.State == StateOn
	z.status.StrategyID = strategyID
	if !restart {
		z.emitLogLocked("strategy set to " + strategyID)
		z.emitStateLocked()
		z.mu.Unlock()
		return nil
	}
	z.mu.Unlock()
	return z.Start(context.Background(), strategyID)
}

// SetGameFilter stores the Game Filter settings. The Linux zapret-rust
// backend does not expand winws2 port ranges, so it only logs and emits state.
func (z *ZapretRust) SetGameFilter(settings contract.GameFilterSettings) error {
	z.mu.Lock()
	if z.status.State == StateStarting || z.status.State == StateStopping {
		z.mu.Unlock()
		return ErrBusy
	}
	z.gameFilter = settings
	z.emitLogLocked(gameFilterLogLine(settings))
	z.emitStateLocked()
	z.mu.Unlock()
	return nil
}

func (z *ZapretRust) wait(cmd *exec.Cmd, done chan struct{}) {
	err := cmd.Wait()
	close(done)

	z.mu.Lock()
	if z.cmd != cmd {
		z.mu.Unlock()
		return
	}
	z.cmd = nil
	z.done = nil
	stoppedByUser := z.stopping || z.status.State == StateStopping
	if stoppedByUser {
		z.mu.Unlock()
		return
	}
	exit := "exit code 0"
	if err != nil {
		exit = err.Error()
	}
	last := z.lastLog
	if last == "" {
		last = "no output"
	}
	z.status.State = StateError
	z.status.EnginePID = 0
	z.status.StartedAt = nil
	z.status.Error = fmt.Sprintf("zapret-rust exited (%s); last log: %s", exit, last)
	z.emitLogLocked("zapret-rust stopped unexpectedly: " + exit)
	z.emitStateLocked()
	z.mu.Unlock()
}

func (z *ZapretRust) startFailed(err error) error {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.emitLogLocked("zapret-rust: " + err.Error())
	if z.status.State == StateOn {
		return err
	}
	z.status.State = StateError
	z.status.Error = err.Error()
	z.status.EnginePID = 0
	z.status.StartedAt = nil
	z.emitStateLocked()
	return err
}

func (z *ZapretRust) emitStateLocked() {
	if z.observer != nil {
		z.observer.EngineStateChanged(z.status)
	}
}

func (z *ZapretRust) emitLogLocked(line string) {
	z.appendLogLocked(line)
}

func (z *ZapretRust) appendLogLocked(line string) {
	line = trimLogLine(line)
	if line == "" {
		return
	}
	entry := time.Now().Format("15:04:05") + " " + line
	z.logs = append(z.logs, entry)
	if len(z.logs) > zapretRustLogLimit {
		z.logs = append([]string(nil), z.logs[len(z.logs)-zapretRustLogLimit:]...)
	}
	z.lastLog = line
	if z.observer != nil {
		z.observer.EngineLog(entry)
	}
}

func terminateZapretRust(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	signalProcess(cmd, syscall.SIGTERM)
	if done == nil {
		return
	}
	if waitDone(done, zapretRustStopTimeout) {
		return
	}
	signalProcess(cmd, syscall.SIGKILL)
	waitDone(done, time.Second)
}

func signalProcess(cmd *exec.Cmd, sig syscall.Signal) {
	if pgid, err := syscall.Getpgid(cmd.Process.Pid); err == nil && pgid == cmd.Process.Pid {
		if syscall.Kill(-pgid, sig) == nil {
			return
		}
	}
	_ = cmd.Process.Signal(sig)
}

func waitDone(done <-chan struct{}, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

type zapretLineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *zapretLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		idx := bytes.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := string(w.buf[:idx])
		w.buf = w.buf[idx+1:]
		w.emit(line)
	}
	if len(w.buf) > 64*1024 {
		w.emit(string(w.buf))
		w.buf = nil
	}
	return len(p), nil
}

var _ Engine = (*ZapretRust)(nil)
