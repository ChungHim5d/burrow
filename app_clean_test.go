package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/clean"
	"Burrow/internal/mole"
	"Burrow/internal/settings"
	"Burrow/internal/testsandbox"
)

var appDryRunText = "\x1b[1;35m➤ User essentials\x1b[0m\n" +
	"  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(2 items, 7.4MB dry)\x1b[0m\n" +
	"\x1b[1;35m➤ Browser caches\x1b[0m\n" +
	"  \x1b[0;33m○ \x1b[0mBrowser cache \x1b[0;33m(1 item, 55.3MB dry)\x1b[0m\n" +
	strings.Repeat("=", 70) + "\n" +
	"\x1b[0;34mDry run complete - no changes made\x1b[0m\n" +
	"Potential space: \x1b[0;32m62.7MB\x1b[0m | Items: 3\n" +
	"Free space: 100.00GB\n"

func appList(home, title string, paths ...string) string {
	return "# Mole Cleanup Preview - test\n#\n# header\n\n# " + title + "\n" + strings.Join(paths, "\n") + "\n\n"
}

func newSandboxApp(t *testing.T, cfg testsandbox.MoConfig) (*App, *testsandbox.Sandbox) {
	t.Helper()
	sb := testsandbox.New(t)
	if err := sb.SetMoConfig(cfg); err != nil {
		t.Fatalf("SetMoConfig: %v", err)
	}
	a := NewApp()
	a.cleanGuard = sb.Guard
	a.client.SetMoPath(sb.MoPath)
	a.client.ExtraEnv = sb.MoEnv()
	a.client.CleanListPath = filepath.Join(sb.Home, ".config", "mole", "clean-list.txt")
	a.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		return mole.VersionInfo{Raw: "Mole version 1.48.0\r\nInstall: Other"}, nil
	}
	t.Cleanup(func() {
		// If a test left a hanging fake mo, end it so the test process exits.
		if a.cleanMgr != nil && a.cleanMgr.Running() {
			pid := a.GetCleanState().Run
			if pid != nil && pid.PID > 0 {
				testsandbox.KillPID(pid.PID)
			}
		}
		a.stopAll()
	})
	return a, sb
}

