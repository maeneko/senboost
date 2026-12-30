//go:build linux

package engine

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/strategies"
)

const (
	nfqwsLogLimit    = 200
	nfqwsStopTimeout = 5 * time.Second
	nfqwsNFTTimeout  = 5 * time.Second
)

// Nfqws is the Linux engine: bol-van/zapret v72.9 nfqws fed with the Flowseal
// 1.9.9a strategy arguments, plus the nftables queue rules ported from
// Sergeydigl3/zapret-discord-youtube-linux. nfqws runs in the foreground as a
// child of the helper in its own process group; the helper applies the nft
// table before launching it and deletes the table again on stop or failure.
type Nfqws struct {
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

// NewNfqws creates the Linux engine in the off state.
func NewNfqws(cfg Config) *Nfqws {
	n := &Nfqws{
		assetsDir:  cfg.AssetsDir,
		observer:   cfg.Observer,
		gameFilter: contract.DefaultGameFilterSettings(),
		status: Status{
			State:   StateOff,
			Backend: nfqwsBackendName,
		},
	}
	return n
}

func (n *Nfqws) SetObserver(observer Observer) {
	n.mu.Lock()
	n.observer = observer
	n.mu.Unlock()
}

func (n *Nfqws) Status() Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status
}

func (n *Nfqws) Logs() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]string, len(n.logs))
	copy(out, n.logs)
	return out
}

// Start validates the strategy and assets, replaces a running nfqws, applies
// the nftables queue rules and launches nfqws in the foreground.
func (n *Nfqws) Start(ctx context.Context, strategyID string) error {
	if strings.TrimSpace(strategyID) == "" {
		return ErrNoStrategy
	}
	strategy, ok := strategies.Get(strategyID)
	if !ok {
		return n.startFailed(fmt.Errorf("unknown strategy %q", strategyID))
	}

	baseDir, binPath, err := resolveNfqws(n.assetsDir)
	if err != nil {
		return n.startFailed(err)
	}

	n.mu.Lock()
	gameFilter := n.gameFilter
	n.mu.Unlock()

	args, tcpPorts, udpPorts, err := buildNfqwsArgs(strategy, nfqwsOptionsFor(baseDir, gameFilter))
	if err != nil {
		return n.startFailed(err)
	}
	if senAWGTunnelRunning() {
		return n.startFailed(ErrSenAWGRunning)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	n.mu.Lock()
	if n.status.State == StateStarting || n.status.State == StateStopping {
		n.mu.Unlock()
		return ErrBusy
	}
	prevCmd, prevDone := n.cmd, n.done
	n.cmd, n.done = nil, nil
	n.stopping = true
	n.lastLog = ""
	n.status = Status{
		State:      StateStarting,
		Backend:    nfqwsBackendName,
		StrategyID: strategyID,
	}
	if prevCmd != nil {
		n.emitLogLocked("stopping previous nfqws process")
	}
	n.emitLogLocked("starting nfqws with strategy " + strategy.Name)
	n.emitStateLocked()
	n.mu.Unlock()

	if prevCmd != nil {
		terminateNfqws(prevCmd, prevDone)
	}

	// Replace any table left behind by a previous run (crash, manual nfqws),
	// then install the rules for this strategy.
	n.clearNFT()
	if err := n.applyNFT(tcpPorts, udpPorts); err != nil {
		n.mu.Lock()
		n.stopping = false
		n.status.State = StateError
		n.status.Error = err.Error()
		n.status.EnginePID = 0
		n.status.StartedAt = nil
		n.emitLogLocked("nfqws: " + err.Error())
		n.emitStateLocked()
		n.mu.Unlock()
		return err
	}

	writer := &nfqwsLineWriter{emit: n.appendChildLog}
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Dir = baseDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = writer
	cmd.Stderr = writer
	if err := cmd.Start(); err != nil {
		n.clearNFT()
		err = fmt.Errorf("start nfqws: %w", err)
		n.mu.Lock()
		n.stopping = false
		n.status.State = StateError
		n.status.Error = err.Error()
		n.status.EnginePID = 0
		n.status.StartedAt = nil
		n.emitLogLocked("nfqws: " + err.Error())
		n.emitStateLocked()
		n.mu.Unlock()
		return err
	}

	done := make(chan struct{})
	now := time.Now()
	n.mu.Lock()
	n.cmd = cmd
	n.done = done
	n.stopping = false
	n.status.State = StateOn
	n.status.StartedAt = &now
	n.status.EnginePID = cmd.Process.Pid
	n.status.Error = ""
	n.emitLogLocked(fmt.Sprintf("nfqws is on with strategy %s (pid %d)", strategy.Name, cmd.Process.Pid))
	n.emitStateLocked()
	n.mu.Unlock()

	go n.wait(cmd, done)
	// Cancelling the start context (helper shutdown, probe abort) stops the
	// engine, as the previous exec.CommandContext did.
	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				stopCtx, cancel := context.WithTimeout(context.Background(), nfqwsStopTimeout)
				_ = n.Stop(stopCtx)
				cancel()
			case <-done:
			}
		}()
	}
	return nil
}

