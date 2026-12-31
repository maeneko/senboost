// Package helperclient is the GUI-side JSON-lines client for the helper.
// It owns connection management (dial, auto-spawn in development, reconnect),
// request/response correlation and the watch stream fan-out.
package helperclient

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
	"github.com/maeneko/senboost/internal/logging"
)

// ErrDisconnected is returned when the helper connection drops mid-request.
var ErrDisconnected = errors.New("helper connection lost")

// Client is a reconnecting helper client. It is safe for concurrent use.
type Client struct {
	addr     string
	noSpawn  bool
	spawnOff atomic.Bool
	timeout  time.Duration
	link     contract.LinkState
	linkMu   sync.RWMutex
	linkSubs []func(contract.LinkState)
	pushSubs []func(contract.Push)
	subsMu   sync.RWMutex

	connectMu sync.Mutex
	connMu    sync.Mutex
	conn      net.Conn
	writeMu   sync.Mutex
	enc       *json.Encoder
	gen       atomic.Int64

	watchMu   sync.Mutex
	watchConn net.Conn
	watchGen  atomic.Int64

	pendingMu sync.Mutex
	pending   map[int64]chan contract.Response
	seq       atomic.Int64

	spawnMu   sync.Mutex
	lastSpawn time.Time

	logger *slog.Logger

	startOnce sync.Once
}

// SetLogger attaches the persistent logger for link transitions, spawn
// attempts and panic reporting; nil discards diagnostics. Call it before
// Start.
func (c *Client) SetLogger(l *slog.Logger) {
	c.logger = l
}

func (c *Client) log() *slog.Logger {
	if c.logger == nil {
		return logging.Discard()
	}
	return c.logger
}

// New creates a client for the given socket / pipe address. An empty address
// uses appdir.SocketAddress().
func New(addr string) *Client {
	if addr == "" {
		addr = appdir.SocketAddress()
	}
	return &Client{
		addr:     addr,
		noSpawn:  os.Getenv("SENBOOST_NO_SPAWN") == "1",
		timeout:  10 * time.Second,
		pending:  make(map[int64]chan contract.Response),
		link:     contract.LinkState{Addr: addr},
		linkSubs: nil,
	}
}

// Addr returns the socket / pipe address.
func (c *Client) Addr() string { return c.addr }

// SetSpawnEnabled turns auto-spawning of the helper on or off. Uninstall turns
// it off so the reconnect loop cannot start the helper again while its files
// are being removed.
func (c *Client) SetSpawnEnabled(enabled bool) {
	c.spawnOff.Store(!enabled)
}

// Link returns the last known link state.
func (c *Client) Link() contract.LinkState {
	c.linkMu.RLock()
	defer c.linkMu.RUnlock()
	return c.link
}

// OnLink registers a callback for link state changes.
func (c *Client) OnLink(fn func(contract.LinkState)) {
	c.subsMu.Lock()
	defer c.subsMu.Unlock()
	c.linkSubs = append(c.linkSubs, fn)
}

// OnPush registers a callback for watch pushes.
func (c *Client) OnPush(fn func(contract.Push)) {
	c.subsMu.Lock()
	defer c.subsMu.Unlock()
	c.pushSubs = append(c.pushSubs, fn)
}

// Start launches the reconnect loop. Safe to call multiple times.
func (c *Client) Start(ctx context.Context) {
	c.startOnce.Do(func() {
		logging.Go(c.log(), "helperclient.reconnect", func() {
			c.run(ctx)
		})
	})
}

func (c *Client) run(ctx context.Context) {
	log := c.log()
	log.Info("helper reconnect loop started", "addr", c.addr, "retry", "2s")
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		if err := c.Ensure(ctx); err != nil {
			log.Debug("helper connect attempt failed", "addr", c.addr, "error", err, "retry", "2s")
			c.emitLink(contract.LinkState{Connected: false, Addr: c.addr, Error: err.Error()})
		}
		select {
		case <-ctx.Done():
			log.Info("helper reconnect loop stopped", "addr", c.addr)
			c.Close()
			return
		case <-ticker.C:
		}
	}
}

