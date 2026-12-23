package clean

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/mole"
	"Burrow/internal/testsandbox"
)

// otherInstance builds a second manager with its own mole client, as a second
// Burrow window/process would have, sharing the same data folder.
func otherInstance(h *harness) *Manager {
	cfg := h.mgr.cfg
	cfg.Client = &mole.Client{MoPath: h.client.MoPath, ExtraEnv: h.client.ExtraEnv, CleanListPath: h.client.CleanListPath}
	return New(cfg)
}

func TestSecondManagerCreatedBeforeRunIsRefused(t *testing.T) {
	h := newHarness(t)
	release := filepath.Join(h.sb.Root, "release")
	pidFile := filepath.Join(h.sb.Root, "pid")
	h.setMo(t, testsandbox.MoConfig{WaitReleaseFile: release, PidFile: pidFile})
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("go"), 0o644) })

	b := otherInstance(h) // window B exists before A starts a clean
	stB, err := b.PrepareClean(context.Background())
	if err != nil {
		t.Fatalf("B preview before any run: %v", err)
	}
	stA, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(stA.Preview.ID); err != nil {
		t.Fatalf("A confirm: %v", err)
	}
	// Refused even before mo has a PID (marker pid 0): the run lock is held.
	if _, err := b.ConfirmClean(stB.Preview.ID); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("B confirm during A's run err = %v", err)
	}
	if _, err := h.sb.WaitForPID(pidFile); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ConfirmClean(stB.Preview.ID); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("B confirm with live marker err = %v", err)
	}
	if _, err := b.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("B prepare during A's run err = %v", err)
	}
	if n := len(h.sb.RealCalls()); n != 1 {
		t.Fatalf("real clean calls = %d, want 1", n)
	}
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.waitRunDone(t)
	// Lock freed after the run: B can preview and clean again; no notice for
	// another instance's finished run.
	st, err := b.PrepareClean(context.Background())
	if err != nil {
		t.Fatalf("B prepare after A finished: %v", err)
	}
	if b.Interrupted() != nil {
		t.Fatalf("A's finished run must not show as interrupted in B: %+v", b.Interrupted())
	}
	if _, err := b.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("B confirm after A finished: %v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for b.GetState().Phase != PhaseDone {
		if time.Now().After(deadline) {
			t.Fatal("B run did not finish")
		}
		time.Sleep(15 * time.Millisecond)
	}
	if n := len(h.sb.RealCalls()); n != 2 {
		t.Fatalf("real clean calls = %d, want 2", n)
	}
	h.assertOnlyAllowedMoCalls(t)
}

func TestMarkerFromOtherInstanceAfterCreateBlocks(t *testing.T) {
	h := newHarness(t)
	b := otherInstance(h) // created before the other instance's marker exists
	pidFile := filepath.Join(h.sb.Root, "earlier.pid")
	h.setMo(t, testsandbox.MoConfig{HangRealMs: 30000, PidFile: pidFile})
	cmd := exec.Command(h.sb.MoPath, "clean")
	cmd.Env = append(os.Environ(), h.sb.MoEnv()...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid, err := h.sb.WaitForPID(pidFile)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}
	t.Cleanup(func() { testsandbox.KillPID(pid); _ = cmd.Wait() })
	info, err := DefaultProcessInfo(pid)
	if err != nil {
		t.Fatal(err)
	}
	writeMarkerFile(t, h, markerFile{State: "running", StartTime: "2026-12-23T09:00:00Z", PID: pid,
		ImagePath: info.ImagePath, ProcessStart: info.StartTime.UTC().Format(time.RFC3339Nano)})
	calls := len(h.sb.Calls())
	if _, err := b.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("B prepare with marker written after create err = %v", err)
	}
	if _, err := b.ConfirmClean("p-any"); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("B confirm err = %v", err)
	}
	if len(h.sb.Calls()) != calls {
		t.Fatal("no mo command may run while another instance's clean is alive")
	}
}