// Stop terminates nfqws (SIGTERM to its process group, then SIGKILL after the
// timeout) and removes the nftables table. A no-op when the engine is off,
// apart from a best-effort table cleanup.
func (n *Nfqws) Stop(ctx context.Context) error {
	n.mu.Lock()
	if n.status.State == StateStarting || n.status.State == StateStopping {
		n.mu.Unlock()
		return ErrBusy
	}
	cmd, done := n.cmd, n.done
	if cmd == nil {
		n.stopping = false
		n.status.State = StateOff
		n.status.EnginePID = 0
		n.status.StartedAt = nil
		n.status.Error = ""
		n.emitStateLocked()
		n.mu.Unlock()
		n.clearNFT()
		return nil
	}
	n.status.State = StateStopping
	n.stopping = true
	n.emitLogLocked("stopping nfqws")
	n.emitStateLocked()
	n.mu.Unlock()

	terminateNfqws(cmd, done)

	n.mu.Lock()
	if n.stopping {
		n.stopping = false
		n.status.State = StateOff
		n.status.EnginePID = 0
		n.status.StartedAt = nil
		n.status.Error = ""
		n.emitLogLocked("nfqws is off")
		n.emitStateLocked()
	}
	n.mu.Unlock()
	n.clearNFT()
	return nil
}

// SetStrategy stores the strategy and restarts a running engine on it.
func (n *Nfqws) SetStrategy(strategyID string) error {
	if strings.TrimSpace(strategyID) == "" {
		return ErrNoStrategy
	}
	if _, ok := strategies.Get(strategyID); !ok {
		return fmt.Errorf("unknown strategy %q", strategyID)
	}
	n.mu.Lock()
	restart := n.status.State == StateOn
	n.status.StrategyID = strategyID
	if !restart {
		n.emitLogLocked("strategy set to " + strategyID)
		n.emitStateLocked()
		n.mu.Unlock()
		return nil
	}
	n.mu.Unlock()
	return n.Start(context.Background(), strategyID)
}

// SetGameFilter stores Flowseal's Game Filter settings and restarts a running
// engine on its current strategy so the new port lists apply immediately. On
// a restart failure the settings are rolled back to the exact previous value.
func (n *Nfqws) SetGameFilter(settings contract.GameFilterSettings) error {
	n.mu.Lock()
	if n.status.State == StateStarting || n.status.State == StateStopping {
		n.mu.Unlock()
		return ErrBusy
	}
	prev := n.gameFilter
	n.gameFilter = settings
	restart := n.status.State == StateOn
	strategyID := n.status.StrategyID
	n.emitLogLocked(gameFilterLogLine(settings))
	n.emitStateLocked()
	n.mu.Unlock()

	if !restart {
		return nil
	}
	if err := n.Start(context.Background(), strategyID); err != nil {
		n.mu.Lock()
		n.gameFilter = prev
		n.mu.Unlock()
		return err
	}
	return nil
}

