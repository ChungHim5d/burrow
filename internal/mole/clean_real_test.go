package mole

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanRealRunsCleanOnlyAndParses(t *testing.T) {
	var startedPID int
	var lines []string
	res := fakeClient(t, "clean-real").CleanReal(func(pid int) { startedPID = pid }, func(l string) { lines = append(lines, l) })
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("CleanReal: err=%v exit=%d", res.Err, res.ExitCode)
	}
	if startedPID <= 0 {
		t.Fatalf("onStart pid = %d", startedPID)
	}
	if !strings.Contains(res.Output, "Cleanup complete") || strings.Contains(res.Output, "\x1b[") {
		t.Fatalf("output = %q", res.Output)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "Removed:") {
		t.Fatalf("streamed lines missing summary: %v", lines)
	}
	s := ParseCleanReal(res.Output)
	if !s.Completed || !s.RemovedLineFound {
		t.Fatalf("summary flags = %+v", s)
	}
	if !s.RemovedBytes.OK || s.RemovedBytes.Value != int64(7759462) {
		t.Fatalf("removed bytes = %+v", s.RemovedBytes)
	}
	if !s.RemovedItems.OK || s.RemovedItems.Value != 3 {
		t.Fatalf("removed items = %+v", s.RemovedItems)
	}
	if len(s.Items) != 1 || s.Items[0].Name != "Temporary files" || s.Items[0].Section != "User essentials" {
		t.Fatalf("items = %+v", s.Items)
	}
	if s.Items[0].Count.Value != 3 || !s.Items[0].Bytes.OK {
		t.Fatalf("item = %+v", s.Items[0])
	}
	if s.FreeSpaceText != "100.01GB" {
		t.Fatalf("free space = %q", s.FreeSpaceText)
	}
}

func TestCleanRealForcesDryRunOff(t *testing.T) {
	res := fakeClient(t, "clean-real-env", "MOLE_DRY_RUN=1").CleanReal(nil, nil)
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("err=%v exit=%d", res.Err, res.ExitCode)
	}
	if strings.TrimSpace(res.Output) != "MOLE_DRY_RUN=0" {
		t.Fatalf("real clean environment = %q, want MOLE_DRY_RUN=0", res.Output)
	}
}

func TestCleanDryRunSetsDryRunEnv(t *testing.T) {
	dir := t.TempDir()
	listPath := filepath.Join(dir, "clean-list.txt")
	c := fakeClient(t, "clean-dry-env", "MOLE_FAKE_LIST="+listPath)
	c.CleanListPath = listPath
	res, err := c.CleanDryRun(context.Background())
	if err != nil {
		t.Fatalf("CleanDryRun: %v", err)
	}
	if strings.TrimSpace(res.Text) != "MOLE_DRY_RUN=1" {
		t.Fatalf("dry run environment = %q, want MOLE_DRY_RUN=1", res.Text)
	}
}

