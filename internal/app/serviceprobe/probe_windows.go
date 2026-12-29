//go:build windows

package serviceprobe

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Probe reads the state and start type of the named SCM service using the
// low-privilege access a medium-integrity process has. Any failure degrades
// gracefully: an unreadable service reports Installed=false, an unreadable
// state StateUnknown and an unreadable start type StartTypeUnknown.
func Probe(name string) Snapshot {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return Snapshot{}
	}
	defer windows.CloseServiceHandle(scm)

	serviceName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return Snapshot{}
	}

	// Ask for status and config together. The service's own DACL may deny
	// SERVICE_QUERY_CONFIG to a medium-integrity caller while status queries
	// are still allowed; the service exists either way, so retry status-only
	// and take the start type from the registry instead.
	h, err := windows.OpenService(scm, serviceName, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	configAccess := err == nil
	if err != nil {
		h, err = windows.OpenService(scm, serviceName, windows.SERVICE_QUERY_STATUS)
		if err != nil {
			return Snapshot{}
		}
	}
	defer windows.CloseServiceHandle(h)

	snap := Snapshot{Installed: true}
	if state, ok := queryState(h); ok {
		snap.State = state
	}
	if configAccess {
		snap.StartType = queryStartType(h, name)
	} else {
		snap.StartType = registryStartType(name)
	}
	return snap
}

// queryState reads the current SCM state via QueryServiceStatusEx.
func queryState(h windows.Handle) (State, bool) {
	var status windows.SERVICE_STATUS_PROCESS
	var needed uint32
	err := windows.QueryServiceStatusEx(h, windows.SC_STATUS_PROCESS_INFO,
		(*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &needed)
	if err != nil {
		return StateUnknown, false
	}
	return mapState(status.CurrentState)
}

// mapState converts a raw SCM dwCurrentState value into a State.
func mapState(raw uint32) (State, bool) {
	switch raw {
	case windows.SERVICE_STOPPED:
		return StateStopped, true
	case windows.SERVICE_START_PENDING:
		return StateStartPending, true
	case windows.SERVICE_STOP_PENDING:
		return StateStopPending, true
	case windows.SERVICE_RUNNING:
		return StateRunning, true
	case windows.SERVICE_CONTINUE_PENDING:
		return StateContinuePending, true
	case windows.SERVICE_PAUSE_PENDING:
		return StatePausePending, true
	case windows.SERVICE_PAUSED:
		return StatePaused, true
	}
	return StateUnknown, false
}

// queryStartType reads the start type via QueryServiceConfig with the
// standard two-call buffer sizing: the first call asks for the size of the
// variable-length buffers, the second fills the config. A failed config query
// falls back to the registry.
func queryStartType(h windows.Handle, name string) StartType {
	var needed uint32
	err := windows.QueryServiceConfig(h, nil, 0, &needed)
	if err != nil && !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
		return registryStartType(name)
	}
	const headerSize = uint32(unsafe.Sizeof(windows.QUERY_SERVICE_CONFIG{}))
	if needed < headerSize {
		needed = headerSize
	}
	buf := make([]byte, needed)
	cfg := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buf[0]))
	if err := windows.QueryServiceConfig(h, cfg, needed, &needed); err != nil {
		return registryStartType(name)
	}
	return mapStartType(cfg.StartType)
}

// mapStartType converts a raw SCM dwStartType value into a StartType.
func mapStartType(raw uint32) StartType {
	switch raw {
	case windows.SERVICE_BOOT_START:
		return StartTypeBoot
	case windows.SERVICE_SYSTEM_START:
		return StartTypeSystem
	case windows.SERVICE_AUTO_START:
		return StartTypeAuto
	case windows.SERVICE_DEMAND_START:
		return StartTypeManual
	case windows.SERVICE_DISABLED:
		return StartTypeDisabled
	}
	return StartTypeUnknown
}

// registryStartType is the fallback for the start type: the Services registry
// key is readable by standard users while SERVICE_QUERY_CONFIG is often not,
// and its Start value stores the same dwStartType (2 = automatic, delayed-auto
// included).
func registryStartType(name string) StartType {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SYSTEM\CurrentControlSet\Services\`+name, registry.QUERY_VALUE)
	if err != nil {
		return StartTypeUnknown
	}
	defer key.Close()
	start, _, err := key.GetIntegerValue("Start")
	if err != nil {
		return StartTypeUnknown
	}
	return mapStartType(uint32(start))
}
