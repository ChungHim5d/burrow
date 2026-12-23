package setupfiles_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"Burrow/internal/setupfiles"
	"Burrow/internal/testsandbox"
)

type sh struct {
	t         *testing.T
	sb        *testsandbox.Sandbox
	bin       *testsandbox.FakeRecycleExt
	mgr       *setupfiles.Manager
	now       time.Time
	downloads string
}

func newSH(t *testing.T) *sh {
	t.Helper()
	sb := testsandbox.New(t)
	s := &sh{
		t:         t,
		sb:        sb,
		bin:       testsandbox.NewFakeRecycleExt(sb),
		now:       time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC),
		downloads: filepath.Join(sb.Root, "Downloads"),
	}
	if err := sb.MkdirAll(s.downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	s.mgr = setupfiles.New(setupfiles.Config{
		DownloadsDir: func() (string, error) { return s.downloads, nil },
		Bin:          s.bin,
		Now:          func() time.Time { return s.now },
		Guard:        sb.Guard,
	})
	return s
}

func (s *sh) file(name string, size int, age time.Duration) string {
	s.t.Helper()
	p := filepath.Join(s.downloads, name)
	if err := s.sb.WriteFile(p, make([]byte, size), 0o644); err != nil {
		s.t.Fatal(err)
	}
	t := s.now.Add(-age)
	if err := os.Chtimes(p, t, t); err != nil {
		s.t.Fatal(err)
	}
	return p
}

func TestScanSetupFilesRules(t *testing.T) {
	s := newSH(t)
	const day = 24 * time.Hour
	pOld15 := s.file("old15.msi", 30, 15*day)
	pExact14 := s.file("exact14.MSI", 10, 14*day) // exactly 14 days: included
	pCopied := s.file("copied-old-mtime.msi", 12, 20*day)
	s.file("young13.msi", 50, 13*day)
	s.file("just-under14.msi", 40, 14*day-time.Hour)
	s.file("old13d23h59m.msi", 41, 14*day-time.Minute)
	s.file("setup.exe", 60, 30*day)
	s.file("old.msi.exe", 61, 30*day)
	s.file("zero.msi", 0, 30*day)
	s.file(".dotfile.msi", 20, 30*day)
	s.file(".msi", 9, 30*day)
	s.file("sub/nested.msi", 70, 30*day)
	// Hidden attribute: old .msi but hidden -> skipped.
	hidden := s.file("hidden.msi", 25, 30*day)
	hp, _ := windows.UTF16PtrFromString(hidden)
	if err := windows.SetFileAttributes(hp, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
		t.Logf("could not set hidden attribute: %v", err)
	}

	view, err := s.mgr.ScanSetupFiles()
	if err != nil {
		t.Fatalf("ScanSetupFiles: %v", err)
	}
	if view.ScannedAt != s.now.UnixMilli() {
		t.Fatalf("scannedAt = %d", view.ScannedAt)
	}
	want := map[string]int{strings.ToLower(pOld15): 30, strings.ToLower(pExact14): 10, strings.ToLower(pCopied): 12}
	if len(view.Items) != len(want) {
		t.Fatalf("items = %+v, want %d", view.Items, len(want))
	}
	// Sorted by size descending.
	if view.Items[0].SizeBytes < view.Items[1].SizeBytes || view.Items[1].SizeBytes < view.Items[2].SizeBytes {
		t.Fatalf("not sorted by size: %+v", view.Items)
	}
	for _, it := range view.Items {
		if it.Selected {
			t.Fatalf("item ticked by default: %+v", it)
		}
		if size, ok := want[strings.ToLower(it.Path)]; !ok || int64(size) != it.SizeBytes {
			t.Fatalf("unexpected item %+v", it)
		}
		if !strings.HasSuffix(strings.ToLower(it.Name), ".msi") {
			t.Fatalf("non-msi offered: %+v", it)
		}
	}
}

