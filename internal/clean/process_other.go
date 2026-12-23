//go:build !windows

package clean

import (
	"errors"
	"time"
)

// ProcessInfo identifies one live process.
type ProcessInfo struct {
	ImagePath string
	StartTime time.Time
}

// DefaultProcessInfo is only available on Windows.
func DefaultProcessInfo(pid int) (ProcessInfo, error) {
	return ProcessInfo{}, errors.New("process info is only available on Windows")
}
