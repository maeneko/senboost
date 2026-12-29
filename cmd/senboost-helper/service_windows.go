//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/svc"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/setup"
)

const (
	// serviceLogName is the append-only log the service writes: an SCM
	// process has no console, so stderr goes nowhere.
	serviceLogName = "helper-service.log"
	// engineStopTimeout bounds the best-effort engine stop on shutdown.
	engineStopTimeout = 5 * time.Second
	// serverStopTimeout bounds the wait for the listener to wind down.
	serverStopTimeout = 5 * time.Second
)

// runService runs the helper as the SenBoostHelper Windows service. The SCM
// starts it as `senboost-helper service --engine=auto`.
func runService(args []string) error {
	opts, err := parseServeFlags("service", args)
	if err != nil {
		return err
	}
	isService, err := svc.IsWindowsService()
	if err != nil {
		return fmt.Errorf("detect Windows service context: %w", err)
	}
	if !isService {
		return errors.New("служба запускается только диспетчером служб Windows (SenBoostHelper)")
	}
	return svc.Run(setup.ServiceName, &serviceHandler{opts: opts})
}

type serviceHandler struct {
	opts serveOptions
}

// Execute implements svc.Handler.
func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown

	changes <- svc.Status{State: svc.StartPending}

	logger, closeLog, err := openServiceLogger()
	if err != nil {
		logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
		logger.Error("helper service: open log", "error", err)
	} else {
		defer closeLog()
	}
	logger.Info("helper service starting", "pid", os.Getpid())

	rt, err := newHelperRuntime(h.opts, logger)
	if err != nil {
		logger.Error("helper service init failed", "error", err)
		changes <- svc.Status{State: svc.Stopped}
		return false, 1
	}
	// A service must not be stoppable from the GUI: quitting the app keeps the
	// bypass running. Only the SCM (stop/delete, uninstall) stops it.
	rt.dispatch.Shutdown = nil
	rt.dispatch.RefuseShutdown = true

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rt.startAutostart(ctx)
	rt.startVPNMonitor(ctx)
	logger.Info("helper listening", "addr", rt.addr, "engine", rt.engine.Status().Backend, "assets", appdir.Zapret2Dir(), "pid", os.Getpid())

	serveDone := make(chan error, 1)
	go func() { serveDone <- rt.server.Serve(ctx) }()

	changes <- svc.Status{State: svc.Running, Accepts: accepts}

	for {
		select {
		case err := <-serveDone:
			cancel()
			_ = rt.server.Close()
			if err != nil {
				logger.Error("helper server stopped", "error", err)
			} else {
				logger.Error("helper server exited unexpectedly")
			}
			changes <- svc.Status{State: svc.Stopped}
			return false, 1

		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				changes <- req.CurrentStatus

			case svc.Stop, svc.Shutdown:
				logger.Info("helper service stopping", "cmd", req.Cmd)
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				stopEngine(rt.engine, logger)
				select {
				case <-serveDone:
				case <-time.After(serverStopTimeout):
					logger.Warn("helper server did not stop in time")
				}
				_ = rt.server.Close()
				logger.Info("helper service stopped")
				changes <- svc.Status{State: svc.Stopped}
				return false, 0
			}
		}
	}
}

// stopEngine stops the engine best-effort while the service stops. The engine
// context was cancelled already, which kills winws2; Stop also releases the
// job/driver state cleanly.
func stopEngine(eng engine.Engine, logger *slog.Logger) {
	stopCtx, cancel := context.WithTimeout(context.Background(), engineStopTimeout)
	defer cancel()
	if err := eng.Stop(stopCtx); err != nil {
		logger.Warn("stop engine on service shutdown", "error", err)
	}
}

// openServiceLogger opens the append-only service log under the state dir.
func openServiceLogger() (*slog.Logger, func(), error) {
	if err := appdir.EnsureStateDir(); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(appdir.StateDir(), serviceLogName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}
	logger := slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return logger, func() { _ = file.Close() }, nil
}
