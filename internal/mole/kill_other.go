//go:build !windows

package mole

import "os"

func killTree(p *os.Process) {
	if p != nil {
		_ = p.Kill()
	}
}
