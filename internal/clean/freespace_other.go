//go:build !windows

package clean

import "errors"

// DefaultFreeSpace is only available on Windows.
func DefaultFreeSpace(root string) (int64, error) {
	return 0, errors.New("free space is only measured on Windows")
}
