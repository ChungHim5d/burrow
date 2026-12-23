// Package testsandbox is test-only support: a temporary sandbox root, a guard
// that aborts tests that touch anything outside it, environment overrides for
// the test process, a fake mo.exe built from internal/testsandbox/fakemo and
// in-memory Recycle Bin / registry fakes for later stages.
//
// Every filesystem side effect in a sandboxed test must go through the guarded
// helpers here, and production seams are wired with Guard so a path resolving
// outside the sandbox (after following junctions and symlinks) or equal to /
// containing the real user profile aborts the test.
package testsandbox

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// DryRunStep overrides one dry-run call by sequence number.
type DryRunStep struct {
	DryRunOutput string `json:"dryRunOutput"`
	CleanList    string `json:"cleanList"`
	DryRunExit   int    `json:"dryRunExit"`
}

// MoConfig controls the fake mo.exe. It mirrors fakemo's JSON config.
type MoConfig struct {
	DryRunSteps     []DryRunStep `json:"dryRunSteps,omitempty"`
	DryRunOutput    string       `json:"dryRunOutput"`
	CleanList       string       `json:"cleanList"`
	DryRunExit      int          `json:"dryRunExit"`
	HangDryRunMs    int          `json:"hangDryRunMs"`
	RealRunOutput   string       `json:"realRunOutput"`
	RealExit        int          `json:"realExit"`
	HangRealMs      int          `json:"hangRealMs"`
	WaitReleaseFile string       `json:"waitReleaseFile,omitempty"`
	Garbage         bool         `json:"garbage"`
	PidFile         string       `json:"pidFile"`
	RealDelete      []string     `json:"realDelete"`
	RealErrorOut    string       `json:"realErrorOut"`
	UninstallList   string       `json:"uninstallList,omitempty"`
}

// MoCall is one recorded fake mo invocation.
type MoCall struct {
	Args []string          `json:"args"`
	Env  map[string]string `json:"env"`
	Cwd  string            `json:"cwd"`
	Time string            `json:"time"`
}

// Sandbox is one isolated temp root. Create it with New.
type Sandbox struct {
	Root         string
	Home         string // USERPROFILE
	AppData      string // APPDATA
	LocalAppData string // LOCALAPPDATA
	Temp         string
	Bin          string
	ConfigPath   string
	LogPath      string
	MoPath       string

	realProfile string
	realAppData string
	realLocal   string
	realTemp    string

	t *testing.T
}

var (
	buildOnce sync.Once
	builtMo   string
	buildErr  error
)

func goExe() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	if root := runtime.GOROOT(); root != "" {
		p := filepath.Join(root, "bin", "go")
		if runtime.GOOS == "windows" {
			p += ".exe"
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(`C:\Program Files\Go\bin\go.exe`); err == nil {
			return `C:\Program Files\Go\bin\go.exe`
		}
	}
	return "go"
}

func moduleRoot() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("testsandbox: cannot locate source file")
	}
	// <module>/internal/testsandbox/sandbox.go -> <module>
	return filepath.Dir(filepath.Dir(filepath.Dir(file))), nil
}

// buildFakeMo compiles the fake mo program once per test process into the
// temp directory captured before sandbox env overrides.
func buildFakeMo(baseDir string) (string, error) {
	buildOnce.Do(func() {
		root, err := moduleRoot()
		if err != nil {
			buildErr = err
			return
		}
		dir, err := os.MkdirTemp(baseDir, "burrow-fakemo-build-")
		if err != nil {
			buildErr = err
			return
		}
		out := filepath.Join(dir, "mo.exe")
		cmd := exec.Command(goExe(), "build", "-o", out, "./internal/testsandbox/fakemo")
		cmd.Dir = root
		if data, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("testsandbox: building fake mo: %v\n%s", err, data)
			return
		}
		builtMo = out
	})
	return builtMo, buildErr
}

