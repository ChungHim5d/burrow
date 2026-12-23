//go:build !windows

package mole

import "syscall"

func hiddenProcAttr() *syscall.SysProcAttr { return nil }
