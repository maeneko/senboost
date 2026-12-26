//go:build windows

package senawg

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// scan reports whether SenAWG's tunnel service exists and is running or
// starting. The service is registered by SenAWG's helper only for the life of
// a tunnel (see windowsTunnelServiceName).
//
// The query asks only for SC_MANAGER_CONNECT and SERVICE_QUERY_STATUS instead
// of going through svc/mgr: in golang.org/x/sys v0.48.0 mgr.Connect() asks
// for SC_MANAGER_ALL_ACCESS and mgr.OpenService() for SERVICE_ALL_ACCESS,
// which are denied to the non-elevated GUI that polls Running() for the
// conflict hint. Querying a service's state needs no administrator rights.
// Any failure (SCM unavailable, service missing, access denied) fails open.
func scan() bool {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(scm)

	name, err := windows.UTF16PtrFromString(windowsTunnelServiceName)
	if err != nil {
		return false
	}
	service, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(service)

	var status windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(service, &status); err != nil {
		return false
	}
	state := svc.State(status.CurrentState)
	return state == svc.Running || state == svc.StartPending
}
