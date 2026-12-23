package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"Burrow/internal/appview"
	"Burrow/internal/mole"
	"Burrow/internal/settings"
	"Burrow/internal/update"
)

type settingsHarness struct {
	app       *App
	settings  string
	icons     string
	logs      string
	protected string
	moFile    string
	mu        sync.Mutex
	opened    []string
	drives    []appview.DriveInfo
	drivesErr error
	analyses  []string
}

func p64(v int64) *int64 { x := v; return &x }

func drive(letter, label, kind string, total, free int64) appview.DriveInfo {
	return appview.DriveInfo{Letter: letter, Label: label, Type: kind, Total: p64(total), Free: p64(free)}
}

func newSettingsHarness(t *testing.T) *settingsHarness {
	t.Helper()
	base := t.TempDir()
	h := &settingsHarness{
		settings:  filepath.Join(base, "Burrow", "settings.json"),
		icons:     filepath.Join(base, "Local", "Burrow", "icons"),
		logs:      filepath.Join(base, "Burrow", "logs"),
		protected: filepath.Join(base, "home", ".config", "mole", "whitelist.txt"),
		moFile:    filepath.Join(base, "tools", "mo.exe"),
		drives: []appview.DriveInfo{
			drive("C", "Windows", appview.DriveWindows, 1000, 400),
			drive("D", "Data", appview.DriveFixed, 2000, 500),
		},
	}
	if err := os.MkdirAll(filepath.Dir(h.moFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.moFile, []byte("fake mo"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	t.Cleanup(a.stopAll)
	a.settingsPath = h.settings
	a.iconsDir = h.icons
	a.logsDir = h.logs
	a.protectedPath = h.protected
	a.windowsDrive = "C"
	a.drivesFn = func() ([]appview.DriveInfo, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.drivesErr != nil {
			return nil, h.drivesErr
		}
		return append([]appview.DriveInfo{}, h.drives...), nil
	}
	a.openPathFn = func(p string) error {
		h.mu.Lock()
		h.opened = append(h.opened, p)
		h.mu.Unlock()
		return nil
	}
	a.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		return mole.VersionInfo{Raw: "Mole version 1.48.0\r\nInstall: Other"}, nil
	}
	a.updateChecker = &update.Checker{
		Now: func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
		Fetch: func(context.Context) ([]byte, error) {
			return []byte(`[{"tag_name":"V1.49.0-windows","body":"fixes"}]`), nil
		},
		StatePath: filepath.Join(base, "update-check.json"),
	}
	a.client.SetMoPath(h.moFile)
	h.app = a
	return h
}

func (h *settingsHarness) openedPaths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.opened...)
}