func TestScanSetupFilesEmptyNotFoundAndJunctionDownloads(t *testing.T) {
	s := newSH(t)
	view, err := s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 0 {
		t.Fatalf("empty scan = %+v, %v", view, err)
	}
	// Missing folder.
	s.downloads = filepath.Join(s.sb.Root, "NoDownloads")
	view, err = s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 0 || !strings.Contains(view.Notice, "could not be found") {
		t.Fatalf("missing scan = %+v, %v", view, err)
	}
	// Redirected Downloads (a real folder elsewhere) works.
	s.downloads = filepath.Join(s.sb.Root, "Redirected")
	_ = s.sb.MkdirAll(s.downloads, 0o755)
	_ = s.file("redirected.msi", 11, 20*24*time.Hour)
	view, err = s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("redirected scan = %+v, %v", view, err)
	}
	// Junction Downloads: nothing offered, notice explains.
	real := filepath.Join(s.sb.Root, "RealDownloads")
	_ = s.sb.MkdirAll(real, 0o755)
	realFile := filepath.Join(real, "old.msi")
	_ = s.sb.WriteFile(realFile, make([]byte, 5), 0o644)
	oldT := s.now.Add(-30 * 24 * time.Hour)
	_ = os.Chtimes(realFile, oldT, oldT)
	link := filepath.Join(s.sb.Root, "LinkedDownloads")
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, real)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
	s.downloads = link
	view, err = s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 0 || !strings.Contains(strings.ToLower(view.Notice), "link") {
		t.Fatalf("junction scan = %+v, %v", view, err)
	}
}

func TestMoveSetupFilesSuccessFailuresPoisonStaleAndIdempotent(t *testing.T) {
	s := newSH(t)
	const day = 24 * time.Hour
	p1 := s.file("one.msi", 11, 20*day)
	p2 := s.file("two.msi", 22, 20*day)
	p3 := s.file("three.msi", 33, 20*day)
	pYoung := s.file("young.msi", 5, 5*day)
	view, err := s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 3 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	ids := map[string]string{}
	for _, it := range view.Items {
		ids[it.Name] = it.ID
	}
	s.bin.FailPath(p2, syscall.Errno(5)) // access denied
	s.bin.PoisonPath(p3)                 // claims success, does not move
	res, err := s.mgr.MoveSetupFilesToRecycleBin([]string{ids["one.msi"], ids["two.msi"], ids["three.msi"]})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if len(res.Moved) != 1 || res.Moved[0].Path != p1 {
		t.Fatalf("moved = %+v", res.Moved)
	}
	if len(res.Failed) != 1 || len(res.Unconfirmed) != 1 {
		t.Fatalf("failed = %+v unconfirmed = %+v, want 1 each", res.Failed, res.Unconfirmed)
	}
	reasons := map[string]string{}
	for _, f := range res.Failed {
		reasons[f.Path] = f.Reason
	}
	uncon := map[string]string{}
	for _, f := range res.Unconfirmed {
		uncon[f.Path] = f.Reason
	}
	if reasons[p2] != "Not moved: Access was denied." {
		t.Fatalf("access reason = %q", reasons[p2])
	}
	if uncon[p3] != "Not confirmed: Windows reported it done but Burrow could not confirm it is in the Recycle Bin." {
		t.Fatalf("poison reason = %q", uncon[p3])
	}
	if _, err := os.Lstat(p1); !os.IsNotExist(err) {
		t.Fatal("moved file still exists")
	}
	for _, p := range []string{p2, p3, pYoung} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s disappeared: %v", p, err)
		}
	}
	if len(s.bin.Attempts()) != 3 {
		t.Fatalf("attempts = %v", s.bin.Attempts())
	}
	if _, err := os.Lstat(filepath.Join(s.sb.Root, "recycle", "one.msi")); err != nil {
		t.Fatalf("moved file not in fake recycle: %v", err)
	}
	// Stale/unknown ids and path text are refused without any move.
	before := len(s.bin.Attempts())
	if _, err := s.mgr.MoveSetupFilesToRecycleBin([]string{ids["one.msi"], "setup-9999"}); err == nil {
		t.Fatal("stale id must be refused")
	}
	if _, err := s.mgr.MoveSetupFilesToRecycleBin([]string{`C:\Downloads\evil.msi`}); err == nil {
		t.Fatal("path text must be refused")
	}
	if len(s.bin.Attempts()) != before {
		t.Fatal("refused call moved something")
	}
	// Double click after success: same id returns moved, no second attempt.
	res, err = s.mgr.MoveSetupFilesToRecycleBin([]string{ids["one.msi"]})
	if err != nil || len(res.Moved) != 1 || len(s.bin.Attempts()) != before {
		t.Fatalf("idempotent move = %+v, %v, attempts %v", res, err, s.bin.Attempts())
	}
	// Retry of the failed item after clearing the fault moves it.
	s.bin.FailPath(p2, nil)
	res, err = s.mgr.MoveSetupFilesToRecycleBin([]string{ids["two.msi"]})
	if err != nil || len(res.Moved) != 1 {
		t.Fatalf("retry = %+v, %v", res, err)
	}
}

