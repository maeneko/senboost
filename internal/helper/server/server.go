// Package server accepts JSON-lines helper connections and serves them with a
// dispatcher. Platform files provide the listener and peer authorization.
package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/contract"
	helper "github.com/maeneko/senboost/internal/helper"
)

// Server is a single-listener JSON-lines server.
type Server struct {
	Addr     string
	Dispatch *helper.Dispatch
	Logger   *slog.Logger

	mu       sync.Mutex
	listener net.Listener
}

// New creates a server bound to addr.
func New(addr string, dispatch *helper.Dispatch, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{Addr: addr, Dispatch: dispatch, Logger: logger}
}

// Listen opens the platform listener.
func (s *Server) Listen() error {
	ln, err := listen(s.Addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.listener = ln
	s.mu.Unlock()
	return nil
}

// Serve accepts connections until ctx is cancelled or the listener closes.
func (s *Server) Serve(ctx context.Context) error {
	s.mu.Lock()
	ln := s.listener
	s.mu.Unlock()
	if ln == nil {
		return errors.New("server is not listening")
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			return err
		}
		go s.handle(ctx, conn)
	}
}

// Close stops the listener and removes the unix socket file.
func (s *Server) Close() error {
	s.mu.Lock()
	ln := s.listener
	s.listener = nil
	s.mu.Unlock()
	if ln == nil {
		return nil
	}
	err := ln.Close()
	cleanupSocket(s.Addr)
	return err
}

func (s *Server) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	if err := authorize(conn); err != nil {
		s.Logger.Warn("helper connection rejected", "error", err)
		return
	}

	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	scanner := bufio.NewScanner(rw.Reader)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return
		default:
		}

		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req contract.Request
		if err := json.Unmarshal(line, &req); err != nil {
			if !writeJSON(rw.Writer, contract.NewError(contract.CodeBadRequest, "invalid json: %s", err.Error()).Response(0)) {
				return
			}
			continue
		}

		if req.Cmd == contract.CmdWatch {
			s.serveWatch(ctx, rw, req)
			return
		}

		resp := s.Dispatch.Handle(ctx, req)
		if !writeJSON(rw.Writer, resp) {
			return
		}
		if req.Cmd == contract.CmdShutdown && resp.OK && s.Dispatch.Shutdown != nil {
			// The response is already flushed; let the process exit after it.
			go s.Dispatch.Shutdown()
			return
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, io.EOF) {
		s.Logger.Debug("helper connection ended", "error", err)
	}
}

func (s *Server) serveWatch(ctx context.Context, rw *bufio.ReadWriter, req contract.Request) {
	// Subscribe before acking so no state change can slip through the gap.
	ch, unsubscribe := s.Dispatch.Subscribe()
	defer unsubscribe()

	resp := s.Dispatch.Handle(ctx, req)
	if !resp.OK {
		_ = writeJSON(rw.Writer, resp)
		return
	}
	if !writeJSON(rw.Writer, resp) {
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		case push := <-ch:
			if !writeJSON(rw.Writer, push) {
				return
			}
		}
	}
}

func writeJSON(w *bufio.Writer, v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return false
	}
	if err := w.Flush(); err != nil {
		return false
	}
	return true
}

// Dial connects to the helper socket / pipe for client-side smoke checks.
func Dial(addr string, timeout time.Duration) (net.Conn, error) {
	return dial(addr, timeout)
}
