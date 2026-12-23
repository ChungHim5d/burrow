//go:build !windows

package update

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const defaultRunTimeout = 5 * time.Minute

func execLookPath(name string) (string, error) {
	return exec.LookPath(name)
}

func runHidden(ctx context.Context, path string, args []string) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, defaultRunTimeout)
	defer cancel()
	out, err := exec.CommandContext(runCtx, path, args...).CombinedOutput()
	text := string(out)
	if err != nil {
		if runCtx.Err() == context.DeadlineExceeded {
			return text, fmt.Errorf("timed out after %s: %s", defaultRunTimeout, err)
		}
		return text, fmt.Errorf("%v: %s", err, strings.TrimSpace(text))
	}
	return strings.TrimSpace(text), nil
}
