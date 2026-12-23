//go:build windows

package uninstall

import "golang.org/x/sys/windows"

// realLongPathName expands 8.3 short names (e.g. RUNDLL~1.EXE, PROGRA~1) with
// GetLongPathNameW. It returns p unchanged when the path does not exist or the
// call fails.
func realLongPathName(p string) string {
	src, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, 1024)
	for i := 0; i < 2; i++ {
		n, err := windows.GetLongPathName(src, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 {
			return p
		}
		if int(n) < len(buf) {
			return windows.UTF16ToString(buf[:n])
		}
		buf = make([]uint16, n+1)
	}
	return p
}
