//go:build windows

package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/maeneko/senboost/internal/appdir"
	"github.com/maeneko/senboost/internal/contract"
)

const (
	// serviceWaitTimeout is how long setup waits for the SCM to report the
	// helper service running or stopped.
	serviceWaitTimeout = 15 * time.Second
	// servicePollInterval is the SCM polling cadence while a state change is
	// pending.
	servicePollInterval = 150 * time.Millisecond
	// serviceResetPeriod resets the failure counter after a day.
	serviceResetPeriod = 86400
)

// serviceStateName renders an SCM state for the installer log.
func serviceStateName(state svc.State) string {
	switch state {
	case svc.Stopped:
		return "Stopped"
	case svc.StartPending:
		return "StartPending"
	case svc.StopPending:
		return "StopPending"
	case svc.Running:
		return "Running"
	case svc.ContinuePending:
		return "ContinuePending"
	case svc.PausePending:
		return "PausePending"
	case svc.Paused:
		return "Paused"
	}
	return fmt.Sprintf("Unknown(%d)", uint32(state))
}

// serviceStartTypeName renders an SCM start type for the installer log.
func serviceStartTypeName(startType uint32) string {
	switch startType {
	case windows.SERVICE_AUTO_START:
		return "Automatic"
	case windows.SERVICE_DEMAND_START:
		return "Manual"
	case windows.SERVICE_DISABLED:
		return "Disabled"
	case windows.SERVICE_BOOT_START:
		return "Boot"
	case windows.SERVICE_SYSTEM_START:
		return "System"
	}
	return fmt.Sprintf("Unknown(%d)", startType)
}

// serviceLogState renders a one-line snapshot of the helper service for the
// installer log: existence, SCM state and start type.
func serviceLogState(m *mgr.Mgr) string {
	s, err := m.OpenService(ServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return "not installed"
		}
		return fmt.Sprintf("unavailable (%v)", err)
	}
	defer s.Close()
	parts := []string{"installed"}
	if status, queryErr := s.Query(); queryErr == nil {
		parts = append(parts, "state="+serviceStateName(status.State))
	} else {
		parts = append(parts, fmt.Sprintf("state=unknown(%v)", queryErr))
	}
	if cfg, cfgErr := s.Config(); cfgErr == nil {
		parts = append(parts, "startType="+serviceStartTypeName(cfg.StartType))
	} else {
		parts = append(parts, fmt.Sprintf("startType=unknown(%v)", cfgErr))
	}
	return strings.Join(parts, " ")
}

// writeServiceStub registers the real Windows service for helperPath and
// starts it. It returns the registered service name as the manifest's
// ServicePath with ServiceLive set while the service is running.
func writeServiceStub(_ string, helperPath string, log logFn) (path string, live bool, err error) {
	if serviceDisabled() {
		log("service: registration skipped (SENBOOST_SETUP_NO_SERVICE=1)")
		return "", false, nil
	}
	if err := registerHelperService(helperPath, log); err != nil {
		return "", false, err
	}
	log("service: registered name=%s live=true", ServiceName)
	return ServiceName, true, nil
}

