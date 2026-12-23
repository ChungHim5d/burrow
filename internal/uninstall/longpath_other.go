//go:build !windows

package uninstall

func realLongPathName(p string) string { return p }
