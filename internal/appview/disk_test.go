package appview

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"Burrow/internal/mole"
)

func fakeDrive(total, free int64) DriveFunc {
	return func() (int64, int64, error) { return total, free, nil }
}

func waitIdle(t *testing.T, s *DiskSession) DiskPayload {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		p := s.Payload()
		if !p.Scan.Scanning {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for scan to finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDiskRootScanFromTestdata(t *testing.T) {
	analyze := mustAnalyze(t, "analyze.json")
	var gotPath string
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		gotPath = path
		return analyze, nil
	}, fakeDrive(4_000_000, 1_000_000))
	defer s.Close()

	if err := s.StartScan(); err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	p := waitIdle(t, s)
	if gotPath != `C:\Data` {
		t.Fatalf("scanned %q, want root C:\\Data", gotPath)
	}
	if p.View.HasScan != true || p.View.ScanStatus != "partial" || !p.View.Partial {
		t.Fatalf("view = %+v", p.View)
	}
	if len(p.View.Entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(p.View.Entries))
	}
	// Windows used (4M - 1M = 3M) minus scanned total_size (3,146,978) clamps to 0.
	if p.View.Unscanned == nil || *p.View.Unscanned != 0 {
		t.Fatalf("unscanned = %v, want 0", p.View.Unscanned)
	}
	if p.Drive.Total == nil || *p.Drive.Total != 4_000_000 || p.Drive.Free == nil || *p.Drive.Free != 1_000_000 {
		t.Fatalf("drive = %+v", p.Drive)
	}
	// IDs are unique and the analyze map is keyed by the current path.
	seen := map[string]bool{}
	var fileID, dirID string
	for _, e := range p.View.Entries {
		if e.ID == "" || seen[e.ID] {
			t.Fatalf("bad entry id %q", e.ID)
		}
		seen[e.ID] = true
		if e.IsDir && dirID == "" {
			dirID = e.ID
		}
		if !e.IsDir && fileID == "" {
			fileID = e.ID
		}
	}
	if fileID == "" || dirID == "" {
		t.Fatalf("need at least one file and one folder: %+v", p.View.Entries)
	}
	if _, ok := p.Analyze[`C:\Data`]; !ok {
		t.Fatalf("analyze map keys = %v", p.Analyze)
	}
	if p.View.CanBack || len(p.View.Breadcrumb) != 1 || p.View.Breadcrumb[0].ID != "root" {
		t.Fatalf("root breadcrumb = %+v canBack=%v", p.View.Breadcrumb, p.View.CanBack)
	}
	if p.View.ScannedAt <= 0 {
		t.Fatal("ScannedAt not set")
	}

	// Only folders can be drilled; files and unknown IDs are refused.
	if err := s.Drill(fileID); err == nil {
		t.Fatal("drilling a file should fail")
	}
	if err := s.Drill("e9999"); err == nil {
		t.Fatal("drilling an unknown id should fail")
	}
}

func TestDiskPartialUnscannedFromWindows(t *testing.T) {
	res := mustAnalyze(t, "analyze.json") // total_size 3,146,978
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return res, nil
	}, fakeDrive(10_000_000, 6_000_000)) // used = 4,000,000
	defer s.Close()
	if err := s.StartScan(); err != nil {
		t.Fatal(err)
	}
	p := waitIdle(t, s)
	want := int64(4_000_000 - 3_146_978)
	if p.View.Unscanned == nil || *p.View.Unscanned != want {
		t.Fatalf("unscanned = %v, want %d (used - scanned)", p.View.Unscanned, want)
	}

	// Non-partial scans do not carry an unscanned figure.
	complete := res
	complete.ScanStatus = mole.Opt[string]{Value: mole.ScanComplete, OK: true}
	s2 := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return complete, nil
	}, fakeDrive(10_000_000, 6_000_000))
	defer s2.Close()
	_ = s2.StartScan()
	p2 := waitIdle(t, s2)
	if p2.View.Partial || p2.View.Unscanned != nil {
		t.Fatalf("complete scan should not be partial: %+v", p2.View)
	}

	// Drive info unknown: partial is still reported, amount is Unknown.
	s3 := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return res, nil
	}, func() (int64, int64, error) { return 0, 0, errors.New("no drive") })
	defer s3.Close()
	_ = s3.StartScan()
	p3 := waitIdle(t, s3)
	if !p3.View.Partial || p3.View.Unscanned != nil {
		t.Fatalf("unscanned should be nil without drive space: %+v", p3.View)
	}
	if p3.Drive.Total != nil || p3.Drive.Free != nil {
		t.Fatalf("drive should be unknown: %+v", p3.Drive)
	}
}

