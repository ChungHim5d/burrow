//go:build windows

package whitelist

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// DefaultLongPath expands 8.3 short names (C:\PROGRA~1) in the existing part
// of p to their long names; parts that do not exist are kept as written.
func DefaultLongPath(p string) (string, error) {
	p = filepath.Clean(p)
	existing, rest := p, ""
	for {
		if long, ok := getLong(existing); ok {
			if rest == "" {
				return long, nil
			}
			return filepath.Join(long, rest), nil
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}

func getLong(p string) (string, bool) {
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetLongPathName(in, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 {
			return "", false
		}
		if int(n) <= len(buf) {
			return filepath.Clean(windows.UTF16ToString(buf[:n])), true
		}
		buf = make([]uint16, n)
	}
}
