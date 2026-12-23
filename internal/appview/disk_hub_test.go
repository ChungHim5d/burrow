package appview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"Burrow/internal/mole"
)

func ptr64(v int64) *int64 { return &v }

func testDrive(letter, label, typ string, total, free int64) DriveInfo {
	return DriveInfo{Letter: letter, Label: label, Type: typ, Total: ptr64(total), Free: ptr64(free)}
}

func oneDrive() []DriveInfo {
	return []DriveInfo{testDrive("C", "Windows", DriveWindows, 1000, 400)}
}
func twoDrives() []DriveInfo {
	return []DriveInfo{testDrive("C", "Windows", DriveWindows, 1000, 400), testDrive("D", "Data", DriveFixed, 2000, 500)}
}
func fourDrives() []DriveInfo {
	return []DriveInfo{
		testDrive("C", "Windows", DriveWindows, 1000, 400),
		testDrive("D", "Data", DriveFixed, 2000, 0), // full drive
		testDrive("E", "Travel stick", DriveUSB, 300, 100),
		testDrive("Z", "Home share", DriveNetwork, 5000, 2000),
	}
}

func waitHubIdle(t *testing.T, h *DiskHub) DiskPayload {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		p := h.Payload()
		if !p.Scan.Scanning {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for DiskHub scan to finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDiskHubDriveListsOneTwoFourAndFull(t *testing.T) {
	cases := []struct {
		name   string
		drives []DriveInfo
	}{
		{"one", oneDrive()},
		{"two", twoDrives()},
		{"four", fourDrives()},
	}
	root := mustAnalyze(t, "analyze.json")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			drives := c.drives
			h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
				return root, nil
			}, func() ([]DriveInfo, error) { return append([]DriveInfo{}, drives...), nil }, "C", "")
			defer h.Close()
			p := h.Payload()
			if len(p.Drives) != len(drives) {
				t.Fatalf("drives = %d, want %d", len(p.Drives), len(drives))
			}
			if p.Drives[0].Letter != "C" || p.Drives[0].Type != DriveWindows || !p.Drives[0].Current || !p.Drives[0].Default {
				t.Fatalf("first drive = %+v", p.Drives[0])
			}
			if len(drives) == 4 {
				d := p.Drives[1]
				if d.Letter != "D" || d.Type != DriveFixed || d.Free == nil || *d.Free != 0 || d.Total == nil || *d.Total != 2000 {
					t.Fatalf("full drive = %+v", d)
				}
				if p.Drives[2].Type != DriveUSB || p.Drives[3].Type != DriveNetwork {
					t.Fatalf("drive types = %+v", p.Drives)
				}
			}
		})
	}
}

func TestDiskHubDefaultMissingFallsBackToWindowsWithNotice(t *testing.T) {
	drives := []DriveInfo{testDrive("C", "Windows", DriveWindows, 1000, 400), testDrive("E", "Travel stick", DriveUSB, 300, 100)}
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		t.Fatal("no scan should start from Payload")
		return mole.AnalyzeResult{}, nil
	}, func() ([]DriveInfo, error) { return drives, nil }, "C", "")
	defer h.Close()
	h.SetDefaultDrive("D") // unplugged / missing
	p := h.Payload()
	if p.Target.Letter != "C" || p.Target.Kind != "drive" {
		t.Fatalf("target = %+v, want C", p.Target)
	}
	if !strings.Contains(p.Notice, "Default drive not found, using the Windows drive") {
		t.Fatalf("notice = %q", p.Notice)
	}
	if !p.CanAutoScan {
		t.Fatal("Windows drive is local and may auto-scan on first open")
	}
	for _, d := range p.Drives {
		if d.Default {
			t.Fatalf("missing default drive must not tag another drive as Default: %+v", d)
		}
	}
}

func TestDiskHubUSBAndNetworkNeverAutoScan(t *testing.T) {
	drives := fourDrives()
	var mu sync.Mutex
	calls := 0
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return mustAnalyze(t, "analyze.json"), nil
	}, func() ([]DriveInfo, error) { return drives, nil }, "C", "")
	defer h.Close()
	h.SetDefaultDrive("E") // USB drive as default
	p := h.Payload()
	if p.Target.Letter != "E" || p.CanAutoScan {
		t.Fatalf("USB default = %+v canAuto=%v, must not auto scan", p.Target, p.CanAutoScan)
	}
	if p.Scan.Scanning {
		t.Fatal("USB drive started scanning on open")
	}
	mustDrives := []string{"Z", "E"}
	for _, letter := range mustDrives {
		if _, err := h.SelectDrive(letter); err != nil {
			t.Fatalf("SelectDrive %s: %v", letter, err)
		}
		p = h.Payload()
		if p.Scan.Scanning || p.CanAutoScan {
			t.Fatalf("%s drive auto scanned: %+v", letter, p.Scan)
		}
	}
	mu.Lock()
	if calls != 0 {
		t.Fatalf("analyze called %d times without a Scan click", calls)
	}
	mu.Unlock()
	// An explicit click (StartScan) still scans a network drive.
	if _, err := h.SelectDrive("Z"); err != nil {
		t.Fatal(err)
	}
	if err := h.StartScan(); err != nil {
		t.Fatalf("explicit StartScan on network drive: %v", err)
	}
	p = waitHubIdle(t, h)
	if !p.View.HasScan {
		t.Fatalf("network scan did not complete: %+v", p.View)
	}
}