func TestDiskDrillAndBackByID(t *testing.T) {
	root := mustAnalyze(t, "analyze.json")
	child := mole.AnalyzeResult{
		ScanStatus: mole.Opt[string]{Value: mole.ScanPartial, OK: true},
		Path:       mole.Opt[string]{Value: `C:\Data\文档`, OK: true},
		TotalSize:  mole.Opt[int64]{Value: 500_000, OK: true},
		Entries: mole.Opt[[]mole.AnalyzeEntry]{OK: true, Value: []mole.AnalyzeEntry{
			{
				Name:  mole.Opt[string]{Value: "inner.txt", OK: true},
				Path:  mole.Opt[string]{Value: `C:\Data\文档\inner.txt`, OK: true},
				Size:  mole.Opt[int64]{Value: 500_000, OK: true},
				IsDir: mole.Opt[bool]{Value: false, OK: true},
			},
		}},
	}
	var mu sync.Mutex
	var paths []string
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		paths = append(paths, path)
		mu.Unlock()
		if path == `C:\Data\文档` {
			return child, nil
		}
		if path == `C:\Data` {
			return root, nil
		}
		return mole.AnalyzeResult{}, errors.New("unexpected path")
	}, fakeDrive(4_000_000, 1_000_000))
	defer s.Close()

	if err := s.StartScan(); err != nil {
		t.Fatal(err)
	}
	p := waitIdle(t, s)
	var folderID string
	for _, e := range p.View.Entries {
		if e.Name == "文档" && e.IsDir {
			folderID = e.ID
		}
	}
	if folderID == "" {
		t.Fatal("folder entry not found")
	}
	rootScannedAt := p.View.ScannedAt

	if err := s.Drill(folderID); err != nil {
		t.Fatalf("Drill: %v", err)
	}
	p = waitIdle(t, s)
	if p.View.Path != `C:\Data\文档` || len(p.View.Entries) != 1 || p.View.Entries[0].Name != "inner.txt" {
		t.Fatalf("drilled view = %+v", p.View)
	}
	if !p.View.CanBack || len(p.View.Breadcrumb) != 2 || p.View.Breadcrumb[0].Name != "C:" || p.View.Breadcrumb[1].ID != folderID {
		t.Fatalf("breadcrumb = %+v canBack=%v", p.View.Breadcrumb, p.View.CanBack)
	}
	// Child unscanned = parent entry size (1 MiB from testdata) - scanned 500,000.
	if p.View.Unscanned == nil || *p.View.Unscanned != 1_048_576-500_000 {
		t.Fatalf("child unscanned = %v", p.View.Unscanned)
	}

	// Back returns to the cached parent result without rescanning.
	if err := s.Back(); err != nil {
		t.Fatalf("Back: %v", err)
	}
	p = s.Payload()
	if p.View.Path != `C:\Data` || p.View.ScannedAt != rootScannedAt || len(p.View.Entries) != 4 {
		t.Fatalf("after Back view = %+v", p.View)
	}
	mu.Lock()
	if len(paths) != 2 {
		t.Fatalf("analyze called %d times (%v), want 2", len(paths), paths)
	}
	mu.Unlock()

	// Back at root is a no-op.
	if err := s.Back(); err != nil {
		t.Fatal(err)
	}
	if s.Payload().View.Path != `C:\Data` {
		t.Fatal("Back at root moved the view")
	}
}

