//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"golang.org/x/sys/windows/svc"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/helper/setup"
	"github.com/maeneko/senboost/internal/logging"
)

const (
	// engineStopTimeout bounds the best-effort engine stop on shutdown.
	engineStopTimeout = 5 * time.Second
	// serverStopTimeout bounds the wait for the listener to wind down.
	serverStopTimeout = 5 * time.Second
)

// runService runs the helper as the SenBoostHelper Windows service. The SCM
// starts it as `senboost-helper service --engine=auto`. Logging was opened in
// run() before svc.Run, so the whole service session lands in
// <log dir>/helper.log (the SCM gives a service no console).
func runService(args []string, root *logging.Logger) error {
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
	return svc.Run(setup.ServiceName, &serviceHandler{opts: opts, logger: root.Logger})
}

type serviceHandler struct {
	opts   serveOptions
	logger *slog.Logger
}

// Execute implements svc.Handler.
func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (svcSpecificEC bool, exitCode uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown

	logger := h.logger
	if logger == nil {
		logger = slog.Default()
	}

	// A panic anywhere in the service handler must still log the stack and
	// leave the SCM with a definite stopped state and exit code 1.
	defer func() {
		if r := recover(); r != nil {
			logging.LogPanic("service", logger, r)
			select {
			case changes <- svc.Status{State: svc.Stopped}:
			default:
			}
			svcSpecificEC, exitCode = false, 1
		}
	}()

	changes <- svc.Status{State: svc.StartPending}

	logger.Info("helper service starting", "pid", os.Getpid(), "stateDir", appdir.StateDir(), "logFile", appdir.LogDir())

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
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logging.LogPanic("server", logger, r)
				serveDone <- fmt.Errorf("server panic: %v", r)
			}
		}()
		serveDone <- rt.server.Serve(ctx)
	}()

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
