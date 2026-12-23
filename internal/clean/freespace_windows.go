//go:build windows

package clean

import "golang.org/x/sys/windows"

// DefaultFreeSpace returns the free bytes available to the current user on the
// volume containing root (for example "C:\").
func DefaultFreeSpace(root string) (int64, error) {
	p := windows.StringToUTF16Ptr(root)
	var freeAvail, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &total, &totalFree); err != nil {
		return 0, err
	}
	return int64(freeAvail), nil
}
