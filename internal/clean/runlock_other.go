//go:build !windows

package clean

import (
	"errors"
	"sync"
)

// runLock outside Windows only guards managers within this process (Burrow
// ships for Windows; this keeps other builds compiling and testable).
type runLock struct{ path string }

var (
	errRunLockHeld = errors.New("run lock held")
	runLocksMu     sync.Mutex
	runLocks       = map[string]bool{}
)

func acquireRunLock(path string) (*runLock, error) {
	runLocksMu.Lock()
	defer runLocksMu.Unlock()
	if runLocks[path] {
		return nil, errRunLockHeld
	}
	runLocks[path] = true
	return &runLock{path: path}, nil
}

func (l *runLock) release() {
	if l == nil || l.path == "" {
		return
	}
	runLocksMu.Lock()
	delete(runLocks, l.path)
	runLocksMu.Unlock()
	l.path = ""
}
