// Package mole runs Mole's mo command safely and parses its output.
//
// Read-only and dry-run commands are wrapped for status, disk analysis, app
// lists, history and clean previews. The one real deleting command, `mo
// clean` with no other flags, is exposed only through CleanReal, which the
// app calls after the user confirms a fresh preview; it has no timeout or
// cancel and never passes paths. Arguments are always passed as a list, never
// a shell string, and no administrator rights are requested.
package mole

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrNotInstalled is returned when mo.exe cannot be found or started.
var ErrNotInstalled = errors.New("mole: Mole is not installed")

// ErrTimeout is returned when a command runs past its time limit.
var ErrTimeout = errors.New("mole: command timed out")

// ErrCleanRunning is returned when a kill or path change is refused because a
// real mo clean is still running. Nothing may kill or redirect that process.
var ErrCleanRunning = errors.New("mole: a real clean is running")

// Default time limits per command.
const (
	DefaultVersionTimeout = 15 * time.Second
	DefaultHistoryTimeout = 30 * time.Second
	// DefaultListTimeout allows mo uninstall --list up to 3 minutes on a
	// busy PC; the Apps screen can still be cancelled sooner.
	DefaultListTimeout    = 3 * time.Minute
	DefaultAnalyzeTimeout = 5 * time.Minute
	DefaultCleanTimeout   = 5 * time.Minute
	DefaultStatusInterval = 2 * time.Second
	DefaultStatusIdle     = 15 * time.Second
)

// Finder hooks, replaced in tests to simulate a missing or installed mo.
var (
	lookPath    = exec.LookPath
	getenv      = os.Getenv
	userHomeDir = os.UserHomeDir
)

// FindMo locates mo.exe on PATH, then in Scoop's shims folder, then in
// %LOCALAPPDATA%\Programs\mole-cli.
func FindMo() (string, error) {
	if p, err := lookPath("mo.exe"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		return p, nil
	}

	var candidates []string
	if scoop := getenv("SCOOP"); scoop != "" {
		candidates = append(candidates, filepath.Join(scoop, "shims", "mo.exe"))
	}
	if home, err := userHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, "scoop", "shims", "mo.exe"))
	}
	if local := getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Programs", "mole-cli", "mo.exe"))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("%w: mo.exe not found on PATH, in Scoop shims, or in %%LOCALAPPDATA%%\\Programs\\mole-cli", ErrNotInstalled)
}

// Client runs whitelisted mo commands. The zero value locates mo.exe with
// FindMo and uses the default time limits.
type Client struct {
	// MoPath overrides mo.exe discovery. Empty means FindMo is used.
	MoPath string
	// Timeout, when non-zero, overrides the per-command time limit.
	Timeout time.Duration
	// StatusInterval is the default watch interval; zero means 2s.
	StatusInterval time.Duration
	// StatusIdleTimeout stops a watch stream when no line arrives in time.
	// Zero means the larger of 15s and three watch intervals.
	StatusIdleTimeout time.Duration
	// CleanListPath overrides the default clean-list.txt location (for tests).
	CleanListPath string
	// CleanWaitDelay bounds how long CleanReal waits for mo's output pipes
	// after mo itself exited (a child process may hold them open). Zero means
	// 30 seconds. It never stops mo while mo is still running.
	CleanWaitDelay time.Duration
	// ExtraEnv is appended to the inherited environment (for tests).
	ExtraEnv []string
	// Now is the clock used for the clean-list freshness check.
	Now func() time.Time

	procMu sync.Mutex
	procs  map[*os.Process]struct{}
	// realProc is the running real `mo clean` process, if any. KillAll and
	// SetMoPath refuse while it is non-nil.
	realProc   *os.Process
	realActive bool

	pathMu sync.RWMutex
}

// SetMoPath changes the mo.exe Burrow uses (a location chosen in Settings).
// Empty returns to finding mo.exe automatically. It is refused with
// ErrCleanRunning while a real clean is running.
func (c *Client) SetMoPath(path string) error {
	c.procMu.Lock()
	running := c.realProc != nil || c.realActive
	c.procMu.Unlock()
	if running {
		return ErrCleanRunning
	}
	c.pathMu.Lock()
	c.MoPath = path
	c.pathMu.Unlock()
	return nil
}

