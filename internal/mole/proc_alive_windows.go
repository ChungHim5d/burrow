//go:build windows

package mole

import "golang.org/x/sys/windows"

// ProcessAlive reports whether pid names a running process. It is used to
// tell a stale clean-run marker (Burrow ended while Mole was cleaning) from a
// clean that is still running.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}