func TestMoveSetupFilesConcurrentDoubleClickIsSingleFlight(t *testing.T) {
	s := newSH(t)
	p := s.file("click.msi", 10, 20*24*time.Hour)
	view, err := s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.bin.BeforeMove = func(string) {
		once.Do(func() { close(entered) })
		<-release
	}
	done := make(chan error, 1)
	go func() {
		res, err := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
		if err == nil && (len(res.Moved) != 1 || res.Moved[0].Path != p) {
			err = os.ErrInvalid
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("move never reached the fake bin")
	}
	second := make(chan error, 1)
	go func() {
		_, err := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
		second <- err
	}()
	select {
	case err := <-second:
		if err == nil || !strings.Contains(err.Error(), "already") {
			t.Fatalf("concurrent move err = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second double-click call blocked instead of returning busy")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first move: %v", err)
	}
	if len(s.bin.Attempts()) != 1 {
		t.Fatalf("attempts = %v", s.bin.Attempts())
	}
}

func TestMoveSetupFilesRechecksSnapshot(t *testing.T) {
	const day = 24 * time.Hour
	cases := []struct {
		name   string
		change func(t *testing.T, s *sh, path string)
		want   string
	}{
		{"modified", func(t *testing.T, s *sh, p string) {
			nt := s.now.Add(-19 * day)
			if err := os.Chtimes(p, nt, nt); err != nil {
				t.Fatal(err)
			}
		}, "changed"},
		{"deleted", func(t *testing.T, s *sh, p string) {
			if err := s.sb.Remove(p); err != nil {
				t.Fatal(err)
			}
		}, "no longer there"},
		{"replaced by new file", func(t *testing.T, s *sh, p string) {
			if err := s.sb.Remove(p); err != nil {
				t.Fatal(err)
			}
			nt := s.now.Add(-21 * day)
			if err := s.sb.WriteFile(p, make([]byte, 12), 0o644); err != nil {
				t.Fatal(err)
			}
			_ = os.Chtimes(p, nt, nt)
		}, "changed"},
		{"replaced by directory", func(t *testing.T, s *sh, p string) {
			if err := s.sb.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := s.sb.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		}, "changed"},
		{"hidden added", func(t *testing.T, s *sh, p string) {
			hp, _ := windows.UTF16PtrFromString(p)
			if err := windows.SetFileAttributes(hp, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
				t.Logf("cannot set hidden: %v", err)
			}
		}, "changed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSH(t)
			p := s.file("setup.msi", 20, 20*day)
			view, err := s.mgr.ScanSetupFiles()
			if err != nil || len(view.Items) != 1 {
				t.Fatalf("scan = %+v, %v", view, err)
			}
			c.change(t, s, p)
			res, err := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			if len(res.Left) != 1 || len(res.Moved) != 0 {
				t.Fatalf("result = %+v, want left", res)
			}
			if !strings.Contains(strings.ToLower(res.Left[0].Reason), c.want) {
				t.Fatalf("reason = %q, want %q", res.Left[0].Reason, c.want)
			}
			if len(s.bin.Attempts()) != 0 {
				t.Fatalf("changed file reached the bin: %v", s.bin.Attempts())
			}
		})
	}

	t.Run("downloads folder moved elsewhere", func(t *testing.T) {
		s := newSH(t)
		s.file("setup.msi", 20, 20*day)
		view, err := s.mgr.ScanSetupFiles()
		if err != nil || len(view.Items) != 1 {
			t.Fatalf("scan = %+v, %v", view, err)
		}
		other := filepath.Join(s.sb.Root, "OtherDownloads")
		_ = s.sb.MkdirAll(other, 0o755)
		s.downloads = other
		res, err := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
		if err != nil || len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "Downloads folder changed") {
			t.Fatalf("result = %+v, %v", res, err)
		}
		if len(s.bin.Attempts()) != 0 {
			t.Fatal("file moved after Downloads changed")
		}
	})

	t.Run("scanned before busy move", func(t *testing.T) {
		s := newSH(t)
		p := s.file("setup.msi", 20, 20*day)
		// Hold the manager busy with a scan-blocked state check is covered by
		// the concurrent test; here a new scan replaces old ids.
		v1, _ := s.mgr.ScanSetupFiles()
		v2, _ := s.mgr.ScanSetupFiles()
		if v1.Items[0].ID == v2.Items[0].ID {
			t.Fatal("new scan must issue new ids")
		}
		if _, err := s.mgr.MoveSetupFilesToRecycleBin([]string{v1.Items[0].ID}); err == nil {
			t.Fatal("old scan id must be refused")
		}
		if _, err := os.Lstat(p); err != nil {
			t.Fatal("file touched by refused move")
		}
	})
}