// TestHelperHoldRunLock is run as a child process: it holds the run lock like
// another Burrow process would, until killed.
func TestHelperHoldRunLock(t *testing.T) {
	path := os.Getenv("BURROW_TEST_HOLD_LOCK")
	if path == "" {
		t.Skip("helper process only")
	}
	lk, err := acquireRunLock(path)
	if err != nil {
		os.Exit(3)
	}
	_ = os.WriteFile(os.Getenv("BURROW_TEST_LOCK_READY"), []byte("ok"), 0o644)
	time.Sleep(60 * time.Second)
	lk.release()
}

func TestRunLockOtherProcessCrashAndStaleFile(t *testing.T) {
	h := newHarness(t)
	b := otherInstance(h)
	lockPath := filepath.Join(h.dataDir, "clean-run.lock")
	if err := h.sb.MkdirAll(h.dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(h.sb.Root, "lock-ready")
	if err := h.sb.Check(lockPath); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestHelperHoldRunLock$")
	child.Env = append(os.Environ(), "BURROW_TEST_HOLD_LOCK="+lockPath, "BURROW_TEST_LOCK_READY="+ready)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill(); _ = child.Wait() })
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("helper did not take the lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Another process holds the lock: no preview, no real clean.
	if _, err := b.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("prepare while other process holds lock err = %v", err)
	}
	if len(h.sb.Calls()) != 0 {
		t.Fatal("mo ran while another process held the lock")
	}
	// Simulate a crash of the holder: Windows frees the lock with the process.
	_ = child.Process.Kill()
	_ = child.Wait()
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("stale lock file should remain for this test: %v", err)
	}
	st, err := b.PrepareClean(context.Background())
	if err != nil {
		t.Fatalf("stale lock file without holder must not block: %v", err)
	}
	if _, err := b.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("confirm after holder crashed: %v", err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for b.GetState().Phase != PhaseDone {
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
		time.Sleep(15 * time.Millisecond)
	}
	if n := len(h.sb.RealCalls()); n != 1 {
		t.Fatalf("real calls = %d", n)
	}
}

func TestRunLockHeldInProcessRefusesConfirmAndFreesOnRefusal(t *testing.T) {
	h := newHarness(t)
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	other, held, err := otherInstance(h).acquireRun()
	if err != nil || held || other == nil {
		t.Fatalf("acquire: %v held=%v", err, held)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("confirm while lock held err = %v", err)
	}
	other.release()
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("real clean ran while lock was held")
	}
	// A refused confirm (stale preview id) must not keep the lock.
	if _, err := h.mgr.ConfirmClean("p-wrong"); err == nil {
		t.Fatal("wrong id accepted")
	}
	lk, held, err := otherInstance(h).acquireRun()
	if err != nil || held {
		t.Fatalf("lock leaked after refused confirm: %v held=%v", err, held)
	}
	lk.release()
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("confirm after lock freed: %v", err)
	}
	h.waitRunDone(t)
	lk, held, err = otherInstance(h).acquireRun()
	if err != nil || held {
		t.Fatalf("lock not freed after run: %v held=%v", err, held)
	}
	lk.release()
}

func TestConfirmRefusesEqualSizeWhitelistEdit(t *testing.T) {
	h := newHarness(t)
	if err := h.sb.WriteFile(h.whitePath, []byte("C:\\keep\\a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.sb.WriteFile(h.whitePath, []byte("C:\\keep\\b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err == nil || !strings.Contains(err.Error(), "protected list changed") {
		t.Fatalf("equal-size edit confirm err = %v", err)
	}
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("real clean ran after an equal-size edit")
	}
}

func TestRealCleanHeldPastThreeSecondsStaysAlive(t *testing.T) {
	h := newHarness(t)
	release := filepath.Join(h.sb.Root, "release")
	pidFile := filepath.Join(h.sb.Root, "pid")
	h.setMo(t, testsandbox.MoConfig{WaitReleaseFile: release, PidFile: pidFile})
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("go"), 0o644) })
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.client.Timeout = 50 * time.Millisecond
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatal(err)
	}
	pid, err := h.sb.WaitForPID(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3500 * time.Millisecond)
	if !mole.ProcessAlive(pid) || h.mgr.GetState().Phase != PhaseRunning {
		t.Fatal("real clean was stopped before release: a timeout exists")
	}
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if done := h.waitRunDone(t); done.Run.Status != "ok" {
		t.Fatalf("run = %+v", done.Run)
	}
}
