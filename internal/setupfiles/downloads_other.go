//go:build !windows

package setupfiles

import "errors"

// KnownFolderDownloads is only available on Windows.
func KnownFolderDownloads() (string, error) {
	return "", errors.New("known folders are only available on Windows")
}