// Ensure makes sure the request connection and the watch stream exist.
func (c *Client) Ensure(ctx context.Context) error {
	if !c.isConnected() {
		if err := c.connect(ctx); err != nil {
			return err
		}
	}
	// The watch stream is best-effort: requests still work without it, and
	// the reconnect loop retries every tick.
	_ = c.ensureWatch(ctx)
	return nil
}

func (c *Client) connect(ctx context.Context) error {
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	if c.isConnected() {
		return nil
	}

	conn, err := c.dial(ctx)
	if err != nil {
		if spawnErr := c.maybeSpawn(ctx); spawnErr != nil {
			return err
		}
		conn, err = c.dial(ctx)
		if err != nil {
			return err
		}
	}

	encoder := json.NewEncoder(conn)
	c.connMu.Lock()
	c.conn = conn
	c.enc = encoder
	generation := c.gen.Add(1)
	c.connMu.Unlock()

	logging.Go(c.log(), "helperclient.readLoop", func() {
		c.readLoop(generation, conn)
	})

	hello, err := c.Call(ctx, contract.Request{Cmd: contract.CmdHello, Protocol: contract.ProtocolVersion, PID: os.Getpid()})
	if err != nil {
		c.markDisconnected(generation, err)
		return err
	}

	c.emitLink(contract.LinkState{
		Connected:     true,
		Addr:          c.addr,
		HelperVersion: hello.HelperVersion,
		HelperPID:     hello.HelperPID,
	})
	return nil
}