func waitAppRun(t *testing.T, a *App) clean.StateView {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := a.GetCleanState()
		if st.Run != nil && st.Run.Status != "running" && st.Phase == clean.PhaseDone {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for clean result: %+v", st)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func startHangingClean(t *testing.T, a *App, sb *testsandbox.Sandbox, pidFile string, ms int) int {
	t.Helper()
	if err := sb.SetMoConfig(testsandbox.MoConfig{HangRealMs: ms, PidFile: pidFile}); err != nil {
		t.Fatal(err)
	}
	st, err := a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	if _, err := a.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("ConfirmClean: %v", err)
	}
	pid, err := sb.WaitForPID(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func TestBeforeCloseBlockedAndShutdownRefusedDuringClean(t *testing.T) {
	a, sb := newSandboxApp(t, testsandbox.MoConfig{})
	pidFile := filepath.Join(sb.Root, "pid")
	pid := startHangingClean(t, a, sb, pidFile, 1000)

	if !a.beforeClose(context.Background()) {
		t.Fatal("beforeClose must return true (prevent close) while a real clean runs")
	}
	if msg := a.GetCleanState().Message; !strings.Contains(msg, "Clean is still running") {
		t.Fatalf("blocked close message = %q", msg)
	}
	// Shutdown hook and stopAll must not kill the clean.
	a.shutdown(context.Background())
	a.stopAll()
	if !mole.ProcessAlive(pid) {
		t.Fatalf("fake mo %d was killed by shutdown/stopAll during clean", pid)
	}
	if !a.client.CleanRunning() {
		t.Fatal("clean should still be running")
	}
	waitAppRun(t, a)
	if a.beforeClose(context.Background()) {
		t.Fatal("beforeClose should allow closing after the clean finished")
	}
}

func TestKillAllCallersRefusedDuringClean(t *testing.T) {
	a, sb := newSandboxApp(t, testsandbox.MoConfig{})
	// Save a non-default setting first so Reset would visibly change it.
	if _, err := a.SaveSettings(settings.Settings{Theme: settings.ThemeDark, Glass: false, Start: settings.StartClean, DefaultDrive: "C", DailyCheck: false}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	dialogCalled := false
	a.chooseFileFn = func(context.Context) (string, error) {
		dialogCalled = true
		return "", nil
	}
	pidFile := filepath.Join(sb.Root, "pid")
	pid := startHangingClean(t, a, sb, pidFile, 1200)

	// Updating Mole: refused before anything runs, and the stop hook kills nothing.
	a.updateNotice = nil
	if err := a.RunUpdate(); err == nil || !strings.Contains(err.Error(), "Clean is running") {
		t.Fatalf("RunUpdate during clean err = %v", err)
	}
	a.stopForUpdate()
	if !mole.ProcessAlive(pid) {
		t.Fatal("stopForUpdate killed the clean")
	}

	// Changing Mole's location: refused before the dialog opens or mo path changes.
	beforePath, _ := a.client.Path()
	if _, err := a.ChooseMoleLocation(); err == nil || !strings.Contains(err.Error(), "Clean is running") {
		t.Fatalf("ChooseMoleLocation during clean err = %v", err)
	}
	if dialogCalled {
		t.Fatal("file dialog opened during a clean")
	}
	if afterPath, _ := a.client.Path(); afterPath != beforePath {
		t.Fatalf("mo path changed during clean: %q -> %q", beforePath, afterPath)
	}

	// Reset settings: refused before touching settings, icons or mo path.
	beforeSettings := a.ensureSettingsLoaded()
	if _, err := a.ResetSettings(); err == nil || !strings.Contains(err.Error(), "Clean is running") {
		t.Fatalf("ResetSettings during clean err = %v", err)
	}
	if got := a.ensureSettingsLoaded(); got != beforeSettings {
		t.Fatalf("settings changed during clean: %+v -> %+v", beforeSettings, got)
	}

	// Direct client seams refuse too.
	if err := a.client.KillAll(); !errors.Is(err, mole.ErrCleanRunning) {
		t.Fatalf("client.KillAll err = %v", err)
	}
	if err := a.client.SetMoPath(`C:\other\mo.exe`); !errors.Is(err, mole.ErrCleanRunning) {
		t.Fatalf("client.SetMoPath err = %v", err)
	}
	if !mole.ProcessAlive(pid) {
		t.Fatal("a kill path ended the clean process")
	}
	// Only the mocks allowed: no update runner or mo --version calls happened.
	for _, c := range sb.Calls() {
		if len(c.Args) == 2 && c.Args[0] == "clean" && c.Args[1] == "--dry-run" {
			continue
		}
		if len(c.Args) == 1 && c.Args[0] == "clean" {
			continue
		}
		t.Fatalf("unexpected mo call during clean: %q", c.Args)
	}
	waitAppRun(t, a)

	// After the clean finishes the reset works again.
	if _, err := a.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings after clean: %v", err)
	}
}

func TestBoundCleanMethodsFlowAndInterrupted(t *testing.T) {
	sb := testsandbox.New(t)
	p1 := filepath.Join(sb.Home, "AppData", "Local", "Temp", "a.tmp")
	p2 := filepath.Join(sb.Home, "AppData", "Local", "Temp", "b.tmp")
	listAll := appList(sb.Home, "Temporary files", p1, p2)
	outAfter := strings.Replace(appDryRunText, "  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(2 items, 7.4MB dry)\x1b[0m\n", "", 1)
	if err := sb.SetMoConfig(testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: appDryRunText, CleanList: listAll},
		{DryRunOutput: outAfter, CleanList: appList(sb.Home, "Other", filepath.Join(sb.Home, "other"))},
	}}); err != nil {
		t.Fatal(err)
	}
	// Stale running marker before app creation → Init reports Interrupted.
	dataDir := settings.DataDir()
	if err := sb.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker, _ := json.Marshal(map[string]any{"state": "running", "startTime": "2026-12-23T09:00:00Z", "pid": 2147483646})
	if err := sb.WriteFile(filepath.Join(dataDir, "clean-run.json"), marker, 0o644); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.cleanGuard = sb.Guard
	a.client.SetMoPath(sb.MoPath)
	a.client.ExtraEnv = sb.MoEnv()
	a.client.CleanListPath = filepath.Join(sb.Home, ".config", "mole", "clean-list.txt")
	a.settingsPath = filepath.Join(dataDir, "settings.json")
	defer a.stopAll()

	init := a.Init()
	if init.CleanInterrupted == nil || !strings.Contains(init.CleanInterrupted.Message, "interrupted") {
		t.Fatalf("Init cleanInterrupted = %+v", init.CleanInterrupted)
	}
	if err := a.AckCleanInterrupted(); err != nil {
		t.Fatalf("AckCleanInterrupted: %v", err)
	}
	if a.GetCleanState().Interrupted != nil {
		t.Fatal("interrupted should be cleared after acknowledge")
	}

	st, err := a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	if st.Phase != clean.PhaseReady || st.Preview == nil {
		t.Fatalf("state = %+v", st)
	}
	itemID := st.Preview.Sections[0].Items[0].ID
	kept, err := a.KeepItem(st.Preview.ID, itemID)
	if err != nil {
		t.Fatalf("KeepItem: %v", err)
	}
	if len(kept.Added) != 2 {
		t.Fatalf("keep added = %+v", kept)
	}
	list, err := a.ListKept()
	if err != nil {
		t.Fatalf("ListKept: %v", err)
	}
	var entryID string
	for _, e := range list.Entries {
		if e.Source == "Added by Burrow" && e.CanUndo {
			entryID = e.ID
			break
		}
	}
	if entryID == "" {
		t.Fatalf("ListKept entries = %+v", list.Entries)
	}
	undo, err := a.UndoKeep(entryID)
	if err != nil {
		t.Fatalf("UndoKeep: %v", err)
	}
	if !strings.Contains(undo.Message, "Removed") {
		t.Fatalf("undo = %+v", undo)
	}
	// Preview again and confirm the real clean through the bound method.
	st2, err := a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean 2: %v", err)
	}
	if _, err := a.ConfirmClean(st2.Preview.ID); err != nil {
		t.Fatalf("ConfirmClean: %v", err)
	}
	done := waitAppRun(t, a)
	if done.Run.Status != "ok" || done.Run.FreedSource != "mole" {
		t.Fatalf("run = %+v", done.Run)
	}
	// The real run was exactly `clean`.
	foundReal := false
	for _, c := range sb.RealCalls() {
		foundReal = true
		if len(c.Args) != 1 || c.Args[0] != "clean" {
			t.Fatalf("real clean args = %q", c.Args)
		}
	}
	if !foundReal {
		t.Fatal("real clean was not recorded")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "clean-run.json")); err != nil {
		t.Fatalf("clean-run marker missing: %v", err)
	}
}

