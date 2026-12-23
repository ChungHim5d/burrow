//go:build !windows

package uninstall

import "errors"

// RealRegistry is only available on Windows; Burrow itself runs on Windows.
type RealRegistry struct{}

func NewRealRegistry() *RealRegistry { return &RealRegistry{} }

func (RealRegistry) GetString(string, string) (string, bool, error) {
	return "", false, errors.New("registry is only available on Windows")
}

func (RealRegistry) KeyExists(string) (bool, error) {
	return false, errors.New("registry is only available on Windows")
}

func (RealRegistry) SubKeys(string) ([]string, error) {
	return nil, errors.New("registry is only available on Windows")
}