// An UnconfirmedError from the bin is its own outcome: never Moved, and a
// retry must not report it as moved either.
func TestMoveSetupFilesUnconfirmedNeverCountsAsMoved(t *testing.T) {
	s := newSH(t)
	p := s.file("unconf.msi", 7, 20*24*time.Hour)
	view, err := s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	s.bin.UnconfirmPath(p)
	res, err := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
	if err != nil || len(res.Moved) != 0 || len(res.Unconfirmed) != 1 || len(res.Failed) != 0 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if res.Unconfirmed[0].Reason != "Not confirmed: Windows reported it done but Burrow could not confirm it is in the Recycle Bin." {
		t.Fatalf("reason = %q", res.Unconfirmed[0].Reason)
	}
	res2, _ := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
	if len(res2.Moved) != 0 {
		t.Fatalf("retry reported unconfirmed item as moved: %+v", res2)
	}
}

// A plain error with the file gone afterwards is Unconfirmed ("may have been
// deleted permanently"), never Failed.
func TestMoveSetupFilesPlainErrorButGoneIsUnconfirmed(t *testing.T) {
	s := newSH(t)
	p := s.file("gone.msi", 7, 20*24*time.Hour)
	view, err := s.mgr.ScanSetupFiles()
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	s.bin.BeforeMove = func(path string) { _ = s.sb.Remove(path) }
	s.bin.FailPath(p, syscall.Errno(5))
	res, err := s.mgr.MoveSetupFilesToRecycleBin([]string{view.Items[0].ID})
	if err != nil || len(res.Unconfirmed) != 1 || len(res.Failed) != 0 || len(res.Moved) != 0 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if !strings.Contains(res.Unconfirmed[0].Reason, "deleted permanently") {
		t.Fatalf("reason = %q", res.Unconfirmed[0].Reason)
	}
}
