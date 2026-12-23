package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"Burrow/internal/appview"
	"Burrow/internal/mole"
	"Burrow/internal/setupfiles"
	"Burrow/internal/testsandbox"
	"Burrow/internal/uninstall"
)

const stageBRoot = `HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`

type stageBApp struct {
	t      *testing.T
	a      *App
	sb     *testsandbox.Sandbox
	reg    *testsandbox.FakeRegistry
	launch *testsandbox.FakeLauncher
	bin    *testsandbox.FakeRecycleExt
	clk    *testsandbox.FakeClock
	winDir string

	mu        sync.Mutex
	entries   []mole.UninstallEntry
	downloads string
	setupNow  time.Time
}

func optS(v string) mole.Opt[string] {
	if v == "" {
		return mole.Opt[string]{}
	}
	return mole.Opt[string]{Value: v, OK: true}
}

func listedEntry(id, name, version, publisher, path string) mole.UninstallEntry {
	return mole.UninstallEntry{
		Name: optS(name), ID: optS(id), Source: optS("Registry"),
		Version: optS(version), Publisher: optS(publisher), Path: optS(path),
	}
}

func newStageBApp(t *testing.T) *stageBApp {
	t.Helper()
	sb := testsandbox.New(t)
	a := NewApp()
	a.cleanGuard = sb.Guard
	a.client.SetMoPath(sb.MoPath)
	a.client.ExtraEnv = sb.MoEnv()
	a.client.CleanListPath = filepath.Join(sb.Home, ".config", "mole", "clean-list.txt")
	a.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		return mole.VersionInfo{Raw: "Mole version 1.48.0\r\nInstall: Other"}, nil
	}
	s := &stageBApp{
		t:        t,
		a:        a,
		sb:       sb,
		reg:      testsandbox.NewFakeRegistry(),
		launch:   &testsandbox.FakeLauncher{},
		bin:      testsandbox.NewFakeRecycleExt(sb),
		clk:      testsandbox.NewFakeClock(time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)),
		winDir:   filepath.Join(sb.Root, "Windows"),
		setupNow: time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC),
	}
	_ = sb.MkdirAll(filepath.Join(s.winDir, "System32"), 0o755)
	_ = sb.WriteFile(filepath.Join(s.winDir, "System32", "msiexec.exe"), []byte("MZ"), 0o755)
	s.downloads = filepath.Join(sb.Root, "Downloads")
	_ = sb.MkdirAll(s.downloads, 0o755)

	a.appsSession = appview.NewAppsSession(filepath.Join(sb.AppData, "Burrow", "apps-cache.json"),
		func(ctx context.Context) ([]mole.UninstallEntry, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return append([]mole.UninstallEntry{}, s.entries...), nil
		})
	a.appsSession.SetRescanFunc(func(ctx context.Context) ([]mole.UninstallEntry, error) {
		return a.client.UninstallListRescan(ctx)
	})
	// Load the (initially empty) list so the session is ready.
	a.appsSession.Start(context.Background())
	waitAppsIdle(t, a, 0)

	env := func(k string) string {
		switch strings.ToUpper(k) {
		case "SYSTEMROOT":
			return s.winDir
		case "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "PROGRAMDATA":
			return sb.Root
		case "LOCALAPPDATA":
			return sb.LocalAppData
		case "APPDATA":
			return sb.AppData
		case "PUBLIC":
			return ""
		}
		return os.Getenv(k)
	}
	a.uninstallMgr = uninstall.New(uninstall.Config{
		Registry: s.reg, Launcher: s.launch, Bin: s.bin, Clock: s.clk,
		DataDir: filepath.Join(sb.AppData, "Burrow"), AppData: sb.AppData,
		LocalAppData: sb.LocalAppData, UserProfile: sb.Home, WindowsDir: s.winDir,
		Env: env, PollInterval: time.Second, PollWindow: 2 * time.Minute,
		Guard: sb.Guard, ListApps: a.listedApps, OnGone: a.onAppGone,
		Self: uninstall.SelfInfo{ExePath: filepath.Join(sb.Root, "Burrow", "Burrow.exe")},
	})
	a.setupMgr = setupfiles.New(setupfiles.Config{
		DownloadsDir: func() (string, error) { return s.downloads, nil },
		Bin:          s.bin,
		Now:          func() time.Time { return s.setupNow },
		Guard:        sb.Guard,
	})
	t.Cleanup(func() {
		if a.cleanMgr != nil && a.cleanMgr.Running() {
			if st := a.GetCleanState(); st.Run != nil && st.Run.PID > 0 {
				testsandbox.KillPID(st.Run.PID)
			}
		}
		a.stopAll()
	})
	return s
}