// New creates a sandbox under a temp directory, points USERPROFILE, HOME,
// APPDATA, LOCALAPPDATA, TEMP and TMP at folders inside it for this test
// process, sets BURROW_SANDBOX_ROOT, and installs the fake mo.exe.
func New(t *testing.T) *Sandbox {
	t.Helper()
	realProfile := os.Getenv("USERPROFILE")
	if realProfile == "" {
		realProfile, _ = os.UserHomeDir()
	}
	s := &Sandbox{
		Root:        t.TempDir(),
		realProfile: realProfile,
		realAppData: os.Getenv("APPDATA"),
		realLocal:   os.Getenv("LOCALAPPDATA"),
		realTemp:    os.Getenv("TEMP"),
		t:           t,
	}
	// Build the fake before TEMP is redirected into the sandbox: the build
	// output must outlive the first test's temp folder.
	built, err := buildFakeMo(os.Getenv("TEMP"))
	if err != nil {
		t.Fatalf("testsandbox: %v", err)
	}
	builtData, err := os.ReadFile(built)
	if err != nil {
		t.Fatalf("testsandbox: read built fake mo: %v", err)
	}
	s.Home = filepath.Join(s.Root, "profile")
	s.AppData = filepath.Join(s.Root, "appdata")
	s.LocalAppData = filepath.Join(s.Root, "localappdata")
	s.Temp = filepath.Join(s.Root, "temp")
	s.Bin = filepath.Join(s.Root, "bin")
	s.ConfigPath = filepath.Join(s.Root, "fakemo-config.json")
	s.LogPath = filepath.Join(s.Root, "fakemo-calls.jsonl")
	s.MoPath = filepath.Join(s.Bin, "mo.exe")
	for _, d := range []string{s.Home, s.AppData, s.LocalAppData, s.Temp, s.Bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("testsandbox: mkdir: %v", err)
		}
	}
	t.Setenv("USERPROFILE", s.Home)
	t.Setenv("HOME", s.Home)
	t.Setenv("APPDATA", s.AppData)
	t.Setenv("LOCALAPPDATA", s.LocalAppData)
	t.Setenv("TEMP", s.Temp)
	t.Setenv("TMP", s.Temp)
	t.Setenv("SCOOP", "")
	t.Setenv("BURROW_SANDBOX_ROOT", s.Root)
	t.Setenv("FAKEMO_CONFIG", s.ConfigPath)
	t.Setenv("FAKEMO_LOG", s.LogPath)

	if err := s.WriteFile(s.MoPath, builtData, 0o755); err != nil {
		t.Fatalf("testsandbox: install fake mo: %v", err)
	}
	if err := s.SetMoConfig(MoConfig{}); err != nil {
		t.Fatalf("testsandbox: write mo config: %v", err)
	}
	if err := s.CheckEnv(); err != nil {
		t.Fatalf("testsandbox: %v", err)
	}
	return s
}

// MoEnv is the extra environment the fake mo reads.
func (s *Sandbox) MoEnv() []string {
	return []string{
		"FAKEMO_CONFIG=" + s.ConfigPath,
		"FAKEMO_LOG=" + s.LogPath,
		"BURROW_SANDBOX_ROOT=" + s.Root,
	}
}

// SetMoConfig writes the fake mo configuration inside the sandbox.
func (s *Sandbox) SetMoConfig(cfg MoConfig) error {
	if err := s.Check(s.Root); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return s.WriteFile(s.ConfigPath, data, 0o644)
}

// Calls returns every recorded fake mo invocation in order.
func (s *Sandbox) Calls() []MoCall {
	if err := s.Check(s.LogPath); err != nil {
		panic("testsandbox: " + err.Error())
	}
	f, err := os.Open(s.LogPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	var calls []MoCall
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var c MoCall
		if err := json.Unmarshal(sc.Bytes(), &c); err == nil {
			calls = append(calls, c)
		}
	}
	return calls
}