func TestDiskHubSelectDriveValidatesAndDoesNotAutoScan(t *testing.T) {
	drives := twoDrives()
	var mu sync.Mutex
	var paths []string
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		paths = append(paths, path)
		mu.Unlock()
		return mustAnalyze(t, "analyze.json"), nil
	}, func() ([]DriveInfo, error) { return drives, nil }, "C", "")
	defer h.Close()
	p := h.Payload()
	if !p.CanAutoScan {
		t.Fatal("first payload should offer auto-scan for C")
	}
	// Second Payload must not offer auto-scan again.
	if h.Payload().CanAutoScan {
		t.Fatal("auto-scan must be offered only once")
	}
	if _, err := h.SelectDrive("D"); err != nil {
		t.Fatalf("SelectDrive D: %v", err)
	}
	p = h.Payload()
	if p.Target.Letter != "D" || p.Target.Path != `D:\` || p.View.HasScan || p.Scan.Scanning || p.CanAutoScan {
		t.Fatalf("after select D = %+v", p)
	}
	if _, err := h.SelectDrive("Q"); err == nil {
		t.Fatal("missing drive should be refused")
	}
	if _, err := h.SelectDrive(`D:\evil`); err == nil {
		t.Fatal("non-letter drive input should be refused")
	}
	mu.Lock()
	if len(paths) != 0 {
		t.Fatalf("analyze ran without Scan click: %v", paths)
	}
	mu.Unlock()
	if err := h.StartScan(); err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	waitHubIdle(t, h)
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 1 || paths[0] != `D:\` {
		t.Fatalf("analyze paths = %v, want D:\\", paths)
	}
}

func TestDiskHubFolderWithSpacesValidatedAndPassedSeparately(t *testing.T) {
	base := t.TempDir()
	folder := filepath.Join(base, "My Data Folder With Spaces")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	root := mustAnalyze(t, "analyze.json")
	var mu sync.Mutex
	var got []string
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		got = append(got, path)
		mu.Unlock()
		res := root
		res.Path = mole.Opt[string]{Value: path, OK: true}
		return res, nil
	}, func() ([]DriveInfo, error) { return twoDrives(), nil }, "C", "")
	defer h.Close()
	// Cancelled dialog: empty path changes nothing.
	before := h.Payload().Target.ID
	if _, err := h.ChooseFolder(""); err != nil {
		t.Fatalf("empty folder: %v", err)
	}
	if h.Payload().Target.ID != before {
		t.Fatal("empty path changed target")
	}
	// Missing folder is refused.
	if _, err := h.ChooseFolder(filepath.Join(base, "does not exist")); err == nil {
		t.Fatal("missing folder should be refused")
	}
	p, err := h.ChooseFolder(folder)
	if err != nil {
		t.Fatalf("ChooseFolder: %v", err)
	}
	if p.Target.Kind != "folder" || p.Target.Name != "My Data Folder With Spaces" || p.Target.Path != folder {
		t.Fatalf("folder target = %+v", p.Target)
	}
	if p.Scan.Scanning || p.CanAutoScan || p.View.HasScan {
		t.Fatalf("chosen folder must wait for Scan: %+v", p)
	}
	if err := h.StartScan(); err != nil {
		t.Fatalf("folder StartScan: %v", err)
	}
	waitHubIdle(t, h)
	mu.Lock()
	if len(got) != 1 || got[0] != folder {
		t.Fatalf("analyze path = %q, want exact folder %q", got, folder)
	}
	mu.Unlock()
	// Removing the folder after choosing it is refused on the next scan.
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	if err := h.StartScan(); err == nil || !strings.Contains(err.Error(), "could not be found") {
		t.Fatalf("missing chosen folder StartScan err = %v", err)
	}
}

func TestDiskHubPersistsLastResultPerDrive(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "Burrow", "disk-cache.json")
	root := mustAnalyze(t, "analyze.json")
	fixedNow := time.Date(2026, 12, 23, 16, 0, 0, 0, time.UTC)
	h1 := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return root, nil
	}, func() ([]DriveInfo, error) { return twoDrives(), nil }, "C", cache)
	h1.now = func() time.Time { return fixedNow }
	defer h1.Close()
	_ = h1.StartScan()
	p := waitHubIdle(t, h1)
	if !p.View.HasScan || p.View.ScannedAt == 0 {
		t.Fatalf("first scan = %+v", p.View)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	saved := p.View.ScannedAt
	if saved != fixedNow.UnixMilli() {
		t.Fatalf("scannedAt = %d, want %d", saved, fixedNow.UnixMilli())
	}

	// New hub (next launch): cached result appears with its scan time and no mo run.
	calls := 0
	h2 := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		calls++
		return root, nil
	}, func() ([]DriveInfo, error) { return twoDrives(), nil }, "C", cache)
	defer h2.Close()
	p2 := h2.Payload()
	if !p2.View.HasScan || len(p2.View.Entries) != len(p.View.Entries) || p2.View.ScannedAt != saved {
		t.Fatalf("cached payload = %+v, want scannedAt %d", p2.View, saved)
	}
	if calls != 0 {
		t.Fatalf("analyze called %d times to show cached result", calls)
	}
	var cardC DriveCardView
	for _, d := range p2.Drives {
		if d.Letter == "C" {
			cardC = d
		}
	}
	if cardC.ScannedAt != saved {
		t.Fatalf("drive card scan time = %d, want %d", cardC.ScannedAt, saved)
	}
	// Drive D has its own slot: never scanned until selected and scanned.
	if _, err := h2.SelectDrive("D"); err != nil {
		t.Fatal(err)
	}
	if h2.Payload().View.HasScan {
		t.Fatal("D should not inherit C's cached result")
	}
	if err := h2.StartScan(); err != nil {
		t.Fatal(err)
	}
	waitHubIdle(t, h2)
	if calls != 1 {
		t.Fatalf("analyze calls for D = %d, want 1", calls)
	}
	// Corrupt cache file is ignored without crashing.
	bad := filepath.Join(t.TempDir(), "disk-cache.json")
	if err := os.WriteFile(bad, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	h3 := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) { return root, nil },
		func() ([]DriveInfo, error) { return oneDrive(), nil }, "C", bad)
	defer h3.Close()
	if p3 := h3.Payload(); p3.View.HasScan {
		t.Fatalf("corrupt cache should be ignored: %+v", p3.View)
	}
}

func TestDiskHubCancelStopsRunningScan(t *testing.T) {
	started := make(chan struct{})
	var canceled bool
	var mu sync.Mutex
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		close(started)
		<-ctx.Done()
		mu.Lock()
		canceled = true
		mu.Unlock()
		return mole.AnalyzeResult{}, ctx.Err()
	}, func() ([]DriveInfo, error) { return oneDrive(), nil }, "C", "")
	defer h.Close()
	_ = h.Payload()
	if err := h.StartScan(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("scan did not start")
	}
	mid := h.Payload()
	if !mid.Scan.Scanning || mid.Scan.StartedAt == 0 {
		t.Fatalf("mid scan payload = %+v", mid.Scan)
	}
	h.Cancel()
	p := h.Payload()
	if p.Scan.Scanning || !p.Scan.Cancelled {
		t.Fatalf("after cancel = %+v", p.Scan)
	}
	mu.Lock()
	defer mu.Unlock()
	if !canceled {
		t.Fatal("analyze context was not cancelled")
	}
}

func TestDriveHelpers(t *testing.T) {
	if WindowsDriveLetter() == "" {
		t.Fatal("WindowsDriveLetter empty")
	}
	if DriveRoot("d") != `D:\` || DriveRoot("") != "" {
		t.Fatal("DriveRoot failed")
	}
	if PathDriveLetter(`C:\My Folder`) != "C" || PathDriveLetter("relative") != "" {
		t.Fatal("PathDriveLetter failed")
	}
	if !IsLocalDrive(DriveWindows) || !IsLocalDrive(DriveFixed) || IsLocalDrive(DriveUSB) || IsLocalDrive(DriveNetwork) {
		t.Fatal("IsLocalDrive failed")
	}
	ds := fourDrives()
	normalizeDrives(ds, "C")
	if ds[0].Letter != "C" || ds[1].Letter != "D" || ds[1].Label != "Data" {
		t.Fatalf("normalizeDrives = %+v", ds)
	}
	if _, ok := FindDrive(ds, "e"); !ok {
		t.Fatal("FindDrive case-insensitive failed")
	}
}