func TestDiskDrillCancelKeepsLastResult(t *testing.T) {
	root := mustAnalyze(t, "analyze.json")
	started := make(chan struct{})
	block := make(chan struct{})
	var calls int
	var mu sync.Mutex
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return root, nil
		}
		close(started)
		select {
		case <-ctx.Done():
			return mole.AnalyzeResult{}, ctx.Err()
		case <-block:
			return root, nil
		}
	}, fakeDrive(4_000_000, 1_000_000))
	defer s.Close()

	_ = s.StartScan()
	p := waitIdle(t, s)
	rootAt := p.View.ScannedAt
	folderID := ""
	for _, e := range p.View.Entries {
		if e.IsDir {
			folderID = e.ID
			break
		}
	}
	if err := s.Drill(folderID); err != nil {
		t.Fatal(err)
	}
	<-started
	mid := s.Payload()
	if !mid.Scan.Scanning || mid.Scan.Kind != "drill" || mid.Scan.TargetName == "" || mid.Scan.StartedAt <= 0 {
		t.Fatalf("scan status while drilling = %+v", mid.Scan)
	}
	if mid.View.Path != `C:\Data` || !mid.View.HasScan {
		t.Fatalf("current view should stay on parent while drilling: %+v", mid.View)
	}
	if err := s.Back(); err == nil {
		t.Fatal("Back should be refused while a scan is running")
	}
	if err := s.StartScan(); err != nil {
		t.Fatalf("StartScan while drilling should be a no-op, got %v", err)
	}

	s.Cancel()
	p = s.Payload()
	if p.Scan.Scanning || !p.Scan.Cancelled {
		t.Fatalf("after cancel = %+v", p.Scan)
	}
	if p.View.Path != `C:\Data` || p.View.ScannedAt != rootAt || len(p.View.Entries) != 4 {
		t.Fatalf("cancel must keep the last result: %+v", p.View)
	}
}

func TestDiskRescanCancelErrorKeepLastResult(t *testing.T) {
	root := mustAnalyze(t, "analyze.json")
	var mu sync.Mutex
	mode := "ok"
	block := make(chan struct{})
	started := make(chan struct{})
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		m := mode
		mu.Unlock()
		switch m {
		case "ok":
			return root, nil
		case "err":
			return mole.AnalyzeResult{}, errors.New("mo analyze failed")
		case "missing":
			return mole.AnalyzeResult{}, mole.ErrNotInstalled
		case "block":
			close(started)
			select {
			case <-ctx.Done():
				return mole.AnalyzeResult{}, ctx.Err()
			case <-block:
				return root, nil
			}
		}
		return root, nil
	}, fakeDrive(4_000_000, 1_000_000))
	defer s.Close()

	_ = s.StartScan()
	p := waitIdle(t, s)
	firstAt := p.View.ScannedAt

	mu.Lock()
	mode = "err"
	mu.Unlock()
	_ = s.StartScan()
	p = waitIdle(t, s)
	if p.Scan.Error != "mo analyze failed" || p.Scan.Missing {
		t.Fatalf("error scan = %+v", p.Scan)
	}
	if !p.View.HasScan || len(p.View.Entries) != 4 || p.View.ScannedAt != firstAt {
		t.Fatalf("failed rescan must keep last result: %+v", p.View)
	}

	mu.Lock()
	mode = "missing"
	mu.Unlock()
	_ = s.StartScan()
	p = waitIdle(t, s)
	if !p.Scan.Missing {
		t.Fatalf("missing scan = %+v", p.Scan)
	}

	mu.Lock()
	mode = "block"
	mu.Unlock()
	_ = s.StartScan()
	<-started
	s.Cancel()
	p = s.Payload()
	if !p.Scan.Cancelled || p.Scan.Scanning {
		t.Fatalf("cancel rescan = %+v", p.Scan)
	}
	if !p.View.HasScan || p.View.ScannedAt != firstAt {
		t.Fatalf("cancelled rescan must keep last result: %+v", p.View)
	}
}