func TestCleanRealHangNoTimeoutAndKillRefused(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	// Short sleep first: a tiny Timeout must not kill the real run.
	c := fakeClient(t, "clean-real-hang", "MOLE_FAKE_PID="+pidFile, "MOLE_FAKE_SLEEP_MS=700")
	c.Timeout = 50 * time.Millisecond
	start := time.Now()
	res := c.CleanReal(nil, nil)
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("short real clean: err=%v exit=%d", res.Err, res.ExitCode)
	}
	if elapsed := time.Since(start); elapsed < 600*time.Millisecond {
		t.Fatalf("real clean ended after %s; timeout may have killed it", elapsed)
	}

	// Long sleep: KillAll and SetMoPath are refused while running.
	_ = os.Remove(pidFile)
	c2 := fakeClient(t, "clean-real-hang", "MOLE_FAKE_PID="+pidFile, "MOLE_FAKE_SLEEP_MS=60000")
	done := make(chan CleanRealResult, 1)
	started := make(chan int, 1)
	go func() {
		done <- c2.CleanReal(func(pid int) { started <- pid }, nil)
	}()
	var pid int
	select {
	case pid = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("real clean did not start")
	}
	if c2.KillAll() == nil {
		t.Fatal("KillAll must be refused while a real clean runs")
	} else if !errors.Is(c2.KillAll(), ErrCleanRunning) {
		t.Fatalf("KillAll err = %v", c2.KillAll())
	}
	if err := c2.SetMoPath(`C:\elsewhere\mo.exe`); !errors.Is(err, ErrCleanRunning) {
		t.Fatalf("SetMoPath err = %v, want ErrCleanRunning", err)
	}
	if !c2.CleanRunning() {
		t.Fatal("CleanRunning should be true")
	}
	if !processAlive(pid) {
		t.Fatalf("fake mo %d should still be running (no timeout kill)", pid)
	}
	// Simulate Windows ending the process.
	KillPIDForTest(pid)
	select {
	case res := <-done:
		if res.Err == nil && res.ExitCode == 0 {
			t.Fatalf("killed process should return non-zero exit: %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("CleanReal did not return after the process was ended")
	}
	if c2.CleanRunning() {
		t.Fatal("CleanRunning should be false after finish")
	}
	if err := c2.KillAll(); err != nil {
		t.Fatalf("KillAll after finish: %v", err)
	}
	if err := c2.SetMoPath(`C:\elsewhere\mo.exe`); err != nil {
		t.Fatalf("SetMoPath after finish: %v", err)
	}
}

func KillPIDForTest(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
}

func TestCleanRealNonZeroAndGarbage(t *testing.T) {
	res := fakeClient(t, "clean-real-fail").CleanReal(nil, nil)
	if res.Err != nil || res.ExitCode != 1 {
		t.Fatalf("fail result = %+v", res)
	}
	s := ParseCleanReal(res.Output)
	if s.ErrorLines != 1 || s.Completed || s.RemovedLineFound {
		t.Fatalf("fail summary = %+v", s)
	}
	g := fakeClient(t, "clean-real-garbage").CleanReal(nil, nil)
	if g.Err != nil || g.ExitCode != 0 {
		t.Fatalf("garbage result = %+v", g)
	}
	gs := ParseCleanReal(g.Output)
	if len(gs.Items) != 0 || gs.Completed || gs.RemovedLineFound || gs.RemovedBytes.OK {
		t.Fatalf("garbage summary = %+v", gs)
	}
}

func TestParseCleanRealSentences(t *testing.T) {
	clean := "======\nCleanup complete\nSystem was already clean; no additional space freed.\nFree space: 50.0GB\n======\n"
	s := ParseCleanReal(clean)
	if !s.Completed || !s.NothingFound || s.RemovedLineFound {
		t.Fatalf("clean summary = %+v", s)
	}
	none := "======\nCleanup complete\nNo significant reclaimable space detected.\nFree space: 50.0GB\n======\n"
	s = ParseCleanReal(none)
	if !s.NothingFound {
		t.Fatalf("no-space summary = %+v", s)
	}
	tool := "======\nCleanup complete\nTool cache cleanup completed.\nFree space: 50.0GB\n======\n"
	s = ParseCleanReal(tool)
	if !s.ToolCacheDone || s.NothingFound {
		t.Fatalf("tool summary = %+v", s)
	}
	// Single-path result line and a line with no items.
	mixed := "➤ Applications\n  ✓ Custom folder (12.5MB)\n  ✓ Nothing to tidy\n======\nCleanup complete\nRemoved: 12.5MB | Items: 1\n"
	s = ParseCleanReal(mixed)
	if len(s.Items) != 1 || s.Items[0].Name != "Custom folder" || s.Items[0].Count.Value != 1 || s.Items[0].Bytes.Value != int64(13107200) {
		t.Fatalf("mixed items = %+v", s.Items)
	}
}

func TestCleanRealHangBeyondTwoSecondsWithControlledRelease(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	release := filepath.Join(dir, "release")
	c := fakeClient(t, "clean-real-release", "MOLE_FAKE_PID="+pidFile, "MOLE_FAKE_RELEASE="+release)
	c.Timeout = 50 * time.Millisecond
	done := make(chan CleanRealResult, 1)
	start := time.Now()
	go func() { done <- c.CleanReal(nil, nil) }()
	pid := waitForPID(t, pidFile)
	// Hold for longer than a 2 s timeout-kill mutation, without sleeping past
	// the controlled release: poll and fail immediately if mo exits early.
	holdUntil := time.Now().Add(2300 * time.Millisecond)
	for time.Now().Before(holdUntil) {
		select {
		case res := <-done:
			t.Fatalf("real clean returned before release after %s: %+v", time.Since(start), res)
		default:
		}
		if !processAlive(pid) {
			t.Fatalf("fake mo %d was killed before release (a timeout or kill timer fired)", pid)
		}
		if !c.CleanRunning() {
			t.Fatal("CleanRunning must stay true while mo cleans")
		}
		time.Sleep(40 * time.Millisecond)
	}
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-done:
		if res.Err != nil || res.ExitCode != 0 {
			t.Fatalf("after release: err=%v exit=%d", res.Err, res.ExitCode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("real clean did not finish after release")
	}
	if elapsed := time.Since(start); elapsed < 2200*time.Millisecond {
		t.Fatalf("real clean finished after %s; expected it to wait for release", elapsed)
	}
	if c.CleanRunning() {
		t.Fatal("CleanRunning should be false after finish")
	}
}

func TestCleanRealWaitDelayFinishesAfterMoExitsWithChildHoldingOutput(t *testing.T) {
	if DefaultCleanWaitDelay != 30*time.Second {
		t.Fatalf("DefaultCleanWaitDelay = %s, want 30s", DefaultCleanWaitDelay)
	}
	dir := t.TempDir()
	childPID := filepath.Join(dir, "child.pid")
	c := fakeClient(t, "clean-real-orphan", "MOLE_FAKE_CHILD_PID="+childPID)
	c.CleanWaitDelay = 250 * time.Millisecond
	start := time.Now()
	res := c.CleanReal(nil, nil)
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("CleanReal waited %s after mo exited; WaitDelay did not apply", elapsed)
	}
	if elapsed < 200*time.Millisecond {
		t.Fatalf("CleanReal returned before WaitDelay (%s); pipe probably closed early", elapsed)
	}
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("orphan result: err=%v exit=%d", res.Err, res.ExitCode)
	}
	if !strings.Contains(res.Output, "Cleanup complete") {
		t.Fatalf("output lost: %q", res.Output)
	}
	pid := waitForPID(t, childPID)
	t.Cleanup(func() { KillPIDForTest(pid) })
	if !processAlive(pid) {
		t.Fatal("WaitDelay must not kill the child process; it only stops waiting for its output")
	}
	if c.CleanRunning() {
		t.Fatal("CleanRunning should be false after mo exited")
	}
}

