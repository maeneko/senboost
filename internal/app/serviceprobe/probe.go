// Package serviceprobe reports the state of the Windows helper service
// without requiring elevation. It is shared by the GUI settings snapshot
// (internal/app/services) and the helper client, which must not spawn a
// console helper while the SCM service owns the helper pipe.
//
// The probe uses the low-privilege SCM reads of `sc query` / `sc qc`: the GUI
// runs at medium integrity, where mgr.Connect (SC_MANAGER_ALL_ACCESS) is
// denied. Outside Windows Probe reports no service at all.
package serviceprobe

// State is the semantic state of the SCM service.
type State int

const (
	// StateUnknown means the state could not be read (query failed).
	StateUnknown State = iota
	StateStopped
	StateStartPending
	StateStopPending
	StateRunning
	StateContinuePending
	StatePausePending
	StatePaused
)

// StartType is the configured SCM start type of the service.
type StartType int

const (
	// StartTypeUnknown means the start type could not be read.
	StartTypeUnknown StartType = iota
	StartTypeBoot
	StartTypeSystem
	StartTypeAuto
	StartTypeManual
	StartTypeDisabled
)

// Snapshot is one point-in-time view of a named SCM service.
type Snapshot struct {
	// Installed is true when the service is registered with the SCM.
	Installed bool
	// State is the service's current SCM state (StateUnknown on query failure).
	State State
	// StartType is the configured start type (StartTypeUnknown on failure).
	StartType StartType
}

// ServiceState derives the settings-screen triple from the snapshot: whether
// the service is registered, currently running and set to start automatically
// at boot (delayed-auto is still SERVICE_AUTO_START).
func (s Snapshot) ServiceState() (installed, running, autoStart bool) {
	return s.Installed, s.State == StateRunning, s.StartType == StartTypeAuto
}

// ShouldBlockSpawn reports whether spawning a console helper would race the
// Windows helper service for the helper pipe and must therefore be skipped.
//
// It blocks while the service is running, starting, continuing, pausing,
// paused, or still stopping (a service process owns or is about to own the
// pipe), and while it is stopped with an automatic start type: the SCM may be
// (re)starting it at boot, after a crash recovery restart or after the GUI's
// own auto-start tick. Racing it spawns an elevated console helper that cannot
// bind the pipe, fails, and every logged-in GUI could add one more.
//
// It allows the console fallback when the service is not installed, when its
// start type is disabled (the user turned the service off in Settings) or any
// other non-automatic start type while it is stopped (nothing will auto-start
// it), and when the state or start type could not be read (failure must never
// break a non-service setup).
func ShouldBlockSpawn(s Snapshot) bool {
	if !s.Installed {
		return false
	}
	switch s.State {
	case StateRunning, StateStartPending, StateStopPending,
		StateContinuePending, StatePausePending, StatePaused:
		return true
	case StateStopped:
		return s.StartType == StartTypeAuto
	default:
		// StateUnknown: the state query failed; keep the existing fallback.
		return false
	}
}