func (c *Client) ensureWatch(ctx context.Context) error {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	if c.watchConn != nil {
		return nil
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(conn)
	decoder := json.NewDecoder(bufio.NewReader(conn))

	write := func(req contract.Request) error {
		req.Seq = c.seq.Add(1)
		if err := encoder.Encode(req); err != nil {
			return err
		}
		var resp contract.Response
		if err := decoder.Decode(&resp); err != nil {
			return err
		}
		if !resp.OK {
			return &contract.Error{Code: resp.Code, Message: resp.Message}
		}
		return nil
	}
	if err := write(contract.Request{Cmd: contract.CmdHello, Protocol: contract.ProtocolVersion, PID: os.Getpid()}); err != nil {
		_ = conn.Close()
		return err
	}
	if err := write(contract.Request{Cmd: contract.CmdWatch, PID: os.Getpid()}); err != nil {
		_ = conn.Close()
		return err
	}

	generation := c.watchGen.Add(1)
	c.watchConn = conn
	logging.Go(c.log(), "helperclient.readWatch", func() {
		c.readWatch(generation, conn, decoder)
	})
	return nil
}

func (c *Client) readWatch(generation int64, conn net.Conn, decoder *json.Decoder) {
	for {
		var push contract.Push
		if err := decoder.Decode(&push); err != nil {
			c.log().Debug("helper watch stream ended", "addr", c.addr, "error", err)
			c.watchMu.Lock()
			if c.watchGen.Load() == generation {
				c.watchConn = nil
				c.watchGen.Add(1)
			}
			c.watchMu.Unlock()
			_ = conn.Close()
			return
		}
		if push.Event != "" {
			c.dispatchPush(push)
		}
	}
}

func (c *Client) isConnected() bool {
	c.connMu.Lock()
	defer c.connMu.Unlock()
	return c.conn != nil
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	conn, err := dialSocket(c.addr, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("dial helper: %w", err)
	}
	_ = ctx
	return conn, nil
}

// consoleHelperBlockedByService is serviceOwnsPipe in production; tests swap
// it to exercise the Windows service gate on any platform.
var consoleHelperBlockedByService = serviceOwnsPipe

// maybeSpawn starts the helper when none is running. On Windows the helper is
// launched elevated (hidden through UAC) because winws2 needs administrator
// rights; on other platforms it stays a sibling development process. The
// helper picks winws2 on Windows and the fake engine elsewhere for --engine=auto.
func (c *Client) maybeSpawn(ctx context.Context) error {
	log := c.log()
	if c.noSpawn || c.spawnOff.Load() {
		log.Debug("helper spawn skipped: auto-spawn disabled", "addr", c.addr)
		return errors.New("helper auto-spawn disabled")
	}
	// Windows service ownership: when SenBoostHelper is installed and running,
	// starting, or stopped with automatic start (the SCM may be starting it at
	// boot or after a crash recovery), the service owns the helper pipe.
	// Spawning a console helper now would race it for the pipe: one of the two
	// fails and the failed one flaps, every retry adds another UAC prompt, and
	// every logged-in GUI could spawn its own competing process. Leave the
	// pipe to the service: connect() keeps the original dial error and the
	// reconnect loop simply retries dialing until the service is listening.
	// lastSpawn is not touched, so the throttle does not apply to this case.
	if consoleHelperBlockedByService() {
		log.Info("helper spawn skipped: service owns the helper pipe", "addr", c.addr)
		return errors.New("helper service is managed by Windows")
	}
	c.spawnMu.Lock()
	defer c.spawnMu.Unlock()
	if elapsed := time.Since(c.lastSpawn); elapsed < 5*time.Second {
		log.Debug("helper spawn throttled", "addr", c.addr, "elapsed", elapsed.Round(time.Millisecond), "limit", "5s")
		return errors.New("helper spawn throttled")
	}
	path := FindHelperBinary()
	if path == "" {
		log.Error("helper spawn failed: helper binary not found", "addr", c.addr)
		return errors.New("helper binary not found")
	}
	c.lastSpawn = time.Now()
	log.Info("spawning helper", "path", path, "addr", c.addr)
	if err := startHelper(ctx, path, []string{"serve", "--engine=auto", "--socket", c.addr}); err != nil {
		log.Error("helper spawn failed", "path", path, "addr", c.addr, "error", err)
		return fmt.Errorf("spawn helper: %w", err)
	}

	started := time.Now()
	deadline := started.Add(helperSpawnWait)
	for time.Now().Before(deadline) {
		conn, err := dialSocket(c.addr, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			log.Info("spawned helper is accepting connections", "addr", c.addr, "waited", time.Since(started).Round(time.Millisecond))
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Warn("spawned helper did not answer before timeout", "addr", c.addr, "timeout", helperSpawnWait)
	return nil
}

// FindHelperBinary locates a sibling helper binary (dev runs) or one on PATH.
func FindHelperBinary() string {
	name := "senboost-helper"
	if filepath.Separator == '\\' {
		name += ".exe"
	}
	if env := os.Getenv("SENBOOST_HELPER"); env != "" {
		return env
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates := []string{
			filepath.Join(dir, name),
			filepath.Join(dir, "..", "Resources", name),
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate
			}
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	return ""
}

func (c *Client) readLoop(generation int64, conn net.Conn) {
	decoder := json.NewDecoder(bufio.NewReader(conn))
	for {
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			c.log().Debug("helper request stream ended", "addr", c.addr, "error", err)
			c.markDisconnected(generation, err)
			return
		}
		var envelope struct {
			Event string `json:"event"`
			Seq   int64  `json:"seq"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			continue
		}
		if envelope.Event != "" {
			var push contract.Push
			if err := json.Unmarshal(raw, &push); err == nil {
				c.dispatchPush(push)
			}
			continue
		}
		var resp contract.Response
		if err := json.Unmarshal(raw, &resp); err != nil {
			continue
		}
		c.pendingMu.Lock()
		ch, ok := c.pending[resp.Seq]
		if ok {
			delete(c.pending, resp.Seq)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- resp
		}
	}
}

func (c *Client) markDisconnected(generation int64, cause error) {
	c.connMu.Lock()
	if c.gen.Load() != generation {
		c.connMu.Unlock()
		return
	}
	conn := c.conn
	c.conn = nil
	c.enc = nil
	c.gen.Add(1)
	c.connMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}

	c.pendingMu.Lock()
	for seq, ch := range c.pending {
		close(ch)
		delete(c.pending, seq)
	}
	c.pendingMu.Unlock()

	msg := "disconnected"
	if cause != nil {
		msg = cause.Error()
	}
	c.emitLink(contract.LinkState{Connected: false, Addr: c.addr, Error: msg})
}

// Close drops both connections.
func (c *Client) Close() {
	c.connMu.Lock()
	conn := c.conn
	c.conn = nil
	c.enc = nil
	if conn != nil {
		c.gen.Add(1)
	}
	c.connMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}

	c.watchMu.Lock()
	watch := c.watchConn
	c.watchConn = nil
	if watch != nil {
		c.watchGen.Add(1)
	}
	c.watchMu.Unlock()
	if watch != nil {
		_ = watch.Close()
	}
}

// Call sends a request and waits for the correlated response.
func (c *Client) Call(ctx context.Context, req contract.Request) (contract.Response, error) {
	if err := c.Ensure(ctx); err != nil {
		return contract.Response{}, err
	}
	req.Seq = c.seq.Add(1)
	ch := make(chan contract.Response, 1)

	c.pendingMu.Lock()
	c.pending[req.Seq] = ch
	c.pendingMu.Unlock()

	c.writeMu.Lock()
	c.connMu.Lock()
	enc := c.enc
	c.connMu.Unlock()
	if enc == nil {
		c.writeMu.Unlock()
		c.removePending(req.Seq)
		return contract.Response{}, ErrDisconnected
	}
	err := enc.Encode(req)
	c.writeMu.Unlock()
	if err != nil {
		c.removePending(req.Seq)
		return contract.Response{}, err
	}

	timer := time.NewTimer(c.timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		c.removePending(req.Seq)
		return contract.Response{}, ctx.Err()
	case <-timer.C:
		c.removePending(req.Seq)
		return contract.Response{}, errors.New("helper request timed out")
	case resp, ok := <-ch:
		if !ok {
			return contract.Response{}, ErrDisconnected
		}
		if !resp.OK {
			return resp, &contract.Error{Code: resp.Code, Message: resp.Message}
		}
		return resp, nil
	}
}

func (c *Client) removePending(seq int64) {
	c.pendingMu.Lock()
	delete(c.pending, seq)
	c.pendingMu.Unlock()
}

func (c *Client) dispatchPush(push contract.Push) {
	c.subsMu.RLock()
	subs := append([]func(contract.Push){}, c.pushSubs...)
	c.subsMu.RUnlock()
	for _, fn := range subs {
		fn(push)
	}
}

func (c *Client) emitLink(state contract.LinkState) {
	prev := c.Link()
	if prev.Connected == state.Connected && prev.Error == state.Error && prev.HelperVersion == state.HelperVersion {
		return
	}
	log := c.log()
	switch {
	case state.Connected:
		log.Info("helper link connected", "addr", state.Addr, "helperVersion", state.HelperVersion, "helperPid", state.HelperPID)
	case prev.Connected:
		log.Error("helper link lost", "addr", state.Addr, "error", state.Error)
	default:
		log.Warn("helper link unavailable", "addr", state.Addr, "error", state.Error)
	}
	c.linkMu.Lock()
	c.link = state
	c.linkMu.Unlock()

	c.subsMu.RLock()
	subs := append([]func(contract.LinkState){}, c.linkSubs...)
	c.subsMu.RUnlock()
	for _, fn := range subs {
		fn(state)
	}
}
