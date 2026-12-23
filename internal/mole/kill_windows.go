//go:build windows

package mole

import (
	"os"
	"os/exec"
	"strconv"
)

// killTree stops the process and any children it started. taskkill is given
// its arguments as a list, with no shell involved.
func killTree(p *os.Process) {
	if p == nil {
		return
	}
	k := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	k.SysProcAttr = hiddenProcAttr()
	_ = k.Run()
	_ = p.Kill()
}
