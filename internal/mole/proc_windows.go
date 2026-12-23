//go:build windows

package mole

import "syscall"

const createNoWindow = 0x08000000

// hiddenProcAttr hides the console window and starts mo in its own
// process group so the whole tree can be stopped.
func hiddenProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
