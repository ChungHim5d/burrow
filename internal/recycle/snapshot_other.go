//go:build !windows

package recycle

import (
	"errors"
	"os"
)

// snapshotPath is the non-Windows fallback used only so the package compiles
// outside Windows; Burrow itself runs on Windows.
func snapshotPath(path string) (Snapshot, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Snapshot{Exists: false}, nil
		}
		return Snapshot{}, err
	}
	return Snapshot{
		Exists:          true,
		IsDir:           info.IsDir(),
		Size:            info.Size(),
		ModTimeUnixNano: info.ModTime().UnixNano(),
		Reparse:         info.Mode()&os.ModeSymlink != 0,
	}, nil
}

func fixedDriveRoot(root string) bool { return false }