func TestAppConfirmBlockedWhileUpdateBusy(t *testing.T) {
	a, sb := newSandboxApp(t, testsandbox.MoConfig{HangRealMs: 300})
	st, err := a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	a.updateMu.Lock()
	a.updateBusy = true
	a.updateMu.Unlock()
	if _, err := a.ConfirmClean(st.Preview.ID); err == nil || !strings.Contains(err.Error(), "being updated") {
		t.Fatalf("ConfirmClean while update busy err = %v", err)
	}
	if len(sb.RealCalls()) != 0 {
		t.Fatal("real clean started while a Mole update was busy")
	}
	if gs := a.GetCleanState(); gs.Phase != clean.PhaseReady || gs.Preview == nil {
		t.Fatalf("preview should stay valid while busy: %+v", gs)
	}
	a.updateMu.Lock()
	a.updateBusy = false
	a.updateMu.Unlock()
	if _, err := a.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("ConfirmClean after update finished: %v", err)
	}
	waitAppRun(t, a)
}

func TestChooseMoleLocationRechecksCleanBeforeSaving(t *testing.T) {
	a, sb := newSandboxApp(t, testsandbox.MoConfig{HangRealMs: 1000})
	st, err := a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	chosen := sb.Path("chosen", "mo.exe")
	if err := sb.WriteFile(chosen, []byte("fake mo"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.chooseFileFn = func(context.Context) (string, error) { return chosen, nil }
	a.validateMoleFn = func(context.Context, string) error {
		// A clean starts while the file dialog/validation is in progress.
		if _, err := a.ConfirmClean(st.Preview.ID); err != nil {
			t.Errorf("ConfirmClean inside validate: %v", err)
		}
		return nil
	}
	if _, err := a.ChooseMoleLocation(); err == nil || !strings.Contains(err.Error(), "Clean is running") {
		t.Fatalf("ChooseMoleLocation during clean err = %v", err)
	}
	if saved := a.ensureSettingsLoaded().MolePath; saved != "" {
		t.Fatalf("choose saved MolePath %q before checking clean running", saved)
	}
	if p, _ := a.client.Path(); p != sb.MoPath {
		t.Fatalf("client mo path changed during clean: %q", p)
	}
	if len(a.GetSettings().Protected.Items) != 0 {
		t.Fatal("unexpected protected list items")
	}
	waitAppRun(t, a)
}
