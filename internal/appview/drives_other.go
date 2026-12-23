//go:build !windows

package appview

import "errors"

func listPlatformDrives(windowsLetter string) ([]DriveInfo, error) {
	return nil, errors.New("drive listing is only available on Windows")
}
