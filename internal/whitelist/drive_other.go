//go:build !windows

package whitelist

// DefaultFixedDrive is only meaningful on Windows.
func DefaultFixedDrive(letter string) bool { return len(letter) == 1 }
