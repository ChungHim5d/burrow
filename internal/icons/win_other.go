//go:build !windows

package icons

import "errors"

// NewPlatformManager returns a manager with no providers outside Windows, so
// every request falls back to a letter tile.
func NewPlatformManager(cacheDir string) *Manager {
	return NewManager(cacheDir, nil, nil, nil, nil, nil)
}

func IsFixedDrive(string) bool { return false }

var errUnsupported = errors.New("icons: only available on Windows")
