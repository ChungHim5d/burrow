//go:build windows

package appview

import (
	"errors"
	"math"

	"golang.org/x/sys/windows"
)

// WindowsDriveSpace returns total and free bytes for the volume containing
// root (for example `C:\`), using Windows GetDiskFreeSpaceEx.
func WindowsDriveSpace(root string) (total, free int64, err error) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, 0, err
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree); err != nil {
		return 0, 0, err
	}
	if totalBytes > math.MaxInt64 || freeAvail > math.MaxInt64 {
		return 0, 0, errors.New("drive size is out of range")
	}
	return int64(totalBytes), int64(freeAvail), nil
}