// RealCalls returns recorded calls that were not dry runs.
func (s *Sandbox) RealCalls() []MoCall {
	var out []MoCall
	for _, c := range s.Calls() {
		if len(c.Args) > 0 && c.Args[0] == "clean" && (len(c.Args) != 2 || c.Args[1] != "--dry-run") {
			out = append(out, c)
		}
	}
	return out
}

// DryRunCalls returns recorded dry-run calls.
func (s *Sandbox) DryRunCalls() []MoCall {
	var out []MoCall
	for _, c := range s.Calls() {
		if len(c.Args) == 2 && c.Args[0] == "clean" && c.Args[1] == "--dry-run" {
			out = append(out, c)
		}
	}
	return out
}

// WaitForPID waits until path contains a PID, returning it.
func (s *Sandbox) WaitForPID(path string) (int, error) {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				return pid, nil
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0, fmt.Errorf("testsandbox: pid file %s was not written", path)
}

// KillPID ends a process started by the fake mo (used to simulate the OS
// ending it or to clean up a hanging fake).
func KillPID(pid int) {
	if pid <= 0 {
		return
	}
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

// CheckEnv verifies the overridden environment points inside the sandbox.
func (s *Sandbox) CheckEnv() error {
	for _, k := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "BURROW_SANDBOX_ROOT"} {
		v := os.Getenv(k)
		if v == "" {
			return fmt.Errorf("%s is not set", k)
		}
		if err := s.Check(v); err != nil {
			return fmt.Errorf("%s=%s: %w", k, v, err)
		}
	}
	return nil
}

func normalizePath(p string) string {
	return strings.ToLower(filepath.Clean(p))
}

// resolveDeep follows junctions and symlinks along every existing component
// of p (filepath.EvalSymlinks alone does not resolve Windows junctions). The
// leaf may be missing: only existing links are replaced.
func resolveDeep(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	var cur string
	if strings.HasPrefix(vol, `\\`) {
		cur = vol + string(filepath.Separator)
	} else {
		cur = vol + string(filepath.Separator)
	}
	parts := strings.Split(rest, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		for hops := 0; hops < 40; hops++ {
			target, rerr := os.Readlink(next)
			if rerr != nil {
				break
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(next), target)
			}
			// Re-resolve the target's own components too.
			resolved, rerr2 := resolveDeepShallow(filepath.Clean(target))
			if rerr2 != nil {
				return "", rerr2
			}
			next = resolved
		}
		cur = next
	}
	return filepath.Clean(cur), nil
}

func resolveDeepShallow(abs string) (string, error) {
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		if target, err := os.Readlink(next); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(next), target)
			}
			next = filepath.Clean(target)
		}
		cur = next
	}
	return filepath.Clean(cur), nil
}

// Check returns an error when p resolves outside the sandbox root or equals
// or contains the real user profile.
func (s *Sandbox) Check(p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("empty path")
	}
	resolved, err := resolveDeep(p)
	if err != nil {
		return fmt.Errorf("cannot resolve %q: %v", p, err)
	}
	rootResolved, err := resolveDeep(s.Root)
	if err != nil {
		return fmt.Errorf("cannot resolve sandbox root: %v", err)
	}
	np := normalizePath(resolved)
	nr := normalizePath(rootResolved)
	rel, err := filepath.Rel(nr, np)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q resolves to %q, outside sandbox root %q", p, resolved, rootResolved)
	}
	if s.realProfile != "" {
		rp := normalizePath(mustResolve(s.realProfile))
		if np == rp || strings.HasPrefix(rp, np+string(filepath.Separator)) {
			return fmt.Errorf("path %q resolves to %q, which equals or contains the real user profile", p, resolved)
		}
	}
	return nil
}

