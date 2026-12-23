//go:build !windows

package uninstall

import "errors"

// ShellLauncher is only available on Windows.
type ShellLauncher struct{}

func NewShellLauncher() *ShellLauncher { return &ShellLauncher{} }

func (ShellLauncher) LaunchExe(string, []string) (Process, error) {
	return nil, errors.New("launching is only available on Windows")
}

func (ShellLauncher) OpenURL(string) error {
	return errors.New("launching is only available on Windows")
}
