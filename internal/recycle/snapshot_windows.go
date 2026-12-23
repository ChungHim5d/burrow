//go:build windows

package recycle

import (
	"errors"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const (
	fileAttrHidden  = 0x00000002
	fileAttrSystem  = 0x00000004
	fileAttrReparse = 0x00000400
)

// snapshotPath opens the path with FILE_FLAG_OPEN_REPARSE_POINT so a junction
// or symlink is read as a link (never followed), then reads size, mtime and
// the volume serial + file index from the handle.
func snapshotPath(path string) (Snapshot, error) {
	if len(path) >= 248 && !strings.HasPrefix(path, `\\?\`) && len(path) >= 3 && path[1] == ':' && path[2] == '\\' {
		// Extended-length spelling for paths over MAX_PATH (long path test).
		path = `\\?\` + path
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return Snapshot{}, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return Snapshot{Exists: false}, nil
		}
		return Snapshot{}, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{
		Exists:          true,
		IsDir:           info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
		Size:            int64(uint64(info.FileSizeHigh)<<32 | uint64(info.FileSizeLow)),
		ModTimeUnixNano: time.Unix(0, info.LastWriteTime.Nanoseconds()).UnixNano(),
		Reparse:         info.FileAttributes&fileAttrReparse != 0,
		Hidden:          info.FileAttributes&fileAttrHidden != 0,
		System:          info.FileAttributes&fileAttrSystem != 0,
		HasFileID:       true,
		VolumeSerial:    info.VolumeSerialNumber,
		FileIndexHigh:   info.FileIndexHigh,
		FileIndexLow:    info.FileIndexLow,
	}
	if s.IsDir {
		s.Size = 0
	}
	return s, nil
}

func fixedDriveRoot(root string) bool {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return false
	}
	return windows.GetDriveType(p) == windows.DRIVE_FIXED
}