func TestCleanWaitDelayNeverStopsRunningMo(t *testing.T) {
	c := fakeClient(t, "clean-real-hang", "MOLE_FAKE_SLEEP_MS=700")
	c.CleanWaitDelay = 100 * time.Millisecond
	start := time.Now()
	res := c.CleanReal(nil, nil)
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("running mo was affected by WaitDelay: err=%v exit=%d", res.Err, res.ExitCode)
	}
	if elapsed := time.Since(start); elapsed < 600*time.Millisecond {
		t.Fatalf("running mo ended after %s; WaitDelay must only count after mo exits", elapsed)
	}
}

func TestCleanWaitDelayStartsOnlyAfterMoExitsWithSurvivingChild(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "mo.pid")
	childPID := filepath.Join(dir, "child.pid")
	// The child inherits mo's stdout/stderr and outlives mo. WaitDelay is much
	// shorter than mo's own run: it must not start (or kill mo) until mo exits.
	c := fakeClient(t, "clean-real-hang-with-child",
		"MOLE_FAKE_PID="+pidFile, "MOLE_FAKE_CHILD_PID="+childPID, "MOLE_FAKE_SLEEP_MS=900")
	c.CleanWaitDelay = 120 * time.Millisecond
	start := time.Now()
	res := c.CleanReal(nil, nil)
	elapsed := time.Since(start)
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("result: err=%v exit=%d", res.Err, res.ExitCode)
	}
	if elapsed < 850*time.Millisecond {
		t.Fatalf("CleanReal returned after %s, before mo exited; a child holding pipes must not mark it finished while mo lives", elapsed)
	}
	if !strings.Contains(res.Output, "Cleanup complete") {
		t.Fatalf("output lost: %q", res.Output)
	}
	cpid := waitForPID(t, childPID)
	t.Cleanup(func() { KillPIDForTest(cpid) })
	if !processAlive(cpid) {
		t.Fatal("WaitDelay must not kill a surviving child of mo")
	}
	if c.CleanRunning() {
		t.Fatal("CleanRunning should be false after mo exited")
	}
}
