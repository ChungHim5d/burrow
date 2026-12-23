package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"Burrow/internal/mole"
	"Burrow/internal/update"
)

const testReleasesJSON = `[
  {"tag_name":"V1.78.0","body":"Mac only","draft":false,"prerelease":false},
  {"tag_name":"V1.49.0-windows","body":"Windows notes","draft":false,"prerelease":false},
  {"tag_name":"V1.48.0-windows","body":"Current","draft":false,"prerelease":false},
  {"tag_name":"v1.30.0-windows","body":"Old","draft":false,"prerelease":false}
]`

type testCall struct {
	exe  string
	args []string
}

type testRunner struct {
	mu      sync.Mutex
	calls   []testCall
	started chan testCall
	release chan struct{}
}

func (r *testRunner) Run(ctx context.Context, exe string, args []string) (string, error) {
	c := testCall{exe, append([]string{}, args...)}
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
	if r.started != nil {
		r.started <- c
	}
	if r.release != nil {
		select {
		case <-r.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "", nil
}

func (r *testRunner) snapshot() []testCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]testCall{}, r.calls...)
}

type updateHarness struct {
	app      *App
	runner   *testRunner
	events   *[]string
	fetchErr error
	mu       sync.Mutex
	fetches  int
	verCalls int
	before   string // mo --version text on the first call after RunUpdate
	after    string // mo --version text on later calls
}

func newUpdateHarness(t *testing.T) *updateHarness {
	t.Helper()
	h := &updateHarness{
		runner: &testRunner{}, events: &[]string{},
		before: "Mole version 1.48.0\r\nInstall: Scoop",
		after:  "Mole version 1.48.0\r\nInstall: Scoop",
	}
	a := NewApp()
	t.Cleanup(a.stopAll)
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	h.app = a
	a.updateChecker = &update.Checker{
		Now: func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
		Fetch: func(context.Context) ([]byte, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.fetches++
			if h.fetchErr != nil {
				return nil, h.fetchErr
			}
			return []byte(testReleasesJSON), nil
		},
		StatePath: filepath.Join(t.TempDir(), "update-check.json"),
	}
	a.updateRunner = h.runner
	a.moPathFn = func() (string, error) { return `C:\Users\me\scoop\shims\mo.exe`, nil }
	a.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.verCalls++
		if h.verCalls == 1 {
			return mole.VersionInfo{Raw: h.before}, nil
		}
		return mole.VersionInfo{Raw: h.after}, nil
	}
	a.updateStopFn = func() { *h.events = append(*h.events, "stop") }
	a.updateChecksFn = func(context.Context) map[string]error {
		return map[string]error{"status": nil, "disk": nil, "apps": nil, "history": nil}
	}
	return h
}

// resetVersions starts a fresh before/after sequence for the next RunUpdate.
func (h *updateHarness) resetVersions(before, after string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.verCalls = 0
	h.before, h.after = before, after
}