// registerHelperService creates (or recreates) SenBoostHelper pointing at
// helperPath, configures restart-on-failure recovery and starts it.
func registerHelperService(helperPath string, log logFn) error {
	if log == nil {
		log = noLogf
	}
	log("service register: name=%s helper=%s args=%q startType=Automatic", ServiceName, helperPath, "service --engine=auto")

	// Record the desktop user's SID before the service starts: running as
	// LocalSystem, its pipe security descriptor otherwise only admits
	// SYSTEM and elevated administrators, not the medium-integrity GUI.
	if err := writePipeUserSID(); err != nil {
		log("service register: write pipe-user.sid failed: %v", err)
		return fmt.Errorf("write pipe user sid: %w", err)
	}
	log("service register: pipe-user.sid written (%s)", appdir.PipeUserSIDPath())

	m, err := mgr.Connect()
	if err != nil {
		log("service register: connect to service manager failed: %v", err)
		return fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()
	log("service register: before=%s", serviceLogState(m))

	// Uninstall/reinstall deletes the old registration; the SCM keeps a
	// deleted service "marked for delete" until its last handle closes, so
	// retry creation briefly instead of failing the install.
	deadline := time.Now().Add(serviceWaitTimeout)
	var s *mgr.Service
	retries := 0
	for {
		s, err = m.CreateService(ServiceName, helperPath, mgr.Config{
			DisplayName:  "SenBoost Helper",
			Description:  "Привилегированный помощник SenBoost",
			StartType:    mgr.StartAutomatic,
			ErrorControl: mgr.ErrorNormal,
		}, "service", "--engine=auto")
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) || time.Now().After(deadline) {
			log("service register: CreateService failed: %v", err)
			return fmt.Errorf("create service %s: %w", ServiceName, err)
		}
		retries++
		if retries == 1 {
			log("service register: old service still marked for delete, retrying")
		}
		time.Sleep(servicePollInterval)
	}
	defer s.Close()
	log("service register: CreateService ok (displayName=%q, retries=%d)", "SenBoost Helper", retries)

	// Restart the bypass after a crash: 5s, 10s, then give up until the next
	// failure reset. Recovery is a nicety, never a reason to fail setup.
	if recoveryErr := s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.NoAction},
	}, serviceResetPeriod); recoveryErr != nil {
		log("service register: SetRecoveryActions failed (ignored): %v", recoveryErr)
	} else {
		log("service register: recovery set (restart 5s, restart 10s, no-action; reset=%ds)", serviceResetPeriod)
	}
	if recoveryErr := s.SetRecoveryActionsOnNonCrashFailures(true); recoveryErr != nil {
		log("service register: SetRecoveryActionsOnNonCrashFailures failed (ignored): %v", recoveryErr)
	}

	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		log("service register: Start failed: %v", err)
		return fmt.Errorf("start service %s: %w", ServiceName, err)
	}
	if err := waitForServiceState(s, svc.Running, serviceWaitTimeout); err != nil {
		log("service register: start wait failed: %v", err)
		return fmt.Errorf("service %s did not reach running: %w", ServiceName, err)
	}
	log("service register: started, after=%s", serviceLogState(m))
	return nil
}

// writePipeUserSID stores the installing user's SID where the helper service
// reads it to extend its named pipe ACL to that desktop user. The setup helper
// runs elevated, but an elevated token keeps the invoking user as token user,
// so this is the account the GUI runs as.
func writePipeUserSID() error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if user.User.Sid == nil {
		return errors.New("current token has no user SID")
	}
	sid := user.User.Sid.String()
	if sid == "" {
		return errors.New("current token user has no SID")
	}
	if err := appdir.EnsureStateDir(); err != nil {
		return err
	}
	return writeAtomic(appdir.PipeUserSIDPath(), []byte(sid+"\n"), 0o600)
}

// unregisterService stops and deletes the helper service. A missing or
// already-deleted service is not an error: install and remove must both work
// on a machine where the service was never registered.
func unregisterService(_ string, log logFn) error {
	if log == nil {
		log = noLogf
	}
	if serviceDisabled() {
		log("service unregister: skipped (SENBOOST_SETUP_NO_SERVICE=1)")
		return nil
	}
	m, err := mgr.Connect()
	if err != nil {
		log("service unregister: connect to service manager failed: %v", err)
		return fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()
	before := serviceLogState(m)
	log("service unregister: name=%s before=%s", ServiceName, before)

	s, err := m.OpenService(ServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			log("service unregister: not installed (nothing to stop or delete)")
			return nil
		}
		log("service unregister: open failed: %v", err)
		return fmt.Errorf("open service %s: %w", ServiceName, err)
	}
	defer s.Close()

	status, err := s.Query()
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			log("service unregister: already marked for delete")
			return nil
		}
		log("service unregister: query failed: %v", err)
		return fmt.Errorf("query service %s: %w", ServiceName, err)
	}
	if status.State != svc.Stopped {
		// The executable lives in the install target: wait for the process to
		// exit before the caller replaces or deletes its files.
		log("service unregister: stopping service (was %s)", serviceStateName(status.State))
		if err := stopService(s, serviceWaitTimeout, log); err != nil {
			log("service unregister: stop failed: %v", err)
			return fmt.Errorf("stop service %s: %w", ServiceName, err)
		}
	} else {
		log("service unregister: service already Stopped (no-op)")
	}
	if err := s.Delete(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		log("service unregister: delete failed: %v", err)
		return fmt.Errorf("delete service %s: %w", ServiceName, err)
	}
	log("service unregister: deleted (after=%s)", serviceLogState(m))
	return nil
}

