//go:build windows

package clean

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

// ProcessInfo identifies one live process so a marker PID can be matched to
// the program that actually owns it (a reused PID is not mistaken for mo).
type ProcessInfo struct {
	ImagePath string
	StartTime time.Time
}

// DefaultProcessInfo reads a process's image path and creation time.
func DefaultProcessInfo(pid int) (ProcessInfo, error) {
	if pid <= 0 {
		return ProcessInfo{}, errors.New("invalid pid")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ProcessInfo{}, err
	}
	defer windows.CloseHandle(h)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(h, &exitCode); err != nil {
		return ProcessInfo{}, err
	}
	if exitCode != 259 { // STILL_ACTIVE: a terminated process object is not running
		return ProcessInfo{}, errors.New("process has exited")
	}
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ProcessInfo{}, err
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return ProcessInfo{}, err
	}
	ns := creation.Nanoseconds()
	return ProcessInfo{
		ImagePath: windows.UTF16ToString(buf[:size]),
		StartTime: time.Unix(0, ns).UTC(),
	}, nil
}
