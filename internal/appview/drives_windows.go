//go:build windows

package appview

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetLogicalDrives      = modKernel32.NewProc("GetLogicalDrives")
	procGetDriveTypeW         = modKernel32.NewProc("GetDriveTypeW")
	procGetVolumeInformationW = modKernel32.NewProc("GetVolumeInformationW")
)

const (
	driveRemovable = 2
	driveFixedType = 3
	driveRemote    = 4
)

// listPlatformDrives enumerates logical drives with GetLogicalDrives,
// GetDriveTypeW, GetVolumeInformationW and GetDiskFreeSpaceEx.
func listPlatformDrives(windowsLetter string) ([]DriveInfo, error) {
	mask, _, err := procGetLogicalDrives.Call()
	if mask == 0 {
		if err != nil {
			return nil, err
		}
		return []DriveInfo{}, nil
	}
	out := make([]DriveInfo, 0, 4)
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		root := letter + `:\`
		rootPtr, err := windows.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		typ, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(rootPtr)))
		kind := DriveFixed
		switch typ {
		case driveRemovable:
			kind = DriveUSB
		case driveRemote:
			kind = DriveNetwork
		default:
			if letter == windowsLetter {
				kind = DriveWindows
			}
		}
		if letter == windowsLetter {
			kind = DriveWindows
		}
		d := DriveInfo{Letter: letter, Label: volumeLabel(rootPtr), Type: kind}
		if total, free, err := WindowsDriveSpace(root); err == nil {
			t, f := total, free
			d.Total = &t
			d.Free = &f
		}
		out = append(out, d)
	}
	return out, nil
}

func volumeLabel(rootPtr *uint16) string {
	buf := make([]uint16, 261)
	r1, _, _ := procGetVolumeInformationW.Call(
		uintptr(unsafe.Pointer(rootPtr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0, 0, 0, 0, 0,
	)
	if r1 == 0 {
		return ""
	}
	return windows.UTF16ToString(buf)
}
