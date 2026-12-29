//go:build windows

package setup

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// cleanupBypassProcesses terminates winws / WinDivert / senboost-helper
// processes other than this elevated setup helper and stops the WinDivert
// driver service, so updates and removals can replace the engine files and
// no bypass stays active while the installation changes. log receives the
// detail lines for the installer log.
func cleanupBypassProcesses(log logFn) error {
	return runBypassCleanup(cleanupEnv{
		selfPID: uint32(os.Getpid()),
		list:    listProcessEntries,
		kill:    terminateProcess,
		service: func() error { return stopWinDivertServices(log) },
		log:     log,
	})
}

func listProcessEntries() ([]processEntry, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, err
	}
	var entries []processEntry
	for {
		entries = append(entries, processEntry{
			PID:  entry.ProcessID,
			Name: windows.UTF16ToString(entry.ExeFile[:]),
		})
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			break
		}
	}
	return entries, nil
}

func terminateProcess(pid uint32) error {
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 1); err != nil {
		return err
	}
	_, _ = windows.WaitForSingleObject(handle, 2000)
	return nil
}

// stopWinDivertServices stops and deletes every WinDivert* driver service.
// Deleting it matters for updates: the next engine start installs the new
// driver instead of reusing the previously registered one. Errors are
// returned because a loaded driver keeps WinDivert64.sys locked.
func stopWinDivertServices(log logFn) error {
	if log == nil {
		log = noLogf
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()

	names, err := listDriverServices(m)
	if err != nil {
		log("windivert services: list drivers failed: %v", err)
		return err
	}
	var firstErr error
	matched := 0
	stopped := 0
	for _, name := range names {
		if !isWinDivertServiceName(name) {
			continue
		}
		matched++
		if err := stopAndDeleteService(m, name); err != nil {
			log("windivert service %s: stop/delete failed: %v", name, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", name, err)
			}
			continue
		}
		stopped++
		log("windivert service %s: stopped and deleted", name)
	}
	log("windivert services: found=%d stopped=%d", matched, stopped)
	return firstErr
}

// listDriverServices enumerates kernel and file-system drivers.
// mgr.ListServices asks for SERVICE_WIN32 only, so it never returns
// WinDivert, which is a kernel driver service (SERVICE_KERNEL_DRIVER).
func listDriverServices(m *mgr.Mgr) ([]string, error) {
	var bytesNeeded, returned uint32
	var buf []byte
	for {
		var p *byte
		if len(buf) > 0 {
			p = &buf[0]
		}
		err := windows.EnumServicesStatusEx(m.Handle, windows.SC_ENUM_PROCESS_INFO,
			windows.SERVICE_DRIVER, windows.SERVICE_STATE_ALL,
			p, uint32(len(buf)), &bytesNeeded, &returned, nil, nil)
		if err == nil {
			break
		}
		if err != syscall.ERROR_MORE_DATA {
			return nil, err
		}
		if bytesNeeded <= uint32(len(buf)) {
			return nil, err
		}
		buf = make([]byte, bytesNeeded)
	}
	if returned == 0 {
		return nil, nil
	}
	entries := unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), int(returned))
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, windows.UTF16PtrToString(entry.ServiceName))
	}
	return names, nil
}

// stopAndDeleteService stops a driver and waits until the SCM reports it
// stopped, retrying Delete because the driver may still be unloading.
func stopAndDeleteService(m *mgr.Mgr, name string) error {
	service, err := m.OpenService(name)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return nil
		}
		return fmt.Errorf("open: %w", err)
	}
	defer service.Close()

	_, _ = service.Control(svc.Stop)
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for {
		status, queryErr := service.Query()
		if queryErr == nil && status.State == svc.Stopped {
			deleteErr := service.Delete()
			if deleteErr == nil || errors.Is(deleteErr, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
				return nil
			}
			lastErr = deleteErr
		} else if queryErr != nil {
			lastErr = queryErr
		}
		if time.Now().After(deadline) {
			if lastErr == nil {
				lastErr = errors.New("driver did not stop")
			}
			return fmt.Errorf("stop/delete: %w", lastErr)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