func waitAppsIdle(t *testing.T, a *App, wantApps int) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		p := a.appsSession.Payload()
		if !p.Scanning && p.HasList && len(p.Apps) == wantApps {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("apps list not loaded: %+v", p)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *stageBApp) setEntries(entries []mole.UninstallEntry) {
	s.mu.Lock()
	s.entries = entries
	s.mu.Unlock()
	s.a.appsSession.Start(context.Background())
	waitAppsIdle(s.t, s.a, len(entries))
}

func (s *stageBApp) makeExe(rel string) string {
	s.t.Helper()
	p := filepath.Join(s.sb.Root, rel)
	if err := s.sb.WriteFile(p, []byte("MZ fake uninstaller"), 0o755); err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *stageBApp) addApp(name, loc string) (string, string) {
	s.t.Helper()
	exe := s.makeExe(filepath.Join("Programs", name, "uninstall.exe"))
	key := stageBRoot + `\` + name
	s.reg.Set(key, "DisplayName", name)
	s.reg.Set(key, "DisplayVersion", "1.0")
	s.reg.Set(key, "Publisher", "Pub")
	if loc != "" {
		s.reg.Set(key, "InstallLocation", loc)
	}
	s.reg.Set(key, "UninstallString", `"`+exe+`" /x`)
	if np := filepath.Join(s.sb.Root, "Programs", name); loc != np {
		// Listed path must match registry's install location.
		_ = np
	}
	s.mu.Lock()
	s.entries = append(s.entries, listedEntry("registry:"+key, name, "1.0", "Pub", loc))
	s.mu.Unlock()
	s.a.appsSession.Start(context.Background())
	waitAppsIdle(s.t, s.a, len(s.entries))
	return "registry:" + key, key
}

func (s *stageBApp) waitTimer() {
	s.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for s.clk.PendingTimers() == 0 {
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for poll timer (state %+v)", s.a.GetUninstallState())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (s *stageBApp) step(d time.Duration) uninstall.StateView {
	s.t.Helper()
	s.waitTimer()
	s.clk.Advance(d)
	target := s.clk.Now().UnixMilli()
	deadline := time.Now().Add(4 * time.Second)
	for {
		st := s.a.GetUninstallState()
		if st.UpdatedAt == target && (!st.Active || s.clk.PendingTimers() > 0) {
			return st
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for poll; state %+v", st)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (s *stageBApp) waitStatus(want string) uninstall.StateView {
	s.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		st := s.a.GetUninstallState()
		if st.Status == want {
			return st
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for status %q, have %+v", want, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func eventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !fn() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestStageBStartUninstallBlockedDuringClean(t *testing.T) {
	s := newStageBApp(t)
	appID, _ := s.addApp("Blocked App", "")
	pidFile := filepath.Join(s.sb.Root, "clean-pid")
	if err := s.sb.SetMoConfig(testsandbox.MoConfig{HangRealMs: 700, PidFile: pidFile}); err != nil {
		t.Fatal(err)
	}
	st, err := s.a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	if _, err := s.a.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("ConfirmClean: %v", err)
	}
	if _, err := s.sb.WaitForPID(pidFile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.a.StartUninstall(appID); err == nil || !strings.Contains(err.Error(), "Clean is running") {
		t.Fatalf("StartUninstall during clean err = %v", err)
	}
	if len(s.launch.Launches()) != 0 {
		t.Fatalf("uninstaller launched during clean: %+v", s.launch.Launches())
	}
	waitAppRun(t, s.a)
}

func TestStageBUninstallBlocksCleanUpdateLocationReset(t *testing.T) {
	s := newStageBApp(t)
	appID, _ := s.addApp("Active App", "")
	if _, err := s.a.StartUninstall(appID); err != nil {
		t.Fatalf("StartUninstall: %v", err)
	}
	if st := s.a.GetUninstallState(); st.Status != uninstall.StatusWaiting || !st.Active {
		t.Fatalf("state = %+v", st)
	}

	// Clean confirm is blocked while an uninstall is active.
	pst, err := s.a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	beforeDry := len(s.sb.DryRunCalls())
	if _, err := s.a.ConfirmClean(pst.Preview.ID); err == nil || !strings.Contains(err.Error(), "uninstall is in progress") {
		t.Fatalf("ConfirmClean during uninstall err = %v", err)
	}
	if len(s.sb.DryRunCalls()) != beforeDry || len(s.sb.RealCalls()) != 0 {
		t.Fatal("clean ran during an uninstall")
	}

	// Update, location and reset are refused.
	if err := s.a.RunUpdate(); err == nil || !strings.Contains(err.Error(), "uninstall is in progress") {
		t.Fatalf("RunUpdate err = %v", err)
	}
	dialog := false
	s.a.chooseFileFn = func(context.Context) (string, error) { dialog = true; return "", nil }
	if _, err := s.a.ChooseMoleLocation(); err == nil || !strings.Contains(err.Error(), "uninstall is in progress") {
		t.Fatalf("ChooseMoleLocation err = %v", err)
	}
	if dialog {
		t.Fatal("file dialog opened during uninstall")
	}
	if _, err := s.a.ResetSettings(); err == nil || !strings.Contains(err.Error(), "uninstall is in progress") {
		t.Fatalf("ResetSettings err = %v", err)
	}
	// Uninstall itself is single-flight.
	if _, err := s.a.StartUninstall(appID); err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("second StartUninstall err = %v", err)
	}
	if p := s.launch.LastProcess(); p != nil {
		p.Exit(0)
	}
}

func TestStageBCloseBlockedDuringRecycleBatchAndBusyBlocks(t *testing.T) {
	s := newStageBApp(t)
	install := filepath.Join(s.sb.Root, "Programs", "Recycle App")
	if err := s.sb.WriteFile(filepath.Join(install, "a.bin"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	appID, key := s.addApp("Recycle App", install)
	if _, err := s.a.StartUninstall(appID); err != nil {
		t.Fatalf("StartUninstall: %v", err)
	}
	s.reg.DeleteKey(key)
	s.launch.LastProcess().Exit(0)
	s.waitStatus(uninstall.StatusGone)
	view, err := s.a.ScanLeftovers(appID)
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("ScanLeftovers = %+v, %v", view, err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.bin.BeforeMove = func(string) {
		once.Do(func() { close(entered) })
		<-release
	}
	type outcome struct {
		res interface{}
		err error
	}
	done := make(chan error, 1)
	go func() {
		res, err := s.a.MoveLeftoversToRecycleBin(appID, []string{view.Items[0].ID})
		if err == nil && (len(res.Moved) != 1 || len(res.Left) != 0 || len(res.Failed) != 0) {
			err = fmt.Errorf("unexpected result %+v", res)
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("move never reached the bin")
	}
	if !s.a.beforeClose(context.Background()) {
		t.Fatal("beforeClose must block while a Recycle Bin batch runs")
	}
	if msg, busy := s.a.recycleBusyMessage(); !busy || !strings.Contains(msg, "Recycle Bin") {
		t.Fatalf("recycleBusyMessage = %q, %v", msg, busy)
	}
	if _, err := s.a.MoveLeftoversToRecycleBin(appID, []string{view.Items[0].ID}); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("double click err = %v", err)
	}
	if err := s.a.RunUpdate(); err == nil || !strings.Contains(err.Error(), "Recycle Bin") {
		t.Fatalf("RunUpdate during move err = %v", err)
	}
	if _, err := s.a.ChooseMoleLocation(); err == nil || !strings.Contains(err.Error(), "Recycle Bin") {
		t.Fatalf("ChooseMoleLocation during move err = %v", err)
	}
	if _, err := s.a.ResetSettings(); err == nil || !strings.Contains(err.Error(), "Recycle Bin") {
		t.Fatalf("ResetSettings during move err = %v", err)
	}
	pst, err := s.a.PrepareClean()
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	if _, err := s.a.ConfirmClean(pst.Preview.ID); err == nil || !strings.Contains(err.Error(), "Recycle Bin") {
		t.Fatalf("ConfirmClean during move err = %v", err)
	}
	if _, err := s.a.ScanLeftovers(appID); err == nil || !strings.Contains(err.Error(), "being moved") {
		t.Fatalf("ScanLeftovers during move err = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("move: %v", err)
	}
	if s.a.beforeClose(context.Background()) {
		t.Fatal("beforeClose should allow closing after the batch finished")
	}
}

func TestStageBOnGoneMarksListAndRescansReadOnly(t *testing.T) {
	s := newStageBApp(t)
	appID, key := s.addApp("Gone App", "")
	if err := s.sb.SetMoConfig(testsandbox.MoConfig{UninstallList: "[]"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.a.StartUninstall(appID); err != nil {
		t.Fatalf("StartUninstall: %v", err)
	}
	s.reg.DeleteKey(key)
	s.launch.LastProcess().Exit(0)
	s.waitStatus(uninstall.StatusGone)
	eventually(t, "cache invalidation and rescan call", func() bool {
		rescanned := false
		for _, c := range s.sb.Calls() {
			if len(c.Args) == 3 && c.Args[0] == "uninstall" && c.Args[1] == "--list" && c.Args[2] == "--rescan" {
				rescanned = true
			}
		}
		stillListed := false
		for _, app := range s.a.appsSession.Apps() {
			if app.ID == appID {
				stillListed = true
			}
		}
		return rescanned && !stillListed
	})
	// No uninstaller other than the fake launcher was ever started.
	for _, c := range s.sb.Calls() {
		if len(c.Args) > 0 && c.Args[0] != "uninstall" && c.Args[0] != "clean" && c.Args[0] != "--version" {
			t.Fatalf("unexpected mo command during uninstall: %v", c.Args)
		}
	}
}

func TestStageBSetupFilesBoundMethodsAndBusy(t *testing.T) {
	s := newStageBApp(t)
	old := filepath.Join(s.downloads, "old.msi")
	if err := s.sb.WriteFile(old, make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	mt := s.setupNow.Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(old, mt, mt)
	young := filepath.Join(s.downloads, "young.msi")
	_ = s.sb.WriteFile(young, make([]byte, 10), 0o644)
	ymt := s.setupNow.Add(-3 * 24 * time.Hour)
	_ = os.Chtimes(young, ymt, ymt)

	view, err := s.a.ScanSetupFiles()
	if err != nil || len(view.Items) != 1 || view.Items[0].Selected {
		t.Fatalf("ScanSetupFiles = %+v, %v", view, err)
	}
	// Path text is refused; stale ids are refused.
	if _, err := s.a.MoveSetupFilesToRecycleBin([]string{old}); err == nil {
		t.Fatal("path text must be refused")
	}
	id := view.Items[0].ID
	res, err := s.a.MoveSetupFilesToRecycleBin([]string{id})
	if err != nil || len(res.Moved) != 1 || res.Moved[0].Path != old {
		t.Fatalf("MoveSetupFiles = %+v, %v", res, err)
	}
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatal("old.msi still exists")
	}
	if _, err := os.Lstat(young); err != nil {
		t.Fatal("young.msi must not be touched")
	}
	if _, err := s.a.MoveSetupFilesToRecycleBin([]string{id}); err != nil {
		// Idempotent same-id retry after success returns moved; it must not fail.
		t.Fatalf("idempotent setup move: %v", err)
	}
	// Setup batch blocks closing and clean.
	s.bin.BeforeMove = func(string) {
		time.Sleep(150 * time.Millisecond)
	}
	old2 := filepath.Join(s.downloads, "old2.msi")
	_ = s.sb.WriteFile(old2, make([]byte, 10), 0o644)
	_ = os.Chtimes(old2, mt, mt)
	view2, err := s.a.ScanSetupFiles()
	if err != nil || len(view2.Items) != 1 {
		t.Fatalf("rescan = %+v, %v", view2, err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.a.MoveSetupFilesToRecycleBin([]string{view2.Items[0].ID})
		done <- err
	}()
	eventually(t, "setup move in progress", func() bool { return s.a.setupMgr.Moving() })
	if !s.a.beforeClose(context.Background()) {
		t.Fatal("beforeClose must block during a setup-files Recycle batch")
	}
	if _, err := s.a.ResetSettings(); err == nil || !strings.Contains(err.Error(), "Recycle Bin") {
		t.Fatalf("ResetSettings during setup move err = %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("second setup move: %v", err)
	}
	if s.a.beforeClose(context.Background()) {
		t.Fatal("beforeClose should allow closing after setup batch")
	}
}

func TestStageBAppLargestFilesAndShowInFolder(t *testing.T) {
	s := newStageBApp(t)
	dir := filepath.Join(s.sb.Root, "big files")
	if err := s.sb.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "a, b 音乐.dat")
	if err := s.sb.WriteFile(target, []byte("1234567890"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(s.sb.Root, "second.bin")
	if err := s.sb.WriteFile(second, []byte("123"), 0o644); err != nil {
		t.Fatal(err)
	}
	var large []mole.LargeFile
	add := func(name, path string, size int64) {
		large = append(large, mole.LargeFile{
			Name: mole.Opt[string]{Value: name, OK: true},
			Path: mole.Opt[string]{Value: path, OK: true},
			Size: mole.Opt[int64]{Value: size, OK: true},
		})
	}
	add("a, b 音乐.dat", target, 10)
	add("second.bin", second, 3)
	add("pagefile.sys", `C:\pagefile.sys`, 1000)
	res := mole.AnalyzeResult{
		ScanStatus: mole.Opt[string]{Value: mole.ScanComplete, OK: true},
		Path:       mole.Opt[string]{Value: s.sb.Root, OK: true},
		Entries:    mole.Opt[[]mole.AnalyzeEntry]{Value: []mole.AnalyzeEntry{}, OK: true},
		LargeFiles: mole.Opt[[]mole.LargeFile]{Value: large, OK: true},
		TotalSize:  mole.Opt[int64]{Value: 1013, OK: true},
	}
	s.a.disk = appview.NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return res, nil
	}, func() ([]appview.DriveInfo, error) {
		return []appview.DriveInfo{{Letter: "C", Type: appview.DriveWindows}}, nil
	}, "C", "")
	s.a.GetDisk()
	if _, err := s.a.StartScan(); err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.a.GetDisk().Scan.Scanning {
		if time.Now().After(deadline) {
			t.Fatal("scan did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	payload := s.a.LargestFiles()
	if len(payload.Files) != 3 {
		t.Fatalf("LargestFiles = %+v", payload.Files)
	}
	// Largest first; Windows file labelled "Used by Windows"; no paths in JSON.
	if payload.Files[0].Name != "pagefile.sys" || payload.Files[0].Note != appview.UsedByWindowsNote {
		t.Fatalf("top file = %+v", payload.Files[0])
	}
	if payload.Files[1].Name != "a, b 音乐.dat" || payload.Files[1].Parent != dir {
		t.Fatalf("second file = %+v", payload.Files[1])
	}
	raw, _ := json.Marshal(payload)
	if strings.Contains(string(raw), s.sb.Root) || strings.Contains(string(raw), `"path"`) {
		t.Fatalf("payload leaks paths: %s", raw)
	}
	targetID := payload.Files[1].ID
	var selected []string
	s.a.selectFileFn = func(p string) error { selected = append(selected, p); return nil }
	if err := s.a.ShowInFolder(targetID); err != nil {
		t.Fatalf("ShowInFolder: %v", err)
	}
	if len(selected) != 1 || selected[0] != target {
		t.Fatalf("selected = %v, want [%s]", selected, target)
	}
	args := explorerSelectArgs(target)
	if len(args) != 1 || args[0] != "/select,"+target {
		t.Fatalf("explorer args = %#v", args)
	}
	quoted := `C:\a,b "q" 音.txt`
	if got := explorerSelectArgs(quoted); len(got) != 1 || got[0] != `/select,`+quoted {
		t.Fatalf("explorer args with quote = %#v", got)
	}
	// Unknown / path text / stale ids are refused.
	if err := s.a.ShowInFolder("file-99999"); err == nil {
		t.Fatal("unknown id must be refused")
	}
	if err := s.a.ShowInFolder(target); err == nil {
		t.Fatal("path text must be refused")
	}
	// A new LargestFiles call replaces ids: an old id is stale.
	payload2 := s.a.LargestFiles()
	if payload2.Files[0].ID == payload.Files[0].ID {
		t.Fatal("new LargestFiles should issue new ids")
	}
	if err := s.a.ShowInFolder(targetID); err == nil {
		t.Fatal("stale id must be refused")
	}
	// Deleted file is refused.
	var newTargetID string
	for _, f := range payload2.Files {
		if f.Name == "a, b 音乐.dat" {
			newTargetID = f.ID
		}
	}
	if err := s.sb.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := s.a.ShowInFolder(newTargetID); err == nil || !strings.Contains(err.Error(), "no longer") {
		t.Fatalf("deleted file err = %v", err)
	}
	_ = second
}