func mustResolve(p string) string {
	if r, err := resolveDeep(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// Guard aborts the test (panics) when op on path is not inside the sandbox.
// Production seams accept this shape so a stray real path fails loudly.
func (s *Sandbox) Guard(op, p string) error {
	if err := s.Check(p); err != nil {
		msg := fmt.Sprintf("SANDBOX GUARD ABORT: %s %q: %v", op, p, err)
		panic(msg)
	}
	return nil
}

// GuardPanic has the guard's function signature: it panics on violation.
func (s *Sandbox) GuardPanic(op, p string) {
	_ = s.Guard(op, p)
}

// --- Guarded filesystem helpers ---

func (s *Sandbox) check(op, p string) {
	if err := s.Guard(op, p); err != nil {
		panic(err)
	}
}

func (s *Sandbox) WriteFile(p string, data []byte, perm os.FileMode) error {
	s.check("write", p)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, perm)
}

func (s *Sandbox) ReadFile(p string) ([]byte, error) {
	s.check("read", p)
	return os.ReadFile(p)
}

func (s *Sandbox) MkdirAll(p string, perm os.FileMode) error {
	s.check("mkdir", p)
	return os.MkdirAll(p, perm)
}

func (s *Sandbox) Remove(p string) error {
	s.check("remove", p)
	return os.Remove(p)
}

func (s *Sandbox) RemoveAll(p string) error {
	s.check("remove", p)
	return os.RemoveAll(p)
}

func (s *Sandbox) Rename(oldp, newp string) error {
	s.check("rename", oldp)
	s.check("rename", newp)
	return os.Rename(oldp, newp)
}

func (s *Sandbox) Path(rel ...string) string {
	return filepath.Join(append([]string{s.Root}, rel...)...)
}

// OutsideDir creates a temp directory in the real temp folder (captured
// before TEMP was redirected), for tests that need a path outside the sandbox.
func (s *Sandbox) OutsideDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(s.realTemp, "burrow-outside-")
	if err != nil {
		t.Fatalf("testsandbox: outside dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// --- Fake Recycle Bin and registry (interfaces for later stages) ---

// RecycleBin is the seam for moving files to the Recycle Bin.
type RecycleBin interface {
	Recycle(paths []string) ([]string, error)
}

// Registry is the small read/delete seam used by uninstall flows.
type Registry interface {
	GetString(key, name string) (string, bool, error)
	DeleteKey(key string) error
}

// FakeRecycle only moves files inside the sandbox root into Root\recycle.
type FakeRecycle struct {
	sb    *Sandbox
	moved []string
}

func NewFakeRecycle(sb *Sandbox) *FakeRecycle { return &FakeRecycle{sb: sb} }

func (f *FakeRecycle) Recycle(paths []string) ([]string, error) {
	var names []string
	for _, p := range paths {
		if err := f.sb.Check(p); err != nil {
			return names, err
		}
		st, err := os.Lstat(p)
		if err != nil {
			return names, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return names, fmt.Errorf("fake recycle: refusing reparse point %s", p)
		}
		dest := filepath.Join(f.sb.Root, "recycle", filepath.Base(p))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return names, err
		}
		if err := os.Rename(p, dest); err != nil {
			return names, err
		}
		f.moved = append(f.moved, p)
		names = append(names, filepath.Base(dest))
	}
	return names, nil
}

func (f *FakeRecycle) Requests() []string { return append([]string{}, f.moved...) }

// FakeRegistry is an in-memory registry fake.
type FakeRegistry struct {
	mu   sync.Mutex
	Data map[string]map[string]string
	// FailSubKeys makes SubKeys return an error (ownership fail-closed tests).
	FailSubKeys bool
}

func NewFakeRegistry() *FakeRegistry { return &FakeRegistry{Data: map[string]map[string]string{}} }

func (r *FakeRegistry) GetString(key, name string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.Data[key][name]
	return v, ok, nil
}

func (r *FakeRegistry) DeleteKey(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.Data, key)
	return nil
}