// StartInstalledService starts the registered helper service if it exists and
// waits until the SCM reports it running. It returns ErrServiceNotInstalled
// when the service is not registered, letting the caller fall back to a plain
// helper process.
func StartInstalledService() error {
	if serviceDisabled() {
		return ErrServiceNotInstalled
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(ServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return ErrServiceNotInstalled
		}
		return fmt.Errorf("open service %s: %w", ServiceName, err)
	}
	defer s.Close()

	return startService(s, noLogf)
}

// EnableService turns the registered helper service back on: its SCM start
// type becomes automatic and it is started if stopped, waiting until it runs.
// The registration itself (binary path, service DACL) is left untouched; a
// missing service is ErrServiceMissing («Служба не установлена»). App files,
// shortcuts and config are not touched.
func EnableService(target string, rep *Reporter) error {
	log := reporterLog(rep)
	if serviceDisabled() {
		log("service enable: skipped (SENBOOST_SETUP_NO_SERVICE=1)")
		return nil
	}
	target = serviceTarget(target)
	log("service enable: name=%s target=%s", ServiceName, target)
	m, err := mgr.Connect()
	if err != nil {
		log("service enable: connect to service manager failed: %v", err)
		return fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()
	log("service enable: before=%s", serviceLogState(m))

	s, err := openHelperService(m)
	if err != nil {
		log("service enable: %v", err)
		return err
	}
	defer s.Close()

	if err := setServiceStartType(s, windows.SERVICE_AUTO_START); err != nil {
		log("service enable: set startType Automatic failed: %v", err)
		return fmt.Errorf("enable service %s: %w", ServiceName, err)
	}
	log("service enable: startType set to Automatic")
	if err := startService(s, log); err != nil {
		log("service enable: start failed: %v", err)
		return err
	}
	log("service enable: after=%s", serviceLogState(m))
	if err := updateManifestService(target, func(manifest *Manifest) {
		manifest.ServicePath = ServiceName
		manifest.ServiceLive = true
	}); err != nil {
		log("service enable: manifest update failed: %v", err)
		return err
	}
	log("service enable: manifest updated (serviceLive=true)")
	return nil
}

// DisableService turns the registered helper service off without removing it:
// the running service is stopped and awaited, then its SCM start type becomes
// disabled so Windows does not start it at boot. The registration stays so
// EnableService can turn it on again; app files, shortcuts and config are not
// touched.
func DisableService(target string, rep *Reporter) error {
	log := reporterLog(rep)
	if serviceDisabled() {
		log("service disable: skipped (SENBOOST_SETUP_NO_SERVICE=1)")
		return nil
	}
	target = serviceTarget(target)
	log("service disable: name=%s target=%s", ServiceName, target)
	m, err := mgr.Connect()
	if err != nil {
		log("service disable: connect to service manager failed: %v", err)
		return fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()
	log("service disable: before=%s", serviceLogState(m))

	s, err := openHelperService(m)
	if err != nil {
		log("service disable: %v", err)
		return err
	}
	defer s.Close()

	status, err := s.Query()
	if err != nil {
		log("service disable: query failed: %v", err)
		return fmt.Errorf("query service %s: %w", ServiceName, err)
	}
	if status.State != svc.Stopped {
		log("service disable: stopping service (was %s)", serviceStateName(status.State))
		if err := stopService(s, serviceWaitTimeout, log); err != nil {
			log("service disable: stop failed: %v", err)
			return fmt.Errorf("stop service %s: %w", ServiceName, err)
		}
	} else {
		log("service disable: service already Stopped (no-op)")
	}
	if err := setServiceStartType(s, windows.SERVICE_DISABLED); err != nil {
		log("service disable: set startType Disabled failed: %v", err)
		return fmt.Errorf("disable service %s: %w", ServiceName, err)
	}
	log("service disable: startType set to Disabled, after=%s", serviceLogState(m))
	if err := updateManifestService(target, func(manifest *Manifest) {
		manifest.ServiceLive = false
	}); err != nil {
		log("service disable: manifest update failed: %v", err)
		return err
	}
	log("service disable: manifest updated (serviceLive=false)")
	return nil
}

// openHelperService opens the registered helper service for the operations
// that change it. A missing (or already deleted) service becomes
// ErrServiceMissing so callers can report «Служба не установлена».
func openHelperService(m *mgr.Mgr) (*mgr.Service, error) {
	s, err := m.OpenService(ServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return nil, ErrServiceMissing
		}
		return nil, fmt.Errorf("open service %s: %w", ServiceName, err)
	}
	return s, nil
}

// setServiceStartType changes only the SCM start type (automatic / disabled)
// of the service; binary path, error control, dependencies, description and
// security descriptor are passed as SERVICE_NO_CHANGE.
func setServiceStartType(s *mgr.Service, startType uint32) error {
	return windows.ChangeServiceConfig(s.Handle,
		windows.SERVICE_NO_CHANGE, startType, windows.SERVICE_NO_CHANGE,
		nil, nil, nil, nil, nil, nil, nil)
}

// startService starts the service unless it is already running (or starting)
// and waits until the SCM reports it running.
func startService(s *mgr.Service, log logFn) error {
	if log == nil {
		log = noLogf
	}
	status, err := s.Query()
	if err != nil {
		return fmt.Errorf("query service %s: %w", ServiceName, err)
	}
	if status.State == svc.Running {
		log("service start: already Running (no-op)")
		return nil
	}
	if status.State != svc.StartPending {
		// A service that is still stopping refuses the start control; wait
		// until it is stopped before starting it again.
		if status.State != svc.Stopped {
			log("service start: waiting for %s to settle to Stopped before starting", serviceStateName(status.State))
			if err := waitForServiceState(s, svc.Stopped, serviceWaitTimeout); err != nil {
				return fmt.Errorf("wait for service %s to stop: %w", ServiceName, err)
			}
		}
		log("service start: start requested (was %s)", serviceStateName(status.State))
		if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
			return fmt.Errorf("start service %s: %w", ServiceName, err)
		}
	} else {
		log("service start: already StartPending (waiting)")
	}
	if err := waitForServiceState(s, svc.Running, serviceWaitTimeout); err != nil {
		log("service start: did not reach Running: %v", err)
		return fmt.Errorf("service %s did not reach running: %w", ServiceName, err)
	}
	log("service start: state=Running")
	return nil
}

