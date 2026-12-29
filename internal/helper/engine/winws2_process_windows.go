//go:build windows

package engine

import (
	"io"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

// winws2Process is a running winws2 child. proc stays open until wait reaps
// the exit code.
type winws2Process struct {
	pid  int
	proc windows.Handle
}

// winws2StartupInfo is STARTUPINFOEXW: the regular StartupInfo followed by a
// pointer to the process/thread attribute list.
type winws2StartupInfo struct {
	windows.StartupInfo
	attributeList *windows.ProcThreadAttributeList
}

// winws2InteractiveDesktop is the window station and desktop used for winws2
// when the helper runs as the Windows service. A service process lives on a
// non-interactive station; a child inheriting it dies before main with
// 0xC0000142 (STATUS_DLL_INIT_FAILED) because winws2 imports user32/shell32.
// The session's interactive station (session 0 for a service) lets USER32
// initialise, the same way zapret's own service works when winws2 itself is
// the service binary.
const winws2InteractiveDesktop = `winsta0\default`

// helperIsWindowsService reports whether this helper process was started by
// the Service Control Manager.
func helperIsWindowsService() bool {
	isService, err := svc.IsWindowsService()
	return err == nil && isService
}

// startWinws2 launches winws2.exe with stdin on NUL and stdout/stderr piped
// into out. When service is true the child is placed on the interactive
// window station of the current session.
func startWinws2(exe string, args []string, dir string, out io.Writer, service bool) (*winws2Process, error) {
	cmdLine := syscall.EscapeArg(exe)
	for _, arg := range args {
		cmdLine += " " + syscall.EscapeArg(arg)
	}
	cmdlinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		return nil, err
	}
	dirPtr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}

	inherit := windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	var outR, outW, errR, errW windows.Handle
	if err := windows.CreatePipe(&outR, &outW, &inherit, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&errR, &errW, &inherit, 0); err != nil {
		windows.CloseHandle(outR)
		windows.CloseHandle(outW)
		return nil, err
	}
	nul, err := windows.CreateFile(
		windows.StringToUTF16Ptr("NUL"),
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		&inherit,
		windows.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		windows.CloseHandle(outR)
		windows.CloseHandle(outW)
		windows.CloseHandle(errR)
		windows.CloseHandle(errW)
		return nil, err
	}

	// The parent's copies of the write ends are closed once the child owns
	// them, so the readers see EOF as soon as winws2 exits.
	defer windows.CloseHandle(outW)
	defer windows.CloseHandle(errW)
	defer windows.CloseHandle(nul)

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		windows.CloseHandle(outR)
		windows.CloseHandle(errR)
		return nil, err
	}
	defer attrList.Delete()

	handles := []windows.Handle{nul, outW, errW}
	if err := attrList.Update(
		windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST,
		unsafe.Pointer(&handles[0]),
		uintptr(len(handles))*unsafe.Sizeof(handles[0]),
	); err != nil {
		windows.CloseHandle(outR)
		windows.CloseHandle(errR)
		return nil, err
	}

	si := winws2StartupInfo{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	si.StdInput = nul
	si.StdOutput = outW
	si.StdErr = errW
	si.attributeList = attrList.List()
	if service {
		desktop, err := windows.UTF16PtrFromString(winws2InteractiveDesktop)
		if err != nil {
			windows.CloseHandle(outR)
			windows.CloseHandle(errR)
			return nil, err
		}
		si.Desktop = desktop
	}

	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT)
	var pi windows.ProcessInformation
	err = windows.CreateProcess(nil, cmdlinePtr, nil, nil, true, flags, nil, dirPtr, &si.StartupInfo, &pi)
	runtime.KeepAlive(handles)
	if err != nil {
		windows.CloseHandle(outR)
		windows.CloseHandle(errR)
		return nil, err
	}
	_ = windows.CloseHandle(pi.Thread)

	go pumpWinws2Pipe(outR, out)
	go pumpWinws2Pipe(errR, out)

	return &winws2Process{pid: int(pi.ProcessId), proc: pi.Process}, nil
}

func pumpWinws2Pipe(handle windows.Handle, out io.Writer) {
	file := os.NewFile(uintptr(handle), "winws2-pipe")
	defer file.Close()
	_, _ = io.Copy(out, file)
}