// wait reaps nfqws and reports an unexpected exit (crash, kill by someone
// else). A user-requested Stop is recognised via n.stopping / StateStopping.
func (n *Nfqws) wait(cmd *exec.Cmd, done chan struct{}) {
	err := cmd.Wait()
	close(done)

	n.mu.Lock()
	if n.cmd != cmd {
		n.mu.Unlock()
		return
	}
	n.cmd = nil
	n.done = nil
	stoppedByUser := n.stopping || n.status.State == StateStopping
	if stoppedByUser {
		n.mu.Unlock()
		return
	}
	exit := "exit code 0"
	if err != nil {
		exit = err.Error()
	}
	last := n.lastLog
	if last == "" {
		last = "no output"
	}
	n.status.State = StateError
	n.status.EnginePID = 0
	n.status.StartedAt = nil
	n.status.Error = fmt.Sprintf("nfqws exited (%s); last log: %s", exit, last)
	n.emitLogLocked("nfqws stopped unexpectedly: " + exit)
	n.emitStateLocked()
	n.mu.Unlock()
	n.clearNFT()
}

func (n *Nfqws) startFailed(err error) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.emitLogLocked("nfqws: " + err.Error())
	if n.status.State == StateOn {
		// Keep the running engine's snapshot intact; the caller still gets
		// the error.
		return err
	}
	n.status.State = StateError
	n.status.Error = err.Error()
	n.status.EnginePID = 0
	n.status.StartedAt = nil
	n.emitStateLocked()
	return err
}

// applyNFT feeds the nftables script to `nft -f -`. Errors carry nft's own
// stderr so the user sees why the rules were rejected.
func (n *Nfqws) applyNFT(tcpPorts, udpPorts string) error {
	nftPath, err := exec.LookPath("nft")
	if err != nil {
		return fmt.Errorf("nft не найден: %w", err)
	}
	cmd := exec.Command(nftPath, "-f", "-")
	cmd.Stdin = strings.NewReader(nftRulesScript(tcpPorts, udpPorts))
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("nft: %s", msg)
	}
	return nil
}

// clearNFT deletes the zapretunix table best-effort: it is called before a
// start and after every stop/failure, where a missing table (or missing nft)
// is expected and never an error.
func (n *Nfqws) clearNFT() {
	nftPath, err := exec.LookPath("nft")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), nfqwsNFTTimeout)
	defer cancel()
	_ = exec.CommandContext(ctx, nftPath, "delete", "table", "inet", nfqwsNFTTable).Run()
}

func (n *Nfqws) emitStateLocked() {
	if n.observer != nil {
		n.observer.EngineStateChanged(n.status)
	}
}

func (n *Nfqws) emitLogLocked(line string) {
	n.appendLogLocked(line)
}

// appendChildLog records one nfqws output line. Only the child's own output
// feeds lastLog: the status lines this package emits ("nfqws is on ...") must
// never masquerade as nfqws's last words when it dies before printing anything.
func (n *Nfqws) appendChildLog(line string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if trimmed := trimLogLine(line); trimmed != "" {
		n.lastLog = trimmed
	}
	n.appendLogLocked(line)
}

// appendLogLocked records one log line. Callers must hold n.mu.
func (n *Nfqws) appendLogLocked(line string) {
	line = trimLogLine(line)
	if line == "" {
		return
	}
	entry := time.Now().Format("15:04:05") + " " + line
	n.logs = append(n.logs, entry)
	if len(n.logs) > nfqwsLogLimit {
		n.logs = append([]string(nil), n.logs[len(n.logs)-nfqwsLogLimit:]...)
	}
	if n.observer != nil {
		n.observer.EngineLog(entry)
	}
}

// terminateNfqws stops the process group: SIGTERM first, then SIGKILL when it
// does not exit within nfqwsStopTimeout.
func terminateNfqws(cmd *exec.Cmd, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	signalProcess(cmd, syscall.SIGTERM)
	if done == nil {
		return
	}
	if waitDone(done, nfqwsStopTimeout) {
		return
	}
	signalProcess(cmd, syscall.SIGKILL)
	waitDone(done, time.Second)
}

// signalProcess sends sig to the child's process group when it leads one, so
// helper processes started by nfqws are stopped too.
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

// nfqwsLineWriter splits nfqws's stdout/stderr into lines and forwards them to
// the engine log. Long lines without a newline are flushed at 64 KiB.
type nfqwsLineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *nfqwsLineWriter) Write(p []byte) (int, error) {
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

var _ Engine = (*Nfqws)(nil)