// ServiceInstalled reports whether the helper service is registered with
// the SCM. It uses the low-privilege query rights a plain `sc query` needs, so
// a non-elevated caller sees the real state; any failure means false.
func ServiceInstalled() bool {
	if serviceDisabled() {
		return false
	}
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(scm)
	name, err := windows.UTF16PtrFromString(contract.HelperServiceName)
	if err != nil {
		return false
	}
	h, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	_ = windows.CloseServiceHandle(h)
	return true
}

// InstallService (re)registers ONLY the helper service for an existing
// installation: it reads <target>/install.json, stops/deletes any current
// service, records the installing user's SID for the pipe ACL and registers +
// starts the service with the manifest's helper path. No files, shortcuts,
// assets or config are touched.
func InstallService(target string, rep *Reporter) error {
	log := reporterLog(rep)
	if serviceDisabled() {
		log("service install: skipped (SENBOOST_SETUP_NO_SERVICE=1)")
		return nil
	}
	target = serviceTarget(target)
	log("service install: name=%s target=%s", ServiceName, target)
	manifest, err := readManifest(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log("service install: manifest not found in %s", target)
			return fmt.Errorf("приложение не установлено: %s не найден", filepath.Join(target, ManifestName))
		}
		log("service install: read manifest failed: %v", err)
		return err
	}
	if manifest.HelperPath == "" {
		log("service install: manifest has no helperPath")
		return errors.New("helper не найден в описании установки")
	}
	if info, statErr := os.Stat(manifest.HelperPath); statErr != nil || info.IsDir() {
		log("service install: helper binary missing at %s (%v)", manifest.HelperPath, statErr)
		return fmt.Errorf("helper не найден: %s", manifest.HelperPath)
	}
	log("service install: manifest helperPath=%s version=%s", manifest.HelperPath, manifest.Version)
	if err := unregisterService(target, log); err != nil {
		return fmt.Errorf("stop helper service: %w", err)
	}
	if err := registerHelperService(manifest.HelperPath, log); err != nil {
		return err
	}
	manifest.ServicePath = ServiceName
	manifest.ServiceLive = true
	if err := writeManifest(target, manifest); err != nil {
		log("service install: manifest update failed: %v", err)
		return err
	}
	log("service install: manifest updated (serviceLive=true)")
	return nil
}

