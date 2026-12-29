package serviceprobe

import (
	"runtime"
	"testing"
)

func TestShouldBlockSpawn(t *testing.T) {
	tests := []struct {
		name string
		snap Snapshot
		want bool
	}{
		{"not installed", Snapshot{}, false},
		{"not installed with running bits", Snapshot{Installed: false, State: StateRunning, StartType: StartTypeAuto}, false},

		{"running manual", Snapshot{Installed: true, State: StateRunning, StartType: StartTypeManual}, true},
		{"running auto", Snapshot{Installed: true, State: StateRunning, StartType: StartTypeAuto}, true},
		// A disabled service cannot be running normally, but if it is, the
		// service process still owns the pipe.
		{"running disabled", Snapshot{Installed: true, State: StateRunning, StartType: StartTypeDisabled}, true},
		{"start pending", Snapshot{Installed: true, State: StateStartPending, StartType: StartTypeAuto}, true},
		{"continue pending", Snapshot{Installed: true, State: StateContinuePending, StartType: StartTypeAuto}, true},
		{"pause pending", Snapshot{Installed: true, State: StatePausePending, StartType: StartTypeAuto}, true},
		{"paused", Snapshot{Installed: true, State: StatePaused, StartType: StartTypeAuto}, true},
		// Still stopping: the service process is exiting and holds the pipe.
		{"stop pending manual", Snapshot{Installed: true, State: StateStopPending, StartType: StartTypeManual}, true},
		{"stop pending disabled", Snapshot{Installed: true, State: StateStopPending, StartType: StartTypeDisabled}, true},

		{"stopped auto", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeAuto}, true},
		{"stopped disabled", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeDisabled}, false},
		{"stopped manual", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeManual}, false},
		{"stopped boot", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeBoot}, false},
		{"stopped system", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeSystem}, false},
		{"stopped unknown start type", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeUnknown}, false},

		// Query failures keep the existing fallback: never block on unknown.
		{"unknown state auto", Snapshot{Installed: true, State: StateUnknown, StartType: StartTypeAuto}, false},
		{"unknown state unknown start", Snapshot{Installed: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShouldBlockSpawn(tt.snap); got != tt.want {
				t.Fatalf("ShouldBlockSpawn(%+v) = %v, want %v", tt.snap, got, tt.want)
			}
		})
	}
}

func TestSnapshotServiceState(t *testing.T) {
	tests := []struct {
		name      string
		snap      Snapshot
		installed bool
		running   bool
		autoStart bool
	}{
		{"not installed", Snapshot{}, false, false, false},
		{"running auto", Snapshot{Installed: true, State: StateRunning, StartType: StartTypeAuto}, true, true, true},
		{"running manual", Snapshot{Installed: true, State: StateRunning, StartType: StartTypeManual}, true, true, false},
		{"stopped disabled", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeDisabled}, true, false, false},
		{"stopped auto", Snapshot{Installed: true, State: StateStopped, StartType: StartTypeAuto}, true, false, true},
		{"start pending auto", Snapshot{Installed: true, State: StateStartPending, StartType: StartTypeAuto}, true, false, true},
		// State and start type queries fail independently.
		{"state query failed but auto", Snapshot{Installed: true, State: StateUnknown, StartType: StartTypeAuto}, true, false, true},
		{"start query failed while running", Snapshot{Installed: true, State: StateRunning, StartType: StartTypeUnknown}, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installed, running, autoStart := tt.snap.ServiceState()
			if installed != tt.installed || running != tt.running || autoStart != tt.autoStart {
				t.Fatalf("ServiceState(%+v) = (%v, %v, %v), want (%v, %v, %v)",
					tt.snap, installed, running, autoStart, tt.installed, tt.running, tt.autoStart)
			}
		})
	}
}

func TestProbeWithoutSCM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows SCM probe")
	}
	if snap := Probe("SenBoostHelper"); snap != (Snapshot{}) {
		t.Fatalf("Probe() on %s = %+v, want zero snapshot", runtime.GOOS, snap)
	}
}
