//go:build windows

package update

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const defaultRunTimeout = 5 * time.Minute

func execLookPath(name string) (string, error) {
	if p, err := exec.LookPath(name + ".exe"); err == nil {
		return p, nil
	}
	return exec.LookPath(name)
}

// runHidden starts path without a console window. cmd shims such as
// scoop.cmd are run through cmd.exe with each argument kept separate.
func runHidden(ctx context.Context, path string, args []string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, defaultRunTimeout)
	defer cancel()

	var cmd *exec.Cmd
	ext := strings.ToLower(filepathExt(path))
	if ext == ".cmd" || ext == ".bat" {
		cmdArgs := append([]string{"/d", "/s", "/c", path}, args...)
		cmd = exec.CommandContext(runCtx, "cmd.exe", cmdArgs...)
	} else {
		cmd = exec.CommandContext(runCtx, path, args...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return text, fmt.Errorf("timed out after %s: %s", defaultRunTimeout, err)
		}
		return text, fmt.Errorf("%v: %s", err, strings.TrimSpace(text))
	}
	return strings.TrimSpace(text), nil
}

func filepathExt(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		c := p[i]
		if c == '.' {
			return p[i:]
		}
		if c == '\\' || c == '/' {
			break
		}
	}
	return ""
}
