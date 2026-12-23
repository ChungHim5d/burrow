package testsandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"Burrow/internal/recycle"
	"Burrow/internal/uninstall"
)

// --- Fake clock (injected time for the 2-minute registry polling window) ---

type clockWaiter struct {
	deadline time.Time
	ch       chan time.Time
}

// FakeClock is a manual clock: Advance moves time forward and fires due
// timers. It satisfies uninstall.Clock.
type FakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []clockWaiter
}

// NewFakeClock creates a fake clock at start.
func NewFakeClock(start time.Time) *FakeClock { return &FakeClock{now: start} }

func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *FakeClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.mu.Lock()
	defer c.mu.Unlock()
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, clockWaiter{deadline: c.now.Add(d), ch: ch})
	return ch
}

// Advance moves time forward by d and fires every timer that became due.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if !w.deadline.After(c.now) {
			select {
			case w.ch <- c.now:
			default:
			}
		} else {
			kept = append(kept, w)
		}
	}
	c.waiters = kept
	c.mu.Unlock()
}

// PendingTimers reports how many timers are waiting (tests use it to know the
// poll loop is running before advancing the clock).
func (c *FakeClock) PendingTimers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

var _ uninstall.Clock = (*FakeClock)(nil)

// --- Fake launcher / uninstaller processes ---

// LaunchRecord is one recorded LaunchExe or OpenURL call.
type LaunchRecord struct {
	Kind   string   `json:"kind"` // exe | url
	Target string   `json:"target"`
	Args   []string `json:"args"`
}

// FakeProcess is a fake uninstaller process whose exit the test controls.
type FakeProcess struct {
	pid    int
	exitCh chan int
	once   sync.Once
}

// NewFakeProcess returns a process that blocks Wait until Exit is called.
func NewFakeProcess(pid int) *FakeProcess {
	return &FakeProcess{pid: pid, exitCh: make(chan int, 1)}
}

func (p *FakeProcess) Pid() int { return p.pid }

func (p *FakeProcess) Wait() (int, error) { return <-p.exitCh, nil }

// Exit makes Wait return code. Calling it twice is harmless.
func (p *FakeProcess) Exit(code int) {
	p.once.Do(func() { p.exitCh <- code })
}

// FakeLauncher records launches and hands out fake processes. It never starts
// a real program.
type FakeLauncher struct {
	mu          sync.Mutex
	launches    []LaunchRecord
	lastProcess *FakeProcess
	nextPID     int
	// ExitOnLaunch, when non-nil, makes the new process exit with that code
	// right away (the test can still change the registry afterwards).
	ExitOnLaunch *int
	// LaunchErr is returned by LaunchExe when set.
	LaunchErr error
	// URLErr is returned by OpenURL when set.
	URLErr error
	// OnLaunch runs right after a fake process is created (e.g. to schedule a
	// registry change).
	OnLaunch func(exe string, args []string, p *FakeProcess)
}

// Launches returns a copy of every recorded launch.
func (l *FakeLauncher) Launches() []LaunchRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]LaunchRecord, len(l.launches))
	copy(out, l.launches)
	return out
}

// LastProcess returns the process created by the last LaunchExe.
func (l *FakeLauncher) LastProcess() *FakeProcess {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastProcess
}

func (l *FakeLauncher) LaunchExe(exe string, args []string) (uninstall.Process, error) {
	l.mu.Lock()
	l.launches = append(l.launches, LaunchRecord{Kind: "exe", Target: exe, Args: append([]string{}, args...)})
	if l.LaunchErr != nil {
		err := l.LaunchErr
		l.mu.Unlock()
		return nil, err
	}
	l.nextPID++
	p := NewFakeProcess(4000 + l.nextPID)
	l.lastProcess = p
	exitCode := l.ExitOnLaunch
	hook := l.OnLaunch
	l.mu.Unlock()
	if hook != nil {
		hook(exe, args, p)
	}
	if exitCode != nil {
		p.Exit(*exitCode)
	}
	return p, nil
}

func (l *FakeLauncher) OpenURL(url string) error {
	l.mu.Lock()
	l.launches = append(l.launches, LaunchRecord{Kind: "url", Target: url})
	err := l.URLErr
	l.mu.Unlock()
	return err
}

var _ uninstall.Launcher = (*FakeLauncher)(nil)

// --- Richer FakeRecycle (per-item Move with failure poisoning) ---

