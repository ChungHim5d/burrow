//go:build windows

package clean

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// runLock is an OS-level exclusive lock on a file in Burrow's data folder.
// It is opened with no sharing, so any second handle (another manager in this
// process or another Burrow process) fails. Windows closes the handle when
// the process ends, so a crash never leaves the lock held; the leftover file
// alone does not block.
type runLock struct{ h windows.Handle }

var errRunLockHeld = errors.New("run lock held")

func acquireRunLock(path string) (*runLock, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
		windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, errRunLockHeld
		}
		return nil, &os.PathError{Op: "lock", Path: path, Err: err}
	}
	return &runLock{h: h}, nil
}

func (l *runLock) release() {
	if l == nil || l.h == 0 {
		return
	}
	_ = windows.CloseHandle(l.h)
	l.h = 0
}
