package helper

import (
	"context"
	"time"

	"github.com/maeneko/senboost/internal/helper/engine"
	"github.com/maeneko/senboost/internal/senawg"
)

const (
	// defaultVPNMonitorInterval is how often the monitor checks for a SenAWG
	// tunnel while the helper runs.
	defaultVPNMonitorInterval = time.Second
	// defaultVPNMonitorStopTimeout bounds one automatic engine stop so a slow
	// stop cannot block the monitor forever.
	defaultVPNMonitorStopTimeout = 8 * time.Second
)

// VPNMonitor watches for a SenAWG VPN tunnel coming up while the bypass engine
// is already running and stops the engine so the two do not fight over the
// same traffic. The engine itself refuses to start while SenAWG is active and
// the strategy probe aborts on SenAWG; this monitor only covers the "VPN
// turned on while the bypass is already on" case — including when the GUI is
// closed and the helper runs as the Windows service.
type VPNMonitor struct {
	// Engine is the bypass engine to stop.
	Engine engine.Engine
	// ProbeBusy reports whether a strategy probe currently owns the engine.
	// The probe has its own SenAWG abort path, so the monitor skips while it
	// runs to avoid racing that ownership. Nil means "never busy".
	ProbeBusy func() bool
	// Active reports whether a SenAWG VPN tunnel is currently up. Nil means
	// senawg.Running.
	Active func() bool
	// Interval is the poll period; zero means 1s.
	Interval time.Duration
	// StopTimeout bounds each Engine.Stop call; zero means 8s.
	StopTimeout time.Duration
	// OnStop, when set, is called once after the engine was stopped
	// successfully, with the status snapshot from before the stop.
	OnStop func(status engine.Status)
	// Log receives diagnostic text (stop failures and the successful stop
	// itself). Nil discards it.
	Log func(message string)
}

func (m *VPNMonitor) interval() time.Duration {
	if m.Interval > 0 {
		return m.Interval
	}
	return defaultVPNMonitorInterval
}

func (m *VPNMonitor) stopTimeout() time.Duration {
	if m.StopTimeout > 0 {
		return m.StopTimeout
	}
	return defaultVPNMonitorStopTimeout
}

func (m *VPNMonitor) vpnActive() bool {
	if m.Active != nil {
		return m.Active()
	}
	return senawg.Running()
}

func (m *VPNMonitor) logf(message string) {
	if m.Log != nil {
		m.Log(message)
	}
}

// Check runs one poll: when a SenAWG tunnel is active and the engine is
// exactly On, it stops the engine with a fresh timeout context and reports
// whether the stop succeeded. Engine states with nothing to stop (Off, Error,
// Starting, Stopping) are left alone; Starting is caught on the next tick
// once it is On. A failed or busy stop is retried on the next tick.
func (m *VPNMonitor) Check(ctx context.Context) bool {
	if m.Engine == nil {
		return false
	}
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	if m.ProbeBusy != nil && m.ProbeBusy() {
		return false
	}
	if !m.vpnActive() {
		return false
	}
	status := m.Engine.Status()
	if status.State != engine.StateOn {
		return false
	}

	// Not derived from the long-lived serve ctx: the stop has its own bound
	// and must also complete while the caller's ctx is being wound down.
	stopCtx, cancel := context.WithTimeout(context.Background(), m.stopTimeout())
	defer cancel()
	if err := m.Engine.Stop(stopCtx); err != nil {
		// ErrBusy means a start/stop transition is in flight; the engine will
		// be On again (or Off) by the next tick and the check repeats.
		m.logf("SenAWG VPN is active; stopping bypass failed: " + err.Error())
		return false
	}
	m.logf("SenAWG VPN is active; bypass stopped")
	if m.OnStop != nil {
		m.OnStop(status)
	}
	return true
}

// Run polls at Interval until ctx is cancelled. Checks are sequential on the
// calling goroutine, so ticks never overlap.
func (m *VPNMonitor) Run(ctx context.Context) {
	if m.Engine == nil {
		return
	}
	ticker := time.NewTicker(m.interval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Check(ctx)
		}
	}
}
