//go:build windows

package uninstall

import (
	"errors"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// shellExecuteInfo mirrors SHELLEXECUTEINFOW (shellapi.h).
type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

const (
	seeMaskNoCloseProcess = 0x00000040
	swShowNormal          = 1
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

// ShellLauncher starts an uninstaller or URL through ShellExecuteExW with the
// default "open" verb. Windows shows the vendor uninstaller's own UAC prompt
// if its manifest requires one; Burrow never asks for administrator rights
// and never elevates itself. SEE_MASK_NOCLOSEPROCESS keeps the process handle
// so Burrow can read the exit code (the exit code is only a hint).
type ShellLauncher struct{}

// NewShellLauncher returns the real launcher.
func NewShellLauncher() *ShellLauncher { return &ShellLauncher{} }

// LaunchExe starts exe with args (passed as lpParameters built with QuoteArgs,
// never through a shell).
func (ShellLauncher) LaunchExe(exe string, args []string) (Process, error) {
	exePtr, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return nil, err
	}
	var paramsPtr *uint16
	if len(args) > 0 {
		paramsPtr, err = windows.UTF16PtrFromString(QuoteArgs(args))
		if err != nil {
			return nil, err
		}
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return nil, err
	}
	sei := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       exePtr,
		lpParameters: paramsPtr,
		lpDirectory:  dirPtr,
		nShow:        swShowNormal,
	}
	sei.cbSize = uint32(unsafe.Sizeof(sei))
	r1, _, e1 := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		if errno, ok := e1.(syscall.Errno); ok && errno == ExitDeclined {
			return nil, ErrAdminDeclined
		}
		if e1 != nil && e1 != syscall.Errno(0) {
			return nil, e1
		}
		return nil, errors.New("ShellExecuteEx failed")
	}
	if sei.hProcess == 0 {
		return nil, errors.New("Windows started the uninstaller but Burrow could not keep track of it")
	}
	pid := 0
	if id, perr := windows.GetProcessId(sei.hProcess); perr == nil {
		pid = int(id)
	}
	return &shellProcess{h: sei.hProcess, pid: pid}, nil
}

// OpenURL opens a URL (Steam's uninstall link or Windows' Installed apps
// page) with ShellExecuteEx's default "open" verb.
func (ShellLauncher) OpenURL(url string) error {
	urlPtr, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	sei := shellExecuteInfo{
		fMask:  seeMaskNoCloseProcess,
		lpVerb: verbPtr,
		lpFile: urlPtr,
		nShow:  swShowNormal,
	}
	sei.cbSize = uint32(unsafe.Sizeof(sei))
	r1, _, e1 := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		if errno, ok := e1.(syscall.Errno); ok && errno == ExitDeclined {
			return ErrAdminDeclined
		}
		if e1 != nil && e1 != syscall.Errno(0) {
			return e1
		}
		return errors.New("ShellExecuteEx failed")
	}
	if sei.hProcess != 0 {
		_ = windows.CloseHandle(sei.hProcess)
	}
	return nil
}

type shellProcess struct {
	h   windows.Handle
	pid int
}

func (p *shellProcess) Pid() int { return p.pid }

func (p *shellProcess) Wait() (int, error) {
	_, werr := windows.WaitForSingleObject(p.h, 0xFFFFFFFF)
	var code uint32
	gerr := windows.GetExitCodeProcess(p.h, &code)
	_ = windows.CloseHandle(p.h)
	p.h = 0
	if gerr != nil {
		return 0, gerr
	}
	if werr != nil {
		return int(code), werr
	}
	return int(code), nil
}
