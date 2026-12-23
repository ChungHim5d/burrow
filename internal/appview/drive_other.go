//go:build !windows

package appview

import "errors"

// WindowsDriveSpace is only available on Windows.
func WindowsDriveSpace(root string) (total, free int64, err error) {
	return 0, 0, errors.New("drive space is only available on Windows")
}
