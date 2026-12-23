//go:build !windows

package recycle

// ShellBin is only available on Windows.
type ShellBin struct{}

// NewShellBin returns a stub on other platforms.
func NewShellBin() *ShellBin { return &ShellBin{} }

// Move always fails on non-Windows; Burrow itself runs on Windows.
func (b *ShellBin) Move(string) error {
	return NewUserError("The Recycle Bin is only available on Windows.")
}