// CleanRunning reports whether a real `mo clean` process is still running.
func (c *Client) CleanRunning() bool {
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return c.realProc != nil || c.realActive
}

func (c *Client) moPath() string {
	c.pathMu.RLock()
	defer c.pathMu.RUnlock()
	return c.MoPath
}

// track records a running mo process so KillAll can stop it on shutdown.
func (c *Client) track(p *os.Process) {
	if p == nil {
		return
	}
	c.procMu.Lock()
	if c.procs == nil {
		c.procs = map[*os.Process]struct{}{}
	}
	c.procs[p] = struct{}{}
	c.procMu.Unlock()
}

func (c *Client) untrack(p *os.Process) {
	if p == nil {
		return
	}
	c.procMu.Lock()
	delete(c.procs, p)
	c.procMu.Unlock()
}

// KillAll stops the process tree of every mo command this client started.
// The app calls it on shutdown so closing during a scan leaves no mo behind.
// While a real clean is running it kills nothing and returns ErrCleanRunning.
func (c *Client) KillAll() error {
	c.procMu.Lock()
	if c.realProc != nil || c.realActive {
		c.procMu.Unlock()
		return ErrCleanRunning
	}
	ps := make([]*os.Process, 0, len(c.procs))
	for p := range c.procs {
		ps = append(ps, p)
	}
	c.procMu.Unlock()
	for _, p := range ps {
		killTree(p)
	}
	return nil
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) timeout(def time.Duration) time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return def
}

// Path returns the resolved mo.exe location without running it.
func (c *Client) Path() (string, error) {
	return c.resolve()
}

// Active returns how many mo processes this client is still tracking.
func (c *Client) Active() int {
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return len(c.procs)
}

// resolve returns the mo.exe path or ErrNotInstalled.
func (c *Client) resolve() (string, error) {
	if mp := c.moPath(); mp != "" {
		if info, err := os.Stat(mp); err != nil || info.IsDir() {
			return "", fmt.Errorf("%w: %s", ErrNotInstalled, mp)
		}
		return mp, nil
	}
	return FindMo()
}

// timeoutError matches both ErrTimeout and context.DeadlineExceeded.
type timeoutError struct {
	command string
	limit   time.Duration
}

func (e *timeoutError) Error() string {
	return fmt.Sprintf("mole: %s: timed out after %s", e.command, e.limit)
}

func (e *timeoutError) Unwrap() []error {
	return []error{ErrTimeout, context.DeadlineExceeded}
}

// newCommand prepares a hidden child process for mo.
func (c *Client) newCommand(ctx context.Context, path string, extraEnv []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Args = append([]string{path}, args...)
	cmd.SysProcAttr = hiddenProcAttr()
	if len(c.ExtraEnv) > 0 || len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), c.ExtraEnv...)
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	cmd.Cancel = func() error {
		killTree(cmd.Process)
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

// run executes one command and returns stdout. Cancellation kills the whole
// process tree.
func (c *Client) run(ctx context.Context, command string, defTimeout time.Duration, args ...string) ([]byte, error) {
	return c.runEnv(ctx, command, defTimeout, nil, args...)
}

func (c *Client) runEnv(ctx context.Context, command string, defTimeout time.Duration, extraEnv []string, args ...string) ([]byte, error) {
	path, err := c.resolve()
	if err != nil {
		return nil, err
	}
	limit := c.timeout(defTimeout)
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	cmd := c.newCommand(runCtx, path, extraEnv, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		switch {
		case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
			return nil, &timeoutError{command: command, limit: limit}
		case ctx.Err() != nil:
			return nil, fmt.Errorf("mole: %s: %w", command, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("mole: %s: %w: %s", command, err, msg)
		}
		return nil, fmt.Errorf("mole: %s: %w", command, err)
	}
	c.track(cmd.Process)
	err = cmd.Wait()
	c.untrack(cmd.Process)
	if err != nil {
		switch {
		case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
			return nil, &timeoutError{command: command, limit: limit}
		case ctx.Err() != nil:
			return nil, fmt.Errorf("mole: %s: %w", command, ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("mole: %s: %w: %s", command, err, msg)
		}
		return nil, fmt.Errorf("mole: %s: %w", command, err)
	}
	return stdout.Bytes(), nil
}
