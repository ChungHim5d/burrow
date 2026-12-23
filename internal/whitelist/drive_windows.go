//go:build windows

package whitelist

import "golang.org/x/sys/windows"

// DefaultFixedDrive reports whether letter (for example "C") is a local fixed
// drive, using Windows' own drive type.
func DefaultFixedDrive(letter string) bool {
	if len(letter) != 1 {
		return false
	}
	root := letter + `:\`
	return windows.GetDriveType(windows.StringToUTF16Ptr(root)) == windows.DRIVE_FIXED
}
