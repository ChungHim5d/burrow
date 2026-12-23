package uninstall_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/testsandbox"
	"Burrow/internal/uninstall"
)

const testRootHKLM = `HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`

type harness struct {
	t      *testing.T
	sb     *testsandbox.Sandbox
	reg    *testsandbox.FakeRegistry
	launch *testsandbox.FakeLauncher
	bin    *testsandbox.FakeRecycleExt
	clk    *testsandbox.FakeClock
	mgr    *uninstall.Manager
	listed []uninstall.ListedApp
	gone   []string
	winDir string
}

func (h *harness) env(k string) string {
	switch strings.ToUpper(k) {
	case "SYSTEMROOT":
		return h.winDir
	case "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "PROGRAMDATA":
		// The sandbox root plays the role of Program Files so any fake exe
		// inside it is in an allowed program folder; location rules have
		// their own tests in command_test.go.
		return h.sb.Root
	case "LOCALAPPDATA":
		return h.sb.LocalAppData
	case "APPDATA":
		return h.sb.AppData
	case "PUBLIC":
		return "" // let the code derive parent(profile)/Public inside the sandbox
	}
	return os.Getenv(k)
}

func newHarness(t *testing.T, mutate ...func(*testsandbox.Sandbox, *uninstall.Config)) *harness {
	t.Helper()
	sb := testsandbox.New(t)
	h := &harness{
		t:      t,
		sb:     sb,
		reg:    testsandbox.NewFakeRegistry(),
		launch: &testsandbox.FakeLauncher{},
		bin:    testsandbox.NewFakeRecycleExt(sb),
		clk:    testsandbox.NewFakeClock(time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)),
		winDir: filepath.Join(sb.Root, "Windows"),
	}
	if err := sb.MkdirAll(filepath.Join(h.winDir, "System32"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sb.WriteFile(filepath.Join(h.winDir, "System32", "msiexec.exe"), []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := uninstall.Config{
		Registry:     h.reg,
		Launcher:     h.launch,
		Bin:          h.bin,
		Clock:        h.clk,
		DataDir:      filepath.Join(sb.AppData, "Burrow"),
		AppData:      sb.AppData,
		LocalAppData: sb.LocalAppData,
		UserProfile:  sb.Home,
		WindowsDir:   h.winDir,
		Env:          h.env,
		PollInterval: time.Second,
		PollWindow:   2 * time.Minute,
		Guard:        sb.Guard,
		ListApps:     func() []uninstall.ListedApp { return append([]uninstall.ListedApp{}, h.listed...) },
		OnGone:       func(id string) { h.gone = append(h.gone, id) },
		Self:         uninstall.SelfInfo{ExePath: filepath.Join(sb.Root, "Burrow", "Burrow.exe")},
	}
	for _, fn := range mutate {
		fn(sb, &cfg)
	}
	h.mgr = uninstall.New(cfg)
	t.Cleanup(func() { h.mgr.Shutdown() })
	return h
}

func (h *harness) makeExe(rel string) string {
	h.t.Helper()
	p := filepath.Join(h.sb.Root, rel)
	if err := h.sb.WriteFile(p, []byte("MZ fake uninstaller"), 0o755); err != nil {
		h.t.Fatal(err)
	}
	return p
}

func (h *harness) addEntry(key, name, version, publisher, loc, uninstallStr, quiet string) uninstall.ListedApp {
	h.reg.Set(key, "DisplayName", name)
	if version != "" {
		h.reg.Set(key, "DisplayVersion", version)
	}
	if publisher != "" {
		h.reg.Set(key, "Publisher", publisher)
	}
	if loc != "" {
		h.reg.Set(key, "InstallLocation", loc)
	}
	if uninstallStr != "" {
		h.reg.Set(key, "UninstallString", uninstallStr)
	}
	if quiet != "" {
		h.reg.Set(key, "QuietUninstallString", quiet)
	}
	app := uninstall.ListedApp{
		ID: "registry:" + key, Name: name, Version: version, Publisher: publisher,
		Path: loc, Source: "Registry",
	}
	h.listed = append(h.listed, app)
	return app
}

func (h *harness) waitStatus(want string) uninstall.StateView {
	h.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		st := h.mgr.GetState()
		if st.Status == want {
			return st
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for status %q, have %+v", want, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *harness) waitTimer() {
	h.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for h.clk.PendingTimers() == 0 {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for the poll timer (state %+v)", h.mgr.GetState())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// step waits for one poll timer, advances the fake clock and waits until the
// tracker has processed that tick (or finished).
func (h *harness) step(d time.Duration) uninstall.StateView {
	h.t.Helper()
	h.waitTimer()
	h.clk.Advance(d)
	target := h.clk.Now().UnixMilli()
	deadline := time.Now().Add(4 * time.Second)
	for {
		st := h.mgr.GetState()
		if st.UpdatedAt == target {
			if !st.Active || h.clk.PendingTimers() > 0 {
				return st
			}
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for poll at %d, state %+v", target, st)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// normalApp sets up a normal app with a sandbox exe without starting it.
func (h *harness) normalApp(name string) (uninstall.ListedApp, string, string) {
	h.t.Helper()
	exe := h.makeExe(filepath.Join("Programs", name, "uninstall.exe"))
	key := testRootHKLM + `\` + name
	app := h.addEntry(key, name, "1.0", "Pub", filepath.Join(h.sb.Root, "Programs", name),
		`"`+exe+`" /mode normal "keep me"`, `"`+exe+`" /quiet`)
	return app, key, exe
}

// startNormal sets up a normal app with a sandbox exe and starts it.
func (h *harness) startNormal(name string) (uninstall.ListedApp, string, string) {
	h.t.Helper()
	app, key, exe := h.normalApp(name)
	st, err := h.mgr.StartUninstall(app.ID)
	if err != nil {
		h.t.Fatalf("StartUninstall: %v", err)
	}
	if st.Status != uninstall.StatusWaiting || !st.Active {
		h.t.Fatalf("start state = %+v", st)
	}
	return app, key, exe
}

func TestNormalUninstallExactArgsAndRegistryDecides(t *testing.T) {
	h := newHarness(t)
	app, key, exe := h.startNormal("My App")
	launches := h.launch.Launches()
	if len(launches) != 1 {
		t.Fatalf("launches = %+v", launches)
	}
	l := launches[0]
	if l.Kind != "exe" || !strings.EqualFold(l.Target, exe) {
		t.Fatalf("launch target = %+v, want exe %s", l, exe)
	}
	wantArgs := []string{"/mode", "normal", "keep me"}
	if strings.Join(l.Args, "\x00") != strings.Join(wantArgs, "\x00") {
		t.Fatalf("args = %#v, want %#v", l.Args, wantArgs)
	}
	for _, a := range l.Args {
		low := strings.ToLower(a)
		if low == "/quiet" || low == "/s" || low == "/silent" || low == "-q" {
			t.Fatalf("quiet switch added: %#v", l.Args)
		}
	}
	if strings.Contains(strings.ToLower(l.Target), "cmd.exe") || strings.Contains(strings.ToLower(l.Target), "powershell") {
		t.Fatalf("shell launched: %q", l.Target)
	}
	proc := h.launch.LastProcess()
	if proc == nil {
		t.Fatal("no process recorded")
	}
	// Still present while running: waiting.
	if st := h.step(time.Second); st.Status != uninstall.StatusWaiting || !st.Active {
		t.Fatalf("while running = %+v", st)
	}
	// The uninstaller removes the registry entry and exits 0 -> gone.
	h.reg.DeleteKey(key)
	proc.Exit(0)
	st := h.waitStatus(uninstall.StatusGone)
	if !st.RegistryGone || !st.CanScanLeftovers || !st.CanCheckAgain || st.Active {
		t.Fatalf("gone state = %+v", st)
	}
	if st.ExitCode == nil || *st.ExitCode != 0 {
		t.Fatalf("exitCode = %v", st.ExitCode)
	}
	if len(h.gone) != 1 || h.gone[0] != app.ID {
		t.Fatalf("OnGone calls = %v", h.gone)
	}
}

func TestExitCodeHintsAndRegistryDecidesAfterWindow(t *testing.T) {
	cases := []struct {
		name     string
		code     int
		remove   bool
		wantHint string
		wantWord string
	}{
		{"declined 1223", 1223, false, "declined", "declined"},
		{"cancelled 1602", 1602, false, "cancelled", "closed"},
		{"cancelled 1602 but gone", 1602, true, "cancelled", "no longer"},
		{"restart 3010", 3010, false, "restart-needed", "restart"},
		{"restart 1641 but gone", 1641, true, "restart-needed", "restart"},
		{"failed other", 7, false, "failed", "code 7"},
		{"zero but gone", 0, true, "", "no longer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			_, key, _ := h.startNormal("Watch App")
			if c.remove {
				h.reg.DeleteKey(key)
			}
			h.launch.LastProcess().Exit(c.code)
			if c.remove {
				st := h.waitStatus(uninstall.StatusGone)
				if st.ExitCode == nil || *st.ExitCode != c.code {
					t.Fatalf("exitCode = %v, want %d", st.ExitCode, c.code)
				}
				if st.Hint != c.wantHint {
					t.Fatalf("hint = %q, want %q", st.Hint, c.wantHint)
				}
				if !strings.Contains(st.Message, c.wantWord) {
					t.Fatalf("gone message = %q, want contains %q", st.Message, c.wantWord)
				}
				if !st.CanScanLeftovers {
					t.Fatalf("gone state should allow leftovers: %+v", st)
				}
				return
			}
			st := h.waitStatus(uninstall.StatusChecking)
			if c.wantHint != "" && st.Hint != c.wantHint {
				t.Fatalf("hint while checking = %q, want %q", st.Hint, c.wantHint)
			}
			if st.ExitCode == nil || *st.ExitCode != c.code {
				t.Fatalf("exitCode = %v, want %d", st.ExitCode, c.code)
			}
			// Registry still lists the app: the watch lasts the full window.
			st = h.step(time.Minute)
			if st.Status != uninstall.StatusChecking {
				t.Fatalf("after 1m = %+v", st)
			}
			st = h.step(time.Minute + time.Second)
			st = h.waitStatus(uninstall.StatusStillPresent)
			if !st.CanCheckAgain || st.CanScanLeftovers || st.RegistryGone {
				t.Fatalf("still-present state = %+v", st)
			}
			if !strings.Contains(st.Message, c.wantWord) {
				t.Fatalf("still-present message = %q, want contains %q", st.Message, c.wantWord)
			}
			if st.Hint != c.wantHint {
				t.Fatalf("hint = %q, want %q", st.Hint, c.wantHint)
			}
			if c.code == 7 {
				if _, err := h.mgr.ScanLeftovers("registry:" + testRootHKLM + `\Watch App`); err == nil {
					t.Fatal("leftovers must not be offered while still present")
				}
			}
		})
	}
}

func TestRegistryRemoved20sAfterNonZeroExitBecomesGone(t *testing.T) {
	for _, code := range []int{1, 5, 1602, 1603, 1223, 3010} {
		t.Run(fmt.Sprintf("code_%d", code), func(t *testing.T) {
			h := newHarness(t)
			app, key, _ := h.startNormal("Late Gone")
			h.launch.LastProcess().Exit(code)
			h.waitStatus(uninstall.StatusChecking)
			st := h.step(20 * time.Second)
			if st.Status != uninstall.StatusChecking || st.RegistryGone {
				t.Fatalf("after 20s = %+v", st)
			}
			h.reg.DeleteKey(key)
			st = h.step(time.Second)
			st = h.waitStatus(uninstall.StatusGone)
			if !st.RegistryGone || !st.CanScanLeftovers || st.Active {
				t.Fatalf("gone state = %+v", st)
			}
			if code != 3010 && len(h.gone) != 1 {
				t.Fatalf("OnGone = %v", h.gone)
			}
			if len(h.gone) != 1 || h.gone[0] != app.ID {
				t.Fatalf("OnGone = %v, want %s", h.gone, app.ID)
			}
		})
	}
}

func TestLaunchAdminDeclinedSetsState(t *testing.T) {
	h := newHarness(t)
	exe := h.makeExe(`Programs\Decline\uninstall.exe`)
	app := h.addEntry(testRootHKLM+`\Decline`, "Decline", "1", "P", "", `"`+exe+`" /x`, "")
	h.launch.LaunchErr = uninstall.ErrAdminDeclined
	st, err := h.mgr.StartUninstall(app.ID)
	if err != nil {
		t.Fatalf("declined launch should be a state, not an error: %v", err)
	}
	if st.Status != uninstall.StatusNeedsAdminDeclined || st.Active {
		t.Fatalf("state = %+v", st)
	}
	if st.ExitCode != nil {
		t.Fatalf("exit code should be nil when no process started: %v", *st.ExitCode)
	}
}

func TestExitsEarlyThenRegistryRemovedLaterOrNever(t *testing.T) {
	h := newHarness(t)
	code := 0
	h.launch.ExitOnLaunch = &code
	_, key, _ := h.startNormal("Early Exit")
	st := h.waitStatus(uninstall.StatusChecking)
	if st.RegistryGone || st.Active == false {
		t.Fatalf("checking state = %+v", st)
	}
	// Registry still has it after one minute.
	st = h.step(time.Minute)
	if st.Status != uninstall.StatusChecking {
		t.Fatalf("after 1m = %+v", st)
	}
	// Uninstaller removes the entry in another window before 2 minutes.
	h.reg.DeleteKey(key)
	st = h.step(time.Second)
	st = h.waitStatus(uninstall.StatusGone)
	if !st.CanScanLeftovers {
		t.Fatalf("gone state = %+v", st)
	}
}

func TestExitZeroNeverRemovedStillPresentAndCheckAgain(t *testing.T) {
	h := newHarness(t)
	code := 0
	h.launch.ExitOnLaunch = &code
	app, key, _ := h.startNormal("Never Removed")
	h.waitStatus(uninstall.StatusChecking)
	h.step(time.Minute)
	st := h.step(time.Minute + time.Second)
	st = h.waitStatus(uninstall.StatusStillPresent)
	if !st.CanCheckAgain || st.CanScanLeftovers || st.RegistryGone {
		t.Fatalf("still-present state = %+v", st)
	}
	if _, err := h.mgr.CheckUninstallAgain("registry:other"); err == nil {
		t.Fatal("CheckUninstallAgain for another app must be refused")
	}
	if _, err := h.mgr.ScanLeftovers(app.ID); err == nil {
		t.Fatal("ScanLeftovers while still present must be refused")
	}
	st, err := h.mgr.CheckUninstallAgain(app.ID)
	if err != nil || st.Status != uninstall.StatusStillPresent {
		t.Fatalf("check again = %+v, %v", st, err)
	}
	h.reg.DeleteKey(key)
	st, err = h.mgr.CheckUninstallAgain(app.ID)
	if err != nil || st.Status != uninstall.StatusGone || !st.RegistryGone || !st.CanScanLeftovers {
		t.Fatalf("check again after removal = %+v, %v", st, err)
	}
	if len(h.gone) != 1 {
		t.Fatalf("OnGone calls = %v, want 1", h.gone)
	}
}

func TestHangingProcessSingleFlightAndGoneWhileRunning(t *testing.T) {
	h := newHarness(t)
	app, key, _ := h.startNormal("Hanging")
	if _, err := h.mgr.StartUninstall(app.ID); err == nil || !strings.Contains(err.Error(), "already in progress") {
		t.Fatalf("second start err = %v", err)
	}
	if len(h.launch.Launches()) != 1 {
		t.Fatalf("second launch happened: %+v", h.launch.Launches())
	}
	if _, err := h.mgr.CheckUninstallAgain(app.ID); err == nil {
		t.Fatal("CheckUninstallAgain while active must be refused")
	}
	// While the uninstaller keeps running, the registry goes away.
	h.reg.DeleteKey(key)
	st := h.step(time.Second)
	if st.Status != uninstall.StatusWaiting || !st.RegistryGone {
		t.Fatalf("gone while running state = %+v", st)
	}
	h.launch.LastProcess().Exit(0)
	st = h.waitStatus(uninstall.StatusGone)
	if !st.CanScanLeftovers {
		t.Fatalf("state = %+v", st)
	}
}

func TestEntryChangedGoneAndFreshCommandRead(t *testing.T) {
	h := newHarness(t)
	app, key, _ := h.normalApp("Changing")
	h.reg.Set(key, "DisplayVersion", "2.0")
	if _, err := h.mgr.StartUninstall(app.ID); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed err = %v", err)
	}
	if len(h.launch.Launches()) != 0 {
		t.Fatal("changed entry must not launch")
	}
	h.reg.DeleteKey(key)
	if _, err := h.mgr.StartUninstall(app.ID); err == nil || !strings.Contains(err.Error(), "no longer in Windows") {
		t.Fatalf("gone err = %v", err)
	}
	if len(h.launch.Launches()) != 0 {
		t.Fatal("gone entry must not launch")
	}

	// The command is read fresh: a rewritten shell command is refused.
	h2 := newHarness(t)
	app2, key2, _ := h2.normalApp("Rewritten")
	h2.reg.Set(key2, "UninstallString", `"C:\Program Files\App\un.exe" & calc`)
	if _, err := h2.mgr.StartUninstall(app2.ID); err == nil || !strings.Contains(err.Error(), "shell") {
		t.Fatalf("rewritten command err = %v", err)
	}
	if len(h2.launch.Launches()) != 0 {
		t.Fatal("shell command must not launch")
	}
}

func TestQuietOnlyMissingExeUNCShellRefused(t *testing.T) {
	h := newHarness(t)
	// Quiet-only.
	h.addEntry(testRootHKLM+`\QuietOnly`, "QuietOnly", "1", "P", "", "", `"C:\Quiet\un.exe" /S`)
	if _, err := h.mgr.StartUninstall("registry:" + testRootHKLM + `\QuietOnly`); err == nil || !strings.Contains(strings.ToLower(err.Error()), "quiet") {
		t.Fatalf("quiet-only err = %v", err)
	}
	// Missing exe (sandbox path so the guard allows the stat).
	missing := filepath.Join(h.sb.Root, "No Such", "un.exe")
	h.addEntry(testRootHKLM+`\Missing`, "Missing", "1", "P", "", `"`+missing+`" /x`, "")
	if _, err := h.mgr.StartUninstall("registry:" + testRootHKLM + `\Missing`); err == nil || !strings.Contains(err.Error(), "could not find") {
		t.Fatalf("missing err = %v", err)
	}
	// UNC exe.
	h.addEntry(testRootHKLM+`\Unc`, "Unc", "1", "P", "", `"\\server\share\un.exe" /x`, "")
	if _, err := h.mgr.StartUninstall("registry:" + testRootHKLM + `\Unc`); err == nil {
		t.Fatal("UNC must be refused")
	}
	// Shell operators.
	exe := h.makeExe(`Programs\Shell\un.exe`)
	h.addEntry(testRootHKLM+`\Shell`, "Shell", "1", "P", "", `"`+exe+`" | more`, "")
	if _, err := h.mgr.StartUninstall("registry:" + testRootHKLM + `\Shell`); err == nil || !strings.Contains(err.Error(), "shell") {
		t.Fatalf("shell err = %v", err)
	}
	if len(h.launch.Launches()) != 0 {
		t.Fatalf("unsafe commands launched: %+v", h.launch.Launches())
	}
}

func TestMsiFormUsesMsiexecWithoutAddedSwitches(t *testing.T) {
	h := newHarness(t)
	key := `HKEY_CURRENT_USER\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{ABC-123}`
	app := h.addEntry(key, "MSI App", "1.0", "Vendor", "", `MsiExec.exe /I{12345678-1234-1234-1234-1234567890AB}`, `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /qn`)
	if _, err := h.mgr.StartUninstall(app.ID); err != nil {
		t.Fatalf("StartUninstall: %v", err)
	}
	l := h.launch.Launches()[0]
	wantExe := filepath.Join(h.winDir, "System32", "msiexec.exe")
	if !strings.EqualFold(l.Target, wantExe) {
		t.Fatalf("msi exe = %q, want %q", l.Target, wantExe)
	}
	if len(l.Args) != 1 || l.Args[0] != "/I{12345678-1234-1234-1234-1234567890AB}" {
		t.Fatalf("msi args = %#v, want [/I{12345678-1234-1234-1234-1234567890AB}]", l.Args)
	}
}

func TestSteamStoreBurrowHandovers(t *testing.T) {
	// Steam game: opens steam:// URL, never an exe, never leftovers.
	h := newHarness(t)
	key := testRootHKLM + `\Steam App 123`
	app := h.addEntry(key, "Steam Game", "", "Publisher", filepath.Join(h.sb.Root, "SteamGame"),
		`"C:\Program Files (x86)\Steam\steam.exe" steam://uninstall/123`, "")
	st, err := h.mgr.StartUninstall(app.ID)
	if err != nil {
		t.Fatalf("steam start: %v", err)
	}
	if st.Kind != uninstall.KindSteam || st.Status != uninstall.StatusWaiting {
		t.Fatalf("steam state = %+v", st)
	}
	ls := h.launch.Launches()
	if len(ls) != 1 || ls[0].Kind != "url" || ls[0].Target != "steam://uninstall/123" {
		t.Fatalf("steam launches = %+v", ls)
	}
	h.reg.DeleteKey(key)
	h.step(time.Second)
	st = h.waitStatus(uninstall.StatusGone)
	if st.CanScanLeftovers {
		t.Fatalf("steam leftovers must never be offered: %+v", st)
	}
	if _, err := h.mgr.ScanLeftovers(app.ID); err == nil {
		t.Fatal("ScanLeftovers for Steam must be refused")
	}

	// Steam still present after the window.
	h2 := newHarness(t)
	key2 := testRootHKLM + `\Steam App 456`
	app2 := h2.addEntry(key2, "Steam Game 2", "", "P", "", `steam://uninstall/456`, "")
	if _, err := h2.mgr.StartUninstall(app2.ID); err != nil {
		t.Fatal(err)
	}
	h2.step(2 * time.Minute)
	h2.waitStatus(uninstall.StatusStillPresent)
	if ls := h2.launch.Launches(); len(ls) != 1 || ls[0].Target != "steam://uninstall/456" {
		t.Fatalf("steam url launch = %+v", ls)
	}

	// Microsoft Store app: opens Installed apps page.
	h3 := newHarness(t)
	h3.listed = append(h3.listed, uninstall.ListedApp{ID: "package:Vendor.App_1.0_x64__abc", Name: "Store App", Source: "WindowsStore"})
	st, err = h3.mgr.StartUninstall("package:Vendor.App_1.0_x64__abc")
	if err != nil {
		t.Fatalf("store start: %v", err)
	}
	if st.Status != uninstall.StatusOpenedStore || st.Kind != uninstall.KindStore || st.CanScanLeftovers {
		t.Fatalf("store state = %+v", st)
	}
	if ls := h3.launch.Launches(); len(ls) != 1 || ls[0].Target != "ms-settings:appsfeatures" {
		t.Fatalf("store launches = %+v", ls)
	}

	// Burrow itself: each guard is isolated so removing any one of them
	// (name, publisher, own folder path, own exe) would let the exe launch.
	for _, kind := range []string{"name", "publisher", "path", "exe"} {
		hb := newHarness(t)
		selfDir := filepath.Join(hb.sb.Root, "Programs", "BurrowSelf")
		selfExe := filepath.Join(selfDir, "Burrow.exe")
		if err := hb.sb.WriteFile(selfExe, []byte("MZ"), 0o755); err != nil {
			t.Fatal(err)
		}
		otherExe := hb.makeExe(filepath.Join("Programs", "OtherVendor", "un.exe"))
		name, pub, path, un := "Something", "Pub", "", `"`+otherExe+`"`
		switch kind {
		case "name":
			name = "Burrow"
		case "publisher":
			pub = "Burrow"
		case "path":
			path = selfDir
		case "exe":
			un = `"` + selfExe + `"`
		}
		// Point Self at selfExe for this harness by rebuilding the manager.
		hb.mgr.Shutdown()
		var gone []string
		hb.mgr = uninstall.New(uninstall.Config{
			Registry: hb.reg, Launcher: hb.launch, Bin: hb.bin, Clock: hb.clk,
			DataDir: filepath.Join(hb.sb.AppData, "Burrow"), AppData: hb.sb.AppData,
			LocalAppData: hb.sb.LocalAppData, UserProfile: hb.sb.Home, WindowsDir: hb.winDir,
			Env: hb.env, PollInterval: time.Second, PollWindow: 2 * time.Minute,
			Guard: hb.sb.Guard, ListApps: func() []uninstall.ListedApp { return append([]uninstall.ListedApp{}, hb.listed...) },
			OnGone: func(id string) { gone = append(gone, id) },
			Self:   uninstall.SelfInfo{ExePath: selfExe},
		})
		app := hb.addEntry(testRootHKLM+`\X`, name, "1", pub, path, un, "")
		if _, err := hb.mgr.StartUninstall(app.ID); err == nil || !strings.Contains(err.Error(), "itself") {
			t.Fatalf("Burrow refusal (%s) err = %v", kind, err)
		}
		if len(hb.launch.Launches()) != 0 {
			t.Fatalf("Burrow launched something (%s): %+v", kind, hb.launch.Launches())
		}
	}
}

func TestDuplicateNamesAnd200Apps(t *testing.T) {
	h := newHarness(t)
	// 200 apps; two share a display name.
	for i := 0; i < 200; i++ {
		name := fmt.Sprintf("App %03d", i)
		if i == 150 || i == 151 {
			name = "Duplicate Name"
		}
		exe := h.makeExe(filepath.Join("apps", fmt.Sprintf("app%03d", i), "un.exe"))
		key := testRootHKLM + `\` + fmt.Sprintf("Key %03d", i)
		h.addEntry(key, name, "1.0", "Pub", filepath.Join(h.sb.Root, "apps", fmt.Sprintf("app%03d", i)),
			`"`+exe+`" /uninstall`+fmt.Sprintf("%d", i), "")
	}
	if _, err := h.mgr.StartUninstall("registry:" + testRootHKLM + `\Key 151`); err != nil {
		t.Fatalf("start app 151: %v", err)
	}
	l := h.launch.Launches()[0]
	if l.Args[len(l.Args)-1] != "/uninstall151" || !strings.Contains(l.Target, "app151") {
		t.Fatalf("launch = %+v, want the exact second duplicate", l)
	}
	// A display name is never accepted as an id.
	if _, err := h.mgr.StartUninstall("Duplicate Name"); err == nil {
		t.Fatal("display name must not be accepted as an app id")
	}
}

func TestStartUninstallRejectsUnknownAndPathText(t *testing.T) {
	h := newHarness(t)
	for _, bad := range []string{"", "unknown-id", `C:\Windows\System32\cmd.exe`, `"C:\App\un.exe" /x`} {
		if _, err := h.mgr.StartUninstall(bad); err == nil {
			t.Fatalf("StartUninstall(%q) must be refused", bad)
		}
	}
	if len(h.launch.Launches()) != 0 {
		t.Fatalf("bad ids launched something: %+v", h.launch.Launches())
	}
}

func TestMarkerInterruptedAfterRestart(t *testing.T) {
	h := newHarness(t)
	install := filepath.Join(h.sb.Root, "Programs", "Interrupted")
	if err := h.sb.WriteFile(filepath.Join(install, "data.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := testRootHKLM + `\Interrupted`
	// Simulate Burrow closing mid-uninstall: write the active marker.
	marker, _ := json.Marshal(map[string]any{
		"appId": "registry:" + key, "name": "Interrupted", "key": key, "kind": "registry",
		"installLocation": install, "pid": 4242,
		"startedAt": time.Now().Add(-time.Minute).UnixMilli(), "state": "active",
	})
	if err := h.sb.WriteFile(filepath.Join(h.sb.AppData, "Burrow", "uninstall-state.json"), marker, 0o600); err != nil {
		t.Fatal(err)
	}
	h.reg.Set(key, "DisplayName", "Interrupted")
	h.reg.Set(key, "UninstallString", `"`+filepath.Join(h.sb.Root, "x.exe")+`"`)
	// New manager reads the marker.
	h.mgr.Shutdown()
	var gone []string
	mgr := uninstall.New(uninstall.Config{
		Registry: h.reg, Launcher: h.launch, Bin: h.bin, Clock: h.clk,
		DataDir: filepath.Join(h.sb.AppData, "Burrow"), AppData: h.sb.AppData,
		LocalAppData: h.sb.LocalAppData, UserProfile: h.sb.Home, WindowsDir: h.winDir,
		Env: h.env, PollInterval: time.Second, PollWindow: 2 * time.Minute,
		Guard: h.sb.Guard, ListApps: func() []uninstall.ListedApp { return h.listed },
		OnGone: func(id string) { gone = append(gone, id) },
	})
	defer mgr.Shutdown()
	st := mgr.GetState()
	if st.Status != uninstall.StatusInterrupted || !st.CanCheckAgain || st.CanScanLeftovers {
		t.Fatalf("interrupted state = %+v", st)
	}
	if _, err := mgr.ScanLeftovers("registry:" + key); err == nil {
		t.Fatal("leftovers must wait for Check again")
	}
	st, err := mgr.CheckUninstallAgain("registry:" + key)
	if err != nil || st.Status != uninstall.StatusStillPresent {
		t.Fatalf("check again present = %+v, %v", st, err)
	}
	h.reg.DeleteKey(key)
	st, err = mgr.CheckUninstallAgain("registry:" + key)
	if err != nil || st.Status != uninstall.StatusGone || !st.CanScanLeftovers {
		t.Fatalf("check again gone = %+v, %v", st, err)
	}
	view, err := mgr.ScanLeftovers("registry:" + key)
	if err != nil {
		t.Fatalf("ScanLeftovers after interrupted+gone: %v", err)
	}
	if len(view.Items) != 1 || view.Items[0].Path != install {
		t.Fatalf("leftovers = %+v", view.Items)
	}
	if len(gone) != 1 {
		t.Fatalf("OnGone = %v", gone)
	}
}