func TestSaveSettingsRoundTripAndBrokenFileFallback(t *testing.T) {
	h := newSettingsHarness(t)
	st, err := h.app.SaveSettings(settings.Settings{Theme: settings.ThemeDark, Glass: false, Start: settings.StartDisk, DefaultDrive: "D", DailyCheck: false})
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if st.Settings.Theme != "dark" || st.Settings.Glass || st.Settings.Start != "disk" || st.Settings.DefaultDrive != "D" || st.Settings.DailyCheck {
		t.Fatalf("saved settings = %+v", st.Settings)
	}
	data, err := os.ReadFile(h.settings)
	if err != nil {
		t.Fatalf("settings file: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("settings file JSON: %v\n%s", err, data)
	}
	if raw["theme"] != "dark" || raw["glass"] != false || raw["defaultDrive"] != "D" {
		t.Fatalf("stored JSON = %s", data)
	}

	// A new app loads the saved values.
	a2 := NewApp()
	defer a2.stopAll()
	a2.settingsPath = h.settings
	a2.windowsDrive = "C"
	init := a2.Init()
	if init.Settings.Theme != "dark" || init.Settings.DefaultDrive != "D" || init.Settings.DailyCheck {
		t.Fatalf("Init settings = %+v", init.Settings)
	}

	// A broken/unknown/future file falls back per field and never crashes.
	broken := `{"theme":"future","glass":"yes","start":"settings","defaultDrive":"q:","dailyCheck":false,"lastPage":"settings","unknown":{"future":1}}`
	if err := os.WriteFile(h.settings, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	a3 := NewApp()
	defer a3.stopAll()
	a3.settingsPath = h.settings
	a3.windowsDrive = "C"
	got := a3.Init().Settings
	if got.Theme != settings.ThemeSystem || !got.Glass || got.Start != settings.StartStatus || got.DefaultDrive != "Q" || got.DailyCheck {
		t.Fatalf("fallback settings = %+v", got)
	}
	if err := os.WriteFile(h.settings, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	a4 := NewApp()
	defer a4.stopAll()
	a4.settingsPath = h.settings
	a4.windowsDrive = "C"
	if got := a4.Init().Settings; got != settings.Default("C") {
		t.Fatalf("corrupt file settings = %+v", got)
	}

	// Invalid fields sent to SaveSettings keep previous valid values.
	st, err = h.app.SaveSettings(settings.Settings{Theme: "neon", Glass: true, Start: "nope", DefaultDrive: "?", DailyCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	if st.Settings.Theme != "dark" || st.Settings.Start != "disk" || st.Settings.DefaultDrive != "D" {
		t.Fatalf("invalid update kept? %+v", st.Settings)
	}
	if !st.Settings.Glass || !st.Settings.DailyCheck {
		t.Fatalf("booleans did not apply: %+v", st.Settings)
	}
}

func TestResetSettingsClearsIconsDirOnly(t *testing.T) {
	h := newSettingsHarness(t)
	if _, err := h.app.SaveSettings(settings.Settings{Theme: "dark", Glass: false, Start: "apps", DefaultDrive: "D", DailyCheck: false}); err != nil {
		t.Fatal(err)
	}
	iconsFile := filepath.Join(h.icons, "cache.ico")
	sibling := filepath.Join(filepath.Dir(h.icons), "other")
	if err := os.MkdirAll(h.icons, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(iconsFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.icons, "cached-72.png"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(sibling, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := h.app.ResetSettings()
	if err != nil {
		t.Fatalf("ResetSettings: %v", err)
	}
	if st.Settings != settings.Default("C") {
		t.Fatalf("reset state = %+v", st.Settings)
	}
	if _, err := os.Stat(h.icons); !os.IsNotExist(err) {
		t.Fatal("icons dir should be removed")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("files outside icons dir must be kept")
	}
	if got, _ := settings.Load(h.settings, "C"), 0; got != settings.Default("C") {
		t.Fatalf("settings file after reset = %+v", got)
	}
}

func TestProtectedListAndOpenFixedPath(t *testing.T) {
	h := newSettingsHarness(t)
	// File missing: shown as not existing, Open refused without running explorer.
	st := h.app.GetSettings()
	if st.Protected.Exists || len(st.Protected.Items) != 0 || st.Protected.File != h.protected {
		t.Fatalf("missing protected = %+v", st.Protected)
	}
	if err := h.app.OpenProtectedFile(); err == nil {
		t.Fatal("OpenProtectedFile should fail when the file is missing")
	}
	if len(h.openedPaths()) != 0 {
		t.Fatalf("opener called for missing file: %v", h.openedPaths())
	}
	if _, err := os.Stat(h.protected); !os.IsNotExist(err) {
		t.Fatalf("protected list file must never be created by Burrow: %v", err)
	}
	// Create the file with comments and blanks (synthetic).
	content := "# my list\n\n%USERPROFILE%\\Documents\nD:\\Backups\r\n"
	if err := os.MkdirAll(filepath.Dir(h.protected), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.protected, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	st = h.app.GetSettings()
	if !st.Protected.Exists || len(st.Protected.Items) != 2 || st.Protected.Items[0] != `%USERPROFILE%\Documents` || st.Protected.Items[1] != `D:\Backups` {
		t.Fatalf("protected = %+v", st.Protected)
	}
	// OpenProtectedFile takes no arguments: Go uses the fixed path only.
	if err := h.app.OpenProtectedFile(); err != nil {
		t.Fatalf("OpenProtectedFile: %v", err)
	}
	if got := h.openedPaths(); len(got) != 1 || got[0] != h.protected {
		t.Fatalf("opened = %v, want [%s]", got, h.protected)
	}
}

func TestOpenLogFolderCreatesAndOpens(t *testing.T) {
	h := newSettingsHarness(t)
	if _, err := os.Stat(h.logs); !os.IsNotExist(err) {
		t.Fatal("logs dir should start missing")
	}
	if err := h.app.OpenLogFolder(); err != nil {
		t.Fatalf("OpenLogFolder: %v", err)
	}
	info, err := os.Stat(h.logs)
	if err != nil || !info.IsDir() {
		t.Fatalf("logs dir not created: %v", err)
	}
	if got := h.openedPaths(); len(got) != 1 || got[0] != h.logs {
		t.Fatalf("opened = %v, want %s", got, h.logs)
	}
	st := h.app.GetSettings()
	if st.LogDir != h.logs || st.BurrowVersion != BurrowVersion {
		t.Fatalf("settings state = %+v", st)
	}
}

func TestMoleInfoTypesAndChooseLocation(t *testing.T) {
	h := newSettingsHarness(t)
	base := t.TempDir()
	mk := func(rel string) string {
		p := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("mo"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := []struct {
		name, path, versionRaw, want string
		git                          bool
	}{
		{"scoop shim", mk(`scoop\shims\mo.exe`), "Mole version 1.48.0", "Scoop", false},
		{"scoop line", mk(`other\mo.exe`), "Mole version 1.48.0\r\nInstall: Scoop", "Scoop", false},
		{"winget", mk(`AppData\Local\Microsoft\WinGet\Packages\tw93.MoleCLI_x\mo.exe`), "Mole version 1.48.0", "WinGet", false},
		{"git", mk(`src\mole\bin\mo.exe`), "Mole version 1.48.0", "Git", true},
		{"installer", mk(`AppData\Local\Programs\mole-cli\mo.exe`), "Mole version 1.48.0\r\nInstall: Portable", "Installer", false},
		{"unknown", mk(`portable\mo.exe`), "Mole version 1.48.0\r\nInstall: Portable", "Unknown", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.git {
				if err := os.MkdirAll(filepath.Join(base, `src\mole\.git`), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			h.app.client.SetMoPath(c.path)
			h.app.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
				return mole.VersionInfo{Raw: c.versionRaw}, nil
			}
			info := h.app.moleInfo(context.Background())
			if info.Install != c.want || info.Version != "1.48.0" || info.Found != "Found on its own" || info.Path != c.path {
				t.Fatalf("moleInfo = %+v, want install %s", info, c.want)
			}
		})
	}

	// Choose another location: cancelled dialog changes nothing.
	h.app.chooseFileFn = func(context.Context) (string, error) { return "", nil }
	before := h.app.GetSettings()
	if _, err := h.app.ChooseMoleLocation(); err != nil {
		t.Fatal(err)
	}
	if h.app.GetSettings().Settings.MolePath != before.Settings.MolePath {
		t.Fatal("cancelled dialog changed Mole path")
	}
	// Invalid candidate: validator fails, path is not saved, error returned.
	h.app.chooseFileFn = func(context.Context) (string, error) { return cPath(t, base), nil }
	h.app.validateMoleFn = func(context.Context, string) error { return errors.New("not mo") }
	if _, err := h.app.ChooseMoleLocation(); err == nil || !strings.Contains(err.Error(), "did not answer as Mole") {
		t.Fatalf("invalid choose err = %v", err)
	} else if strings.Contains(err.Error(), "not mo") || strings.Contains(err.Error(), "mole:") || strings.Contains(err.Error(), "%") {
		t.Fatalf("bad-file error is technical, not plain words: %q", err.Error())
	}
	if h.app.ensureSettingsLoaded().MolePath != "" {
		t.Fatal("invalid Mole path was saved")
	}
	// Valid candidate: validated then saved and used; Found becomes Chosen.
	chosen := mk(`chosen\mo.exe`)
	var validated string
	h.app.chooseFileFn = func(context.Context) (string, error) { return chosen, nil }
	h.app.validateMoleFn = func(ctx context.Context, p string) error { validated = p; return nil }
	if _, err := h.app.ChooseMoleLocation(); err != nil {
		t.Fatalf("ChooseMoleLocation: %v", err)
	}
	if validated != chosen {
		t.Fatalf("validated %q, want %q", validated, chosen)
	}
	if got := h.app.ensureSettingsLoaded().MolePath; got != chosen {
		t.Fatalf("saved MolePath = %q", got)
	}
	if p, err := h.app.client.Path(); err != nil || p != chosen {
		t.Fatalf("client path = %q, %v", p, err)
	}
	st := h.app.GetSettings()
	if st.Mole.Found != "Chosen manually in Settings" || st.Mole.Install != "Unknown" {
		t.Fatalf("mole info after choose = %+v", st.Mole)
	}
	// Default validator refuses a missing file without running mo.
	if err := defaultValidateMole(context.Background(), filepath.Join(base, "nope.exe")); err == nil {
		t.Fatal("missing mo should be rejected")
	}
}

func cPath(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "invalid.exe")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGetStatusIncludesDriveList(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.drivesFn = func() ([]appview.DriveInfo, error) {
		return []appview.DriveInfo{
			drive("C", "Windows", appview.DriveWindows, 1000, 400),
			drive("D", "Data", appview.DriveFixed, 2000, 0),
			drive("E", "Travel", appview.DriveUSB, 300, 100),
			drive("Z", "Share", appview.DriveNetwork, 5000, 2000),
		}, nil
	}
	p := h.app.GetStatus()
	if len(p.Drives) != 4 || p.Drives[1].Free == nil || *p.Drives[1].Free != 0 || p.Drives[2].Type != appview.DriveUSB || p.Drives[3].Type != appview.DriveNetwork {
		t.Fatalf("status drives = %+v", p.Drives)
	}
}

func TestAppDiskDefaultMissingAndNoUSBAutoScan(t *testing.T) {
	h := newSettingsHarness(t)
	root := mole.AnalyzeResult{
		ScanStatus: mole.Opt[string]{Value: mole.ScanComplete, OK: true},
		Path:       mole.Opt[string]{Value: `C:\`, OK: true},
		Entries: mole.Opt[[]mole.AnalyzeEntry]{OK: true, Value: []mole.AnalyzeEntry{
			{Name: mole.Opt[string]{Value: "Users", OK: true}, Path: mole.Opt[string]{Value: `C:\Users`, OK: true}, Size: mole.Opt[int64]{Value: 1000, OK: true}, IsDir: mole.Opt[bool]{Value: true, OK: true}},
		}},
	}
	// Replace the hub's analyze function with a fake that records paths.
	a := h.app
	a.disk = appview.NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		h.mu.Lock()
		h.analyses = append(h.analyses, path)
		h.mu.Unlock()
		res := root
		res.Path = mole.Opt[string]{Value: path, OK: true}
		return res, nil
	}, func() ([]appview.DriveInfo, error) { return a.drivesFn() }, "C", filepath.Join(t.TempDir(), "disk-cache.json"))
	h.drives = []appview.DriveInfo{
		drive("C", "Windows", appview.DriveWindows, 1000, 400),
		drive("E", "Travel", appview.DriveUSB, 300, 100),
	}
	// Saved default drive D is not connected (unplugged): Disk falls back to C.
	if _, err := a.SaveSettings(settings.Settings{Theme: "system", Glass: true, Start: "status", DefaultDrive: "D", DailyCheck: true}); err != nil {
		t.Fatal(err)
	}
	p := a.GetDisk()
	if p.Target.Letter != "C" || !strings.Contains(p.Notice, "Default drive not found") {
		t.Fatalf("default missing payload target=%+v notice=%q", p.Target, p.Notice)
	}
	if !p.CanAutoScan {
		t.Fatal("Windows fallback should offer auto-scan")
	}
	if len(h.analyses) != 0 {
		t.Fatal("GetDisk must not scan by itself")
	}
	// Choosing USB drive never auto scans and never starts a scan on its own.
	if _, err := a.SelectDrive("E"); err != nil {
		t.Fatalf("SelectDrive E: %v", err)
	}
	p = a.GetDisk()
	if p.Target.Letter != "E" || p.CanAutoScan || p.Scan.Scanning {
		t.Fatalf("USB target = %+v canAuto=%v scan=%+v", p.Target, p.CanAutoScan, p.Scan)
	}
	if len(h.analyses) != 0 {
		t.Fatal("selecting USB started a scan")
	}
	// Invalid drive letters and paths are rejected in Go.
	if _, err := a.SelectDrive("Q"); err == nil {
		t.Fatal("missing drive accepted")
	}
	if _, err := a.SelectDrive(`C:\Windows`); err == nil {
		t.Fatal("path sent as drive accepted")
	}
	// Explicit StartScan scans the USB drive.
	if _, err := a.StartScan(); err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for a.GetDisk().Scan.Scanning && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	p = a.GetDisk()
	if !p.View.HasScan || p.View.ScannedAt == 0 {
		t.Fatalf("USB scan result = %+v", p.View)
	}
	h.mu.Lock()
	if len(h.analyses) != 1 || h.analyses[0] != `E:\` {
		t.Fatalf("analyze paths = %v", h.analyses)
	}
	h.mu.Unlock()
}

func TestChooseFolderThroughAppInjectsGoChooser(t *testing.T) {
	h := newSettingsHarness(t)
	a := h.app
	a.disk = appview.NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		h.mu.Lock()
		h.analyses = append(h.analyses, path)
		h.mu.Unlock()
		return mole.AnalyzeResult{ScanStatus: mole.Opt[string]{Value: mole.ScanComplete, OK: true}, Path: mole.Opt[string]{Value: path, OK: true}}, nil
	}, func() ([]appview.DriveInfo, error) { return a.drivesFn() }, "C", "")
	folder := filepath.Join(t.TempDir(), "Folder With Spaces")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	// Dialog returns a path from Go; frontend sends no path at all.
	a.chooseFolderFn = func(context.Context) (string, error) { return folder, nil }
	p, err := a.ChooseFolder()
	if err != nil {
		t.Fatalf("ChooseFolder: %v", err)
	}
	if p.Target.Kind != "folder" || p.Target.Path != folder || p.Target.Name != "Folder With Spaces" {
		t.Fatalf("folder payload = %+v", p.Target)
	}
	if _, err := a.StartScan(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for a.GetDisk().Scan.Scanning && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.analyses) != 1 || h.analyses[0] != folder {
		t.Fatalf("analyze paths = %v, want [%s]", h.analyses, folder)
	}
	// Cancelled dialog changes nothing.
	a.chooseFolderFn = func(context.Context) (string, error) { return "", nil }
	if p2, err := a.ChooseFolder(); err != nil || p2.Target.ID != p.Target.ID {
		t.Fatalf("cancel changed target: %+v, %v", p2.Target, err)
	}
}

func TestCheckUpdateRespectsDailySwitch(t *testing.T) {
	h := newSettingsHarness(t)
	var mu sync.Mutex
	fetches := 0
	h.app.updateChecker = &update.Checker{
		Now: func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
		Fetch: func(context.Context) ([]byte, error) {
			mu.Lock()
			fetches++
			mu.Unlock()
			return []byte(`[{"tag_name":"V1.49.0-windows","body":"notes"}]`), nil
		},
		StatePath: filepath.Join(t.TempDir(), "update-check.json"),
	}
	if _, err := h.app.SaveSettings(settings.Settings{Theme: "system", Glass: true, Start: "status", DefaultDrive: "C", DailyCheck: false}); err != nil {
		t.Fatal(err)
	}
	st := h.app.CheckUpdate(false)
	if st.Notice != nil || fetches != 0 {
		t.Fatalf("daily off automatic check: notice=%+v fetches=%d", st.Notice, fetches)
	}
	// Check now still works with daily checking off.
	st = h.app.CheckUpdate(true)
	if st.Notice == nil || st.Notice.Available != "1.49.0" || fetches != 1 {
		t.Fatalf("Check now with daily off: %+v fetches=%d", st.Notice, fetches)
	}
}

func TestStaleMolePathIsRevalidatedAtLoad(t *testing.T) {
	h := newSettingsHarness(t)
	stale := filepath.Join(t.TempDir(), "gone", "mo.exe")
	if err := os.MkdirAll(filepath.Dir(h.settings), 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"theme":"dark","glass":true,"start":"status","defaultDrive":"C","dailyCheck":true,"molePath":` + strconvQuote(stale) + `}`
	if err := os.WriteFile(h.settings, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	defer a.stopAll()
	a.settingsPath = h.settings
	a.iconsDir = h.icons
	a.windowsDrive = "C"
	var checked string
	a.validateMoleFn = func(_ context.Context, p string) error {
		checked = p
		return errors.New("gone")
	}
	a.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		return mole.VersionInfo{Raw: "Mole version 1.48.0"}, nil
	}
	got := a.ensureSettingsLoaded()
	if checked != stale {
		t.Fatalf("saved path was not re-validated: checked %q", checked)
	}
	if got.MolePath != "" {
		t.Fatalf("stale MolePath kept: %q", got.MolePath)
	}
	if a.client.MoPath != "" {
		t.Fatalf("client still uses stale path: %q", a.client.MoPath)
	}
	// The corrected file no longer carries the dead path.
	saved, err := os.ReadFile(h.settings)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "molePath") {
		t.Fatalf("settings file still has stale molePath: %s", saved)
	}
	info := a.GetSettings().Mole
	if !strings.Contains(info.Found, "Saved location no longer works") {
		t.Fatalf("Mole panel does not mention stale location: %+v", info)
	}
	if info.Path == stale {
		t.Fatalf("still reporting stale path: %+v", info)
	}

	// A saved path that still works is kept and reported as chosen manually.
	good := filepath.Join(t.TempDir(), "mo.exe")
	if err := os.WriteFile(good, []byte("mo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.settings, []byte(`{"molePath":`+strconvQuote(good)+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b := NewApp()
	defer b.stopAll()
	b.settingsPath = h.settings
	b.windowsDrive = "C"
	b.validateMoleFn = func(_ context.Context, p string) error {
		if p != good {
			return errors.New("wrong path")
		}
		return nil
	}
	b.moVersionFn = func(context.Context) (mole.VersionInfo, error) {
		return mole.VersionInfo{Raw: "Mole version 1.48.0"}, nil
	}
	if info := b.GetSettings().Mole; info.Found != "Chosen manually in Settings" || info.Path != good {
		t.Fatalf("valid saved path info = %+v", info)
	}
	if b.client.MoPath != good {
		t.Fatalf("client path = %q, want %q", b.client.MoPath, good)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestSelectingNonDefaultDriveNeverAutoScans(t *testing.T) {
	h := newSettingsHarness(t)
	a := h.app
	h.drives = []appview.DriveInfo{
		drive("C", "Windows", appview.DriveWindows, 1000, 400),
		drive("D", "Data", appview.DriveFixed, 2000, 500),
	}
	a.disk = appview.NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		h.mu.Lock()
		h.analyses = append(h.analyses, path)
		h.mu.Unlock()
		return mole.AnalyzeResult{
			ScanStatus: mole.Opt[string]{Value: mole.ScanComplete, OK: true},
			Path:       mole.Opt[string]{Value: path, OK: true},
		}, nil
	}, func() ([]appview.DriveInfo, error) { return a.drivesFn() }, "C", filepath.Join(t.TempDir(), "disk-cache.json"))

	// Opening on the default drive offers auto-scan, but nothing runs yet.
	p := a.GetDisk()
	if p.Target.Letter != "C" || !p.CanAutoScan {
		t.Fatalf("default open = %+v canAuto=%v", p.Target, p.CanAutoScan)
	}
	if len(h.analyses) != 0 {
		t.Fatal("GetDisk started a scan by itself")
	}
	// Picking a non-default local drive that was never scanned must not start
	// a scan and must not offer to auto-scan it.
	p, err := a.SelectDrive("D")
	if err != nil {
		t.Fatalf("SelectDrive D: %v", err)
	}
	if p.Target.Letter != "D" {
		t.Fatalf("target = %+v, want D", p.Target)
	}
	if p.CanAutoScan || p.Scan.Scanning {
		t.Fatalf("picking D offered or started a scan: canAuto=%v scan=%+v", p.CanAutoScan, p.Scan)
	}
	// Even after polling, the picked drive stays un-scanned until Scan is clicked.
	for i := 0; i < 5; i++ {
		time.Sleep(20 * time.Millisecond)
		p = a.GetDisk()
		if p.CanAutoScan || p.Scan.Scanning {
			t.Fatalf("poll %d auto-scanned picked drive: canAuto=%v scan=%+v", i, p.CanAutoScan, p.Scan)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.analyses) != 0 {
		t.Fatalf("picking non-default drive started analysis: %v", h.analyses)
	}
}

func TestChooseFolderRefusesNetworkPathsPlainly(t *testing.T) {
	h := newSettingsHarness(t)
	a := h.app
	a.disk = appview.NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		h.mu.Lock()
		h.analyses = append(h.analyses, path)
		h.mu.Unlock()
		return mole.AnalyzeResult{}, nil
	}, func() ([]appview.DriveInfo, error) { return a.drivesFn() }, "C", "")
	before := a.GetDisk().Target
	for _, bad := range []string{`\\server\share\folder`, `\\?\C:\Folder`, `\\.\C:\Folder`, `C:\Folder.`, `C:\Folder:stream`} {
		a.chooseFolderFn = func(context.Context) (string, error) { return bad, nil }
		p, err := a.ChooseFolder()
		if err == nil {
			t.Fatalf("bad folder %q accepted", bad)
		}
		if p.Target.ID != before.ID {
			t.Fatalf("bad folder %q changed target", bad)
		}
		if strings.Contains(err.Error(), "mole:") || strings.Contains(err.Error(), "%") {
			t.Fatalf("bad folder error is technical: %q", err.Error())
		}
	}
	if len(h.analyses) != 0 {
		t.Fatalf("bad folders started a scan: %v", h.analyses)
	}
}

func TestSetLastPageSavesOnlyRealPages(t *testing.T) {
	h := newSettingsHarness(t)
	// First a normal save, then remember real pages.
	if _, err := h.app.SaveSettings(settings.Settings{Theme: "light", Glass: true, Start: settings.StartLast, DefaultDrive: "C", DailyCheck: true}); err != nil {
		t.Fatal(err)
	}
	if got := h.app.ensureSettingsLoaded(); got.Start != settings.StartLast || got.LastPage != "" {
		t.Fatalf("after save = %+v", got)
	}
	if err := h.app.SetLastPage("apps"); err != nil {
		t.Fatalf("SetLastPage apps: %v", err)
	}
	got := h.app.ensureSettingsLoaded()
	if got.LastPage != "apps" || got.Start != settings.StartLast || got.Theme != "light" {
		t.Fatalf("settings after apps = %+v", got)
	}
	// Never save Settings (or any unknown value) as the last page.
	for _, bad := range []string{"settings", "last", "", "future", "Settings"} {
		if err := h.app.SetLastPage(bad); err != nil {
			t.Fatalf("SetLastPage(%q): %v", bad, err)
		}
	}
	if got := h.app.ensureSettingsLoaded(); got.LastPage != "apps" {
		t.Fatalf("bad page overwrote lastPage: %+v", got)
	}
	// A fresh app still reads start last + lastPage apps; SaveSettings keeps it.
	a2 := NewApp()
	defer a2.stopAll()
	a2.settingsPath = h.settings
	a2.windowsDrive = "C"
	init := a2.Init().Settings
	if init.Start != settings.StartLast || init.LastPage != "apps" {
		t.Fatalf("reloaded settings = %+v", init)
	}
	st, err := a2.SaveSettings(init)
	if err != nil {
		t.Fatal(err)
	}
	if st.Settings.LastPage != "apps" || st.Settings.Start != settings.StartLast {
		t.Fatalf("saved settings = %+v", st.Settings)
	}
	// Reset clears the remembered page.
	if _, err := a2.ResetSettings(); err != nil {
		t.Fatal(err)
	}
	if got := a2.ensureSettingsLoaded(); got.LastPage != "" || got.Start != settings.StartStatus {
		t.Fatalf("after reset = %+v", got)
	}
}
