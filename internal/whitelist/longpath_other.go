//go:build !windows

package whitelist

// DefaultLongPath returns p unchanged: short names exist only on Windows.
func DefaultLongPath(p string) (string, error) { return p, nil }
