//go:build windows

package setupfiles

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// FOLDERID_Downloads {374DE290-123F-4565-9164-39C4925E467B} (knownfolders.h).
// The Known Folder API returns the user's real Downloads location, including a
// redirected one (e.g. moved to D:\Downloads).
var folderIDDownloads = windows.GUID{
	Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565,
	Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B},
}

var (
	modShell32               = windows.NewLazySystemDLL("shell32.dll")
	procSHGetKnownFolderPath = modShell32.NewProc("SHGetKnownFolderPath")
)

// KnownFolderDownloads asks Windows for the user's Downloads folder.
func KnownFolderDownloads() (string, error) {
	var ptr *uint16
	r1, _, _ := procSHGetKnownFolderPath.Call(
		uintptr(unsafe.Pointer(&folderIDDownloads)), 0, 0,
		uintptr(unsafe.Pointer(&ptr)))
	if int32(uint32(r1)) < 0 || ptr == nil {
		return "", windows.ERROR_FILE_NOT_FOUND
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(ptr))
	return windows.UTF16PtrToString(ptr), nil
}