// RemoveService unregisters ONLY the helper service: it stops and deletes the
// SCM registration (tolerating a missing service), removes the pipe ACL SID
// file and flips the manifest's service fields. App files, shortcuts and user
// config stay. It works without a target manifest: the service is found by
// its fixed name.
func RemoveService(target string, rep *Reporter) error {
	log := reporterLog(rep)
	if serviceDisabled() {
		log("service remove: skipped (SENBOOST_SETUP_NO_SERVICE=1)")
		return nil
	}
	target = serviceTarget(target)
	log("service remove: name=%s target=%s", ServiceName, target)
	if err := unregisterService(target, log); err != nil {
		return err
	}
	// Only the SID file belongs to the service; engine.json and UI settings
	// in the same state dir stay.
	if err := os.Remove(appdir.PipeUserSIDPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		log("service remove: delete pipe-user.sid failed: %v", err)
		return fmt.Errorf("remove pipe user sid: %w", err)
	}
	log("service remove: pipe-user.sid removed (if present)")
	manifest, err := readManifest(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log("service remove: no manifest in %s (nothing else to update)", target)
			return nil
		}
		log("service remove: read manifest failed: %v", err)
		return err
	}
	if manifest.ServicePath == "" && !manifest.ServiceLive {
		log("service remove: manifest already has no service fields")
		return nil
	}
	manifest.ServicePath = ""
	manifest.ServiceLive = false
	if err := writeManifest(target, manifest); err != nil {
		log("service remove: manifest update failed: %v", err)
		return err
	}
	log("service remove: manifest updated (servicePath empty, serviceLive=false)")
	return nil
}

// stopService asks the SCM to stop the service and waits until it reports
// stopped. The stop control is only sent while the service is running: a
// service still settling from StartPending refuses it, so the request is
// retried once it reaches Running.
func stopService(s *mgr.Service, timeout time.Duration, log logFn) error {
	if log == nil {
		log = noLogf
	}
	deadline := time.Now().Add(timeout)
	lastState := svc.State(0)
	haveState := false
	var lastErr error
	stopSent := false
	for {
		status, err := s.Query()
		if err == nil {
			lastState = status.State
			haveState = true
			if status.State == svc.Stopped {
				log("service stop: state=Stopped")
				return nil
			}
			if status.State == svc.Running {
				if _, cerr := s.Control(svc.Stop); cerr != nil && !errors.Is(cerr, windows.ERROR_SERVICE_NOT_ACTIVE) {
					lastErr = cerr
				} else if !stopSent {
					stopSent = true
					log("service stop: stop control sent")
				}
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			log("service stop: timeout after %s (last state=%s)", timeout, serviceStateName(lastState))
			if haveState {
				return fmt.Errorf("service state is %d, want %d", lastState, svc.Stopped)
			}
			return lastErr
		}
		time.Sleep(servicePollInterval)
	}
}

// waitForServiceState polls the SCM until the service reaches want.
func waitForServiceState(s *mgr.Service, want svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	last := svc.State(0)
	haveStatus := false
	var lastErr error
	for {
		status, err := s.Query()
		if err == nil {
			last = status.State
			haveStatus = true
			if status.State == want {
				return nil
			}
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if haveStatus {
				return fmt.Errorf("service state is %d, want %d", last, want)
			}
			return lastErr
		}
		time.Sleep(servicePollInterval)
	}
}