func TestDiskAnalyzeNullsTestdata(t *testing.T) {
	res := mustAnalyze(t, "analyze-null.json")
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return res, nil
	}, fakeDrive(4_000_000, 1_000_000))
	defer s.Close()
	_ = s.StartScan()
	p := waitIdle(t, s)
	if len(p.View.Entries) != 4 {
		t.Fatalf("entries = %d", len(p.View.Entries))
	}
	e0 := p.View.Entries[0]
	if e0.Size != nil || e0.IsDir {
		t.Fatalf("null size/is_dir must stay Unknown/file: %+v", e0)
	}
	if p.View.TotalSize != nil {
		t.Fatalf("null total_size should stay nil, got %d", *p.View.TotalSize)
	}
	// Entries whose is_dir is null or false are files and cannot be drilled.
	for _, e := range p.View.Entries {
		if !e.IsDir {
			if err := s.Drill(e.ID); err == nil {
				t.Fatalf("drilling file %+v should fail", e)
			}
		}
	}
	// Partial with unknown total_size but some known sizes: uses known sum.
	if p.View.Unscanned == nil {
		t.Fatal("expected unscanned from known entry sizes")
	}
	// 4M - 1M drive used = 3M; known sizes 2,097,152 + 1,234 + 4,096 = 2,102,482.
	want := int64(3_000_000 - (2_097_152 + 1234 + 4096))
	if *p.View.Unscanned != want {
		t.Fatalf("unscanned = %d, want %d", *p.View.Unscanned, want)
	}
}

func TestDiskScanErrorThenRetryAndRescanReplacesIDs(t *testing.T) {
	root := mustAnalyze(t, "analyze.json")
	fail := true
	var mu sync.Mutex
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return mole.AnalyzeResult{}, errors.New("first try fails")
		}
		return root, nil
	}, fakeDrive(4_000_000, 1_000_000))
	defer s.Close()

	if err := s.StartScan(); err != nil {
		t.Fatal(err)
	}
	p := waitIdle(t, s)
	if p.View.HasScan || p.Scan.Error == "" {
		t.Fatalf("failed first scan = %+v / %+v", p.View, p.Scan)
	}

	mu.Lock()
	fail = false
	mu.Unlock()
	_ = s.StartScan()
	p = waitIdle(t, s)
	if !p.View.HasScan || p.Scan.Error != "" {
		t.Fatalf("retry = %+v / %+v", p.View, p.Scan)
	}
	oldIDs := map[string]bool{}
	for _, e := range p.View.Entries {
		oldIDs[e.ID] = true
	}

	// Rescan replaces entries; old IDs are no longer valid.
	_ = s.StartScan()
	p = waitIdle(t, s)
	for _, e := range p.View.Entries {
		if oldIDs[e.ID] {
			t.Fatalf("rescan reused old id %q", e.ID)
		}
	}
}

func TestDiskCloseCancelsRunningScan(t *testing.T) {
	started := make(chan struct{})
	s := NewDiskSession(`C:\Data`, func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		close(started)
		<-ctx.Done()
		return mole.AnalyzeResult{}, ctx.Err()
	}, fakeDrive(10, 5))
	_ = s.StartScan()
	<-started
	s.Close()
	p := s.Payload()
	if p.Scan.Scanning {
		t.Fatal("scan still running after Close")
	}
	if err := s.StartScan(); err == nil {
		t.Fatal("StartScan after Close should fail")
	}
}

func TestJoinPath(t *testing.T) {
	if got := joinPath(`C:\Users`, "Alice"); got != `C:\Users\Alice` {
		t.Errorf("joinPath = %q", got)
	}
	if got := joinPath(`C:\`, "x"); got != `C:\x` {
		t.Errorf("joinPath trailing slash = %q", got)
	}
	if got := joinPath("", "x"); got != "x" {
		t.Errorf("joinPath empty = %q", got)
	}
}