func waitUntil(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestBurrowVersionMatchesWailsJSON(t *testing.T) {
	data, err := os.ReadFile("wails.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
		} `json:"info"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Info.ProductVersion != BurrowVersion {
		t.Fatalf("wails.json info.productVersion = %q, BurrowVersion = %q", cfg.Info.ProductVersion, BurrowVersion)
	}
	if NewApp().Version() != BurrowVersion {
		t.Fatal("Version binding does not match BurrowVersion")
	}
}

func TestNoUpdateCommandsWithoutClickAndProgress(t *testing.T) {
	h := newUpdateHarness(t)
	h.runner.started = make(chan testCall, 4)
	h.runner.release = make(chan struct{})

	// Everything the app does on its own: none of it may run an update command.
	init := h.app.Init()
	if init.BurrowVersion == "" {
		t.Fatal("missing BurrowVersion in Init")
	}
	_ = h.app.Version()
	_ = h.app.GetUpdateState()
	st := h.app.CheckUpdate(false)
	if st.Notice == nil || st.Notice.Available != "1.49.0" {
		t.Fatalf("check notice = %+v (checkMessage %q)", st.Notice, st.CheckMessage)
	}
	st = h.app.CheckUpdate(true) // Check now
	if st.Notice == nil || st.Notice.Available != "1.49.0" {
		t.Fatalf("check now notice = %+v", st.Notice)
	}
	if len(h.runner.snapshot()) != 0 || len(*h.events) != 0 {
		t.Fatalf("update command ran without a click: %v %v", h.runner.snapshot(), *h.events)
	}

	// Simulated click on the dialog's Update button.
	h.resetVersions("Mole version 1.48.0\r\nInstall: Scoop", "Mole version 1.49.0\r\nInstall: Scoop")
	if err := h.app.RunUpdate(); err != nil {
		t.Fatalf("RunUpdate: %v", err)
	}
	select {
	case <-h.runner.started:
	case <-time.After(3 * time.Second):
		t.Fatal("update command did not start after the click")
	}
	mid := h.app.GetUpdateState()
	if !mid.Busy || mid.Progress == "" {
		t.Fatalf("progress not shown while updating: %+v", mid)
	}
	close(h.runner.release)
	waitUntil(t, 3*time.Second, "update finish", func() bool { return !h.app.GetUpdateState().Busy })

	want := []testCall{
		{"scoop", []string{"update"}},
		{"scoop", []string{"update", "mole"}},
	}
	if got := h.runner.snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("runner calls = %#v, want %#v", got, want)
	}
	if len(*h.events) == 0 || (*h.events)[0] != "stop" {
		t.Fatalf("mo processes were not stopped before the update: %v", *h.events)
	}
	done := h.app.GetUpdateState()
	if done.Message != "Mole is now 1.49.0." || done.Error != "" || done.Notice != nil {
		t.Fatalf("finished state = %+v", done)
	}
}

func TestUpdateTypeWiringWinGetGitOther(t *testing.T) {
	cases := []struct {
		name    string
		path    string
		version string // after update
		want    []testCall
	}{
		{
			name:    "winget",
			path:    `C:\Users\me\AppData\Local\Microsoft\WinGet\Packages\tw93.MoleCLI_x\mo.exe`,
			version: "Mole version 1.49.0",
			want:    []testCall{{"winget", []string{"upgrade", "tw93.MoleCLI"}}},
		},
		{
			name:    "other",
			path:    `C:\tools\mo.exe`,
			version: "Mole version 1.48.0",
			want:    nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newUpdateHarness(t)
			h.app.moPathFn = func() (string, error) { return c.path, nil }
			h.resetVersions("Mole version 1.48.0\r\nInstall: Portable", c.version)
			if st := h.app.CheckUpdate(false); st.Notice == nil {
				t.Fatalf("no notice: %+v", st)
			}
			h.resetVersions("Mole version 1.48.0\r\nInstall: Portable", c.version)
			if err := h.app.RunUpdate(); err != nil {
				t.Fatalf("RunUpdate: %v", err)
			}
			waitUntil(t, 3*time.Second, "update finish", func() bool { return !h.app.GetUpdateState().Busy })
			got := h.runner.snapshot()
			if c.want == nil {
				if len(got) != 0 || len(*h.events) != 0 {
					t.Fatalf("Other install ran commands: %v events %v", got, *h.events)
				}
				if h.app.GetUpdateState().Message != update.OtherInstructions {
					t.Fatalf("message = %q", h.app.GetUpdateState().Message)
				}
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("runner calls = %#v, want %#v", got, c.want)
			}
			if len(*h.events) == 0 || (*h.events)[0] != "stop" {
				t.Fatalf("missing stop before update: %v", *h.events)
			}
		})
	}
}

func TestOfflineCheckDoesNothing(t *testing.T) {
	h := newUpdateHarness(t)
	h.fetchErr = update.ErrOffline
	st := h.app.CheckUpdate(false)
	if st.Notice != nil || st.CheckMessage != "" {
		t.Fatalf("automatic offline check should do nothing: %+v", st)
	}
	statePath := h.app.updateChecker.StatePath
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("offline check wrote state file: %v", err)
	}
	// A manual "Check now" may say it could not check, but still shows no notice.
	st = h.app.CheckUpdate(true)
	if st.Notice != nil || !strings.Contains(st.CheckMessage, "Could not check") {
		t.Fatalf("manual offline check = %+v", st)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("manual offline check wrote state file: %v", err)
	}
	// Rate-limited behaves the same: no notice, nothing cached, no error shown
	// by an automatic check.
	h2 := newUpdateHarness(t)
	h2.fetchErr = update.ErrRateLimited
	if st := h2.app.CheckUpdate(false); st.Notice != nil || st.CheckMessage != "" {
		t.Fatalf("rate-limited check = %+v", st)
	}
	if _, err := os.Stat(h2.app.updateChecker.StatePath); !os.IsNotExist(err) {
		t.Fatalf("rate-limited check wrote state file: %v", err)
	}
	// No update may start when no notice exists.
	if err := h.app.RunUpdate(); err == nil {
		t.Fatal("RunUpdate should refuse without a notice")
	}
	if len(h.runner.snapshot()) != 0 {
		t.Fatalf("runner called offline: %v", h.runner.snapshot())
	}
}

func TestPackageManagerLacksNewVersion(t *testing.T) {
	h := newUpdateHarness(t)
	h.app.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		return mole.VersionInfo{Raw: "Mole version 1.48.0\r\nInstall: Scoop"}, nil
	}
	if st := h.app.CheckUpdate(false); st.Notice == nil {
		t.Fatalf("no notice: %+v", st)
	}
	if err := h.app.RunUpdate(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, "update finish", func() bool { return !h.app.GetUpdateState().Busy })
	st := h.app.GetUpdateState()
	if !strings.Contains(st.Message, "Scoop does not have Mole 1.49.0 yet") {
		t.Fatalf("message = %q", st.Message)
	}
	if st.Notice == nil {
		t.Fatal("notice should stay while the update was not installed")
	}
}

func TestBrokenScreenDisabledOnly(t *testing.T) {
	h := newUpdateHarness(t)
	h.app.updateChecksFn = func(context.Context) map[string]error {
		return map[string]error{
			"status":  nil,
			"disk":    errors.New("mole: analyze: invalid JSON"),
			"apps":    nil,
			"history": nil,
		}
	}
	if st := h.app.CheckUpdate(false); st.Notice == nil {
		t.Fatalf("no notice: %+v", st)
	}
	h.resetVersions("Mole version 1.48.0\r\nInstall: Scoop", "Mole version 1.49.0\r\nInstall: Scoop")
	if err := h.app.RunUpdate(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, "update finish", func() bool { return !h.app.GetUpdateState().Busy })
	st := h.app.GetUpdateState()
	if len(st.Disabled) != 1 {
		t.Fatalf("disabled = %v, want only disk", st.Disabled)
	}
	msg := st.Disabled["disk"]
	if !strings.Contains(msg, "Disk is disabled") || !strings.Contains(msg, "invalid JSON") {
		t.Fatalf("disk explanation = %q", msg)
	}
	if got := h.app.Init().Disabled; len(got) != 1 || got["disk"] == "" {
		t.Fatalf("Init disabled = %v", got)
	}
}

func TestUpdateCommandFailureReported(t *testing.T) {
	h := newUpdateHarness(t)
	h.runner = &testRunner{}
	h.app.updateRunner = h.runner
	// Simulate a failing scoop by replacing Run through a tiny wrapper.
	h.app.updateRunner = failingRunner{}
	if st := h.app.CheckUpdate(false); st.Notice == nil {
		t.Fatalf("no notice: %+v", st)
	}
	if err := h.app.RunUpdate(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, "update finish", func() bool { return !h.app.GetUpdateState().Busy })
	st := h.app.GetUpdateState()
	if st.Error == "" || !strings.Contains(st.Message, "did not finish") {
		t.Fatalf("failed update state = %+v", st)
	}
}

type failingRunner struct{}

func (failingRunner) Run(context.Context, string, []string) (string, error) {
	return "access denied", errors.New("exit status 1")
}
