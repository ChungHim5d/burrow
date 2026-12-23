//go:build !windows

package uninstall

func defaultProcessAlive(pid int) bool { return false }