// FakeRecycleExt extends FakeRecycle with per-item Move, failure injection and
// a poison mode that reports success without moving (Burrow must treat that
// as a failure after checking the path is gone).
type FakeRecycleExt struct {
	sb        *Sandbox
	mu        sync.Mutex
	attempts  []string
	moved     []string
	fail      map[string]error
	poison    map[string]bool
	unconfirm map[string]bool
	// BeforeMove runs inside Move before anything is moved (tests use it to
	// change the tree between re-check and move).
	BeforeMove func(path string)
}

// NewFakeRecycleExt creates a per-item fake Recycle Bin.
func NewFakeRecycleExt(sb *Sandbox) *FakeRecycleExt {
	return &FakeRecycleExt{sb: sb, fail: map[string]error{}, poison: map[string]bool{}, unconfirm: map[string]bool{}}
}

// FailPath makes Move return err for this exact path.
func (f *FakeRecycleExt) FailPath(path string, err error) {
	f.mu.Lock()
	f.fail[path] = err
	f.mu.Unlock()
}

// PoisonPath makes Move return nil without moving the path.
func (f *FakeRecycleExt) PoisonPath(path string) {
	f.mu.Lock()
	f.poison[path] = true
	f.mu.Unlock()
}

// UnconfirmPath makes Move remove nothing and return an UnconfirmedError
// (Windows said done but the bin could not be confirmed).
func (f *FakeRecycleExt) UnconfirmPath(path string) {
	f.mu.Lock()
	f.unconfirm[path] = true
	f.mu.Unlock()
}

// Attempts lists every path passed to Move in order.
func (f *FakeRecycleExt) Attempts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.attempts...)
}

// Requests lists paths successfully moved (same shape as FakeRecycle).
func (f *FakeRecycleExt) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.moved...)
}

func (f *FakeRecycleExt) Move(path string) error {
	if err := f.sb.Check(path); err != nil {
		return fmt.Errorf("fake recycle refused: %v", err)
	}
	f.mu.Lock()
	f.attempts = append(f.attempts, path)
	failErr := f.fail[path]
	poison := f.poison[path]
	unconfirmed := f.unconfirm[path]
	hook := f.BeforeMove
	f.mu.Unlock()
	if hook != nil {
		hook(path)
	}
	if failErr != nil {
		return failErr
	}
	if unconfirmed {
		return recycle.NewUnconfirmedError()
	}
	if poison {
		return nil
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("fake recycle: refusing link %s", path)
	}
	recycledDir := filepath.Join(f.sb.Root, "recycle")
	if err := os.MkdirAll(recycledDir, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(recycledDir, filepath.Base(path))
	f.mu.Lock()
	n := 1
	base := dest
	for {
		if _, serr := os.Lstat(dest); serr != nil {
			break
		}
		n++
		dest = fmt.Sprintf("%s-%d", base, n)
	}
	f.mu.Unlock()
	if err := os.Rename(path, dest); err != nil {
		return err
	}
	f.mu.Lock()
	f.moved = append(f.moved, path)
	f.mu.Unlock()
	return nil
}

var _ interface{ Move(string) error } = (*FakeRecycleExt)(nil)

// --- Richer FakeRegistry (read-only view plus test-side Set/Delete) ---

// Set stores a value (test setup only).
func (r *FakeRegistry) Set(key, name, value string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Data == nil {
		r.Data = map[string]map[string]string{}
	}
	if r.Data[key] == nil {
		r.Data[key] = map[string]string{}
	}
	r.Data[key][name] = value
}

// DeleteValue removes one value from a key.
func (r *FakeRegistry) DeleteValue(key, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Data[key] != nil {
		delete(r.Data[key], name)
	}
}

// KeyExists reports whether key is stored.
func (r *FakeRegistry) KeyExists(key string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.Data[key]
	return ok, nil
}

// SubKeys lists the immediate child key names under prefix.
func (r *FakeRegistry) SubKeys(prefix string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.FailSubKeys {
		return nil, fmt.Errorf("fake registry: subkeys unavailable")
	}
	seen := map[string]bool{}
	pre := prefix + `\`
	for key := range r.Data {
		if len(key) > len(pre) && strings.EqualFold(key[:len(pre)], pre) {
			rest := key[len(pre):]
			name := rest
			if i := strings.IndexByte(rest, '\\'); i >= 0 {
				name = rest[:i]
			}
			if name != "" {
				seen[name] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for n := range seen {
		out = append(out, n)
	}
	sort.Strings(out)
	return out, nil
}

var _ uninstall.Registry = (*FakeRegistry)(nil)
