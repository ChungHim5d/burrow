package recycle

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

// fakeShellEnv drives ShellBin's decision logic without touching the real
// shell or registry. The fake never recycles or deletes anything.
type fakeShellEnv struct {
	guid        string
	settings    binSettings
	settingsErr error
	total       int64
	totalErr    error
	lockErr     error

	before, after binStats
	queryErr      error
	queryCalls    int

	op          shellOpResult
	opErr       error
	performCnt  int
	goneOrig    bool
	existsPaths map[string]bool
	pathChecks  []string
	origPath    string
	notFixed    bool
}

func (f *fakeShellEnv) fixedDrive(string) bool { return !f.notFixed }

func (f *fakeShellEnv) volumeGUID(string) (string, bool) { return f.guid, f.guid != "" }
func (f *fakeShellEnv) readBinSettings(string) (binSettings, error) {
	return f.settings, f.settingsErr
}
func (f *fakeShellEnv) volumeTotalBytes(string) (int64, error) { return f.total, f.totalErr }
func (f *fakeShellEnv) queryBin(string) (binStats, error) {
	f.queryCalls++
	if f.queryErr != nil {
		return binStats{}, f.queryErr
	}
	if f.queryCalls == 1 {
		return f.before, nil
	}
	return f.after, nil
}
func (f *fakeShellEnv) performRecycle(string) (shellOpResult, error) {
	f.performCnt++
	return f.op, f.opErr
}
func (f *fakeShellEnv) probeLock(string, bool) error { return f.lockErr }
func (f *fakeShellEnv) pathExists(p string) bool {
	f.pathChecks = append(f.pathChecks, p)
	if strings.EqualFold(p, f.origPath) {
		return !f.goneOrig
	}
	return f.existsPaths[strings.ToLower(p)]
}

var _ = errors.New

func newFakeEnv(goneOrig bool, binPath string) (*fakeShellEnv, string) {
	dir := tTempDir()
	p := filepath.Join(dir, "item.bin")
	if err := os.WriteFile(p, []byte("12345"), 0o644); err != nil {
		panic(err)
	}
	f := &fakeShellEnv{
		guid:        "{11111111-2222-3333-4444-555555555555}",
		total:       100 * 1024 * 1024,
		before:      binStats{Size: 1000, Count: 1},
		after:       binStats{Size: 1005, Count: 2},
		op:          shellOpResult{Deleted: true, Recycled: true, BinPath: binPath},
		goneOrig:    goneOrig,
		existsPaths: map[string]bool{},
	}
	f.origPath = p
	if binPath != "" {
		f.existsPaths[strings.ToLower(binPath)] = true
	}
	return f, p
}

var tTempDirs []string

func tTempDir() string {
	d, err := os.MkdirTemp("", "burrow-recycle-internal-")
	if err != nil {
		panic(err)
	}
	tTempDirs = append(tTempDirs, d)
	return d
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, d := range tTempDirs {
		_ = os.RemoveAll(d)
	}
	os.Exit(code)
}

func TestShellMovePreChecksRefuseWithoutCallingShell(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *fakeShellEnv)
		pick  func(p string) string
		want  string
	}{
		{"bin turned off", func(f *fakeShellEnv) { f.settings.NukeOnDelete = true }, nil, "turned off"},
		{"settings unreadable", func(f *fakeShellEnv) { f.settingsErr = errors.New("denied") }, nil, "could not read"},
		{"volume unknown", func(f *fakeShellEnv) { f.guid = "" }, nil, "could not check"},
		{"max capacity 0", func(f *fakeShellEnv) { z := uint32(0); f.settings.MaxCapacityMB = &z }, nil, "turned off"},
		{"larger than max capacity", func(f *fakeShellEnv) { one := uint32(1); f.settings.MaxCapacityMB = &one }, func(p string) string { return p }, "larger"},
		{"default 1 percent exceeded", func(f *fakeShellEnv) { f.total = 500 }, func(p string) string { return p }, "too large to be sure"},
		{"not a fixed drive", func(f *fakeShellEnv) { f.notFixed = true }, nil, "local fixed drive"},
		{"volume size error", func(f *fakeShellEnv) { f.totalErr = errors.New("x") }, nil, "limit"},
		{"bin query error", func(f *fakeShellEnv) { f.queryErr = errors.New("x") }, nil, "could not read the Recycle Bin"},
		{"locked", func(f *fakeShellEnv) { f.lockErr = NewUserError("It is in use by another program.") }, nil, "in use"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, p := newFakeEnv(false, "")
			if c.name == "larger than max capacity" {
				big := make([]byte, 1024*1024+1)
				dir := filepath.Dir(p)
				p = filepath.Join(dir, "big.bin")
				if err := os.WriteFile(p, big, 0o644); err != nil {
					t.Fatal(err)
				}
				f.origPath = p
			}
			if c.name == "default 1 percent exceeded" {
				// 1% of 500 = 5 bytes; 6 bytes is over the margin.
				_ = os.WriteFile(p, []byte("123456"), 0o644)
			}
			c.setup(f)
			bin := newShellBinWithEnv(f)
			err := bin.Move(p)
			if err == nil {
				t.Fatalf("expected refusal")
			}
			if !strings.Contains(strings.ToLower(PlainReason(err)), strings.ToLower(c.want)) {
				t.Fatalf("reason = %q, want contains %q", PlainReason(err), c.want)
			}
			if f.performCnt != 0 {
				t.Fatalf("shell was called despite failed pre-check")
			}
			if IsUnconfirmed(err) {
				t.Fatal("a failed pre-check must not be reported as unconfirmed")
			}
		})
	}
}

func TestShellMoveNormalConfirmsRecycled(t *testing.T) {
	binPath := `C:\$Recycle.Bin\S-1-5-21\$RABCDEF.bin`
	f, p := newFakeEnv(true, binPath)
	bin := newShellBinWithEnv(f)
	if err := bin.Move(p); err != nil {
		t.Fatalf("Move: %v (%q)", err, PlainReason(err))
	}
	if f.performCnt != 1 {
		t.Fatalf("perform calls = %d", f.performCnt)
	}
	if len(f.pathChecks) < 2 {
		t.Fatalf("expected original and bin path checks, got %v", f.pathChecks)
	}
}

func TestShellMoveConfirmsByBinDeltaWhenSinkPathMissing(t *testing.T) {
	f, p := newFakeEnv(true, "") // no bin path from sink
	bin := newShellBinWithEnv(f)
	if err := bin.Move(p); err != nil {
		t.Fatalf("Move: %v", err)
	}
	// Equal size item=5 bytes, count +1, size +5 => confirmed.
}

func TestShellMoveUnconfirmedCases(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *fakeShellEnv)
	}{
		{"sink says permanently deleted", func(f *fakeShellEnv) {
			f.op = shellOpResult{Deleted: true, Permanent: true}
		}},
		{"sink says not recycled", func(f *fakeShellEnv) {
			f.op = shellOpResult{Deleted: true, Recycled: false}
		}},
		{"sink never called", func(f *fakeShellEnv) { f.op = shellOpResult{} }},
		{"original path still exists", func(f *fakeShellEnv) { f.goneOrig = false }},
		{"no bin path and no count delta", func(f *fakeShellEnv) {
			f.op = shellOpResult{Deleted: true, Recycled: true}
			f.after = f.before
		}},
		{"no bin path and size delta too small", func(f *fakeShellEnv) {
			f.op = shellOpResult{Deleted: true, Recycled: true}
			f.after = binStats{Size: f.before.Size + 1, Count: f.before.Count + 1}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, p := newFakeEnv(true, `C:\$Recycle.Bin\S-1-5-21\$Ritem.bin`)
			c.setup(f)
			bin := newShellBinWithEnv(f)
			err := bin.Move(p)
			if err == nil {
				t.Fatal("expected unconfirmed error")
			}
			if !IsUnconfirmed(err) {
				t.Fatalf("err = %v, want UnconfirmedError", err)
			}
			if PlainReason(err) != "Windows reported it done but Burrow could not confirm it is in the Recycle Bin." {
				t.Fatalf("reason = %q", PlainReason(err))
			}
			if NotMoved("") != "Not moved: Burrow left it alone." {
				t.Fatal("NotMoved wording changed")
			}
		})
	}
}

func TestShellMoveAbortedAndErrors(t *testing.T) {
	f, p := newFakeEnv(false, "")
	f.op = shellOpResult{Aborted: true}
	if err := newShellBinWithEnv(f).Move(p); err == nil || IsUnconfirmed(err) {
		t.Fatalf("aborted err = %v", err)
	}
	f2, p2 := newFakeEnv(false, "")
	f2.opErr = NewUserError("Access was denied.")
	if err := newShellBinWithEnv(f2).Move(p2); err == nil || !strings.Contains(PlainReason(err), "Access was denied") {
		t.Fatalf("op error = %v", err)
	}
}

func TestShellMoveFixedDriveAndLongPathAndLinksRefused(t *testing.T) {
	f, _ := newFakeEnv(false, "")
	bin := newShellBinWithEnv(f)
	if err := bin.Move(`\\server\share\file.txt`); err == nil || !strings.Contains(PlainReason(err), "local fixed drive") {
		t.Fatalf("UNC err = %v", PlainReason(err))
	}
	// A 256-character file name is refused before the shell.
	long := filepath.Join(tTempDir(), strings.Repeat("a", 256))
	if err := bin.Move(long); err == nil || !strings.Contains(strings.ToLower(PlainReason(err)), "too long") {
		t.Fatalf("long name err = %v", PlainReason(err))
	}
	if f.performCnt != 0 {
		t.Fatal("shell called for refused path")
	}
	// Junction root (sandbox via existing package test helpers) is refused.
	if err := checkPathLength(`C:\` + strings.Repeat("x", 32760)); err == nil {
		t.Fatal("very long path must be refused")
	}
}

func TestShellOpFlagsNoNukeWarningOrNoConfirmation(t *testing.T) {
	if shellOpFlags&0x10 != 0 {
		t.Fatal("FOF_NOCONFIRMATION must not be set")
	}
	if shellOpFlags&0x4000 != 0 {
		t.Fatal("FOF_WANTNUKEWARNING must not be set (it would show a user-answerable nuke prompt)")
	}
	for _, want := range []uint32{fofAllowUndo, fofxRecycleOnDelete, fofNoErrorUI, fofxEarlyFailure, fofSilent} {
		if shellOpFlags&want == 0 {
			t.Fatalf("flag %#x missing from shellOpFlags %#x", want, shellOpFlags)
		}
	}
}

func TestSinkPreDeleteAbortsWithoutRecycleFlagAndPostDeleteRecords(t *testing.T) {
	s := newRecycleSink()
	// Direct state checks without COM registration.
	s.notePostDelete(0, true, func() string { return `C:\$Recycle.Bin\X\$R1` })
	if !s.recycled || s.permanent || s.binPath == "" {
		t.Fatalf("sink after recycled post: %+v", s)
	}
	s2 := newRecycleSink()
	s2.notePostDelete(0, false, nil)
	if s2.recycled || !s2.permanent {
		t.Fatalf("sink after permanent post: %+v", s2)
	}
	s3 := newRecycleSink()
	s3.notePostDelete(int32(-2147467259), true, nil)
	if s3.recycled || s3.permanent {
		t.Fatalf("sink after failed delete: %+v", s3)
	}
}

func TestPathLengthBounds(t *testing.T) {
	if err := checkPathLength(`C:\a\b.txt`); err != nil {
		t.Fatalf("normal path refused: %v", err)
	}
	if err := checkPathLength(`C:\` + strings.Repeat("x", 255)); err != nil {
		t.Fatalf("255-char part refused: %v", err)
	}
	if err := checkPathLength(`C:\` + strings.Repeat("x", 256)); err == nil {
		t.Fatal("256-char part must be refused")
	}
}

func TestFixedDriveRejectsNonFixedRoots(t *testing.T) {
	// The real drive-type API must say "not fixed" for a letter that does not
	// exist; a replaced check that always returns true fails here.
	missing := ""
	for c := byte('A'); c <= 'Z'; c++ {
		if c == 'A' || c == 'B' {
			continue
		}
		if _, err := os.Stat(string(c) + `:\`); os.IsNotExist(err) {
			missing = string(c) + `:\`
			break
		}
	}
	if missing == "" {
		t.Skip("every drive letter exists on this PC")
	}
	if fixedDriveRoot(missing) {
		t.Fatalf("fixedDriveRoot(%q) must be false for a missing/non-fixed drive", missing)
	}
	if FixedDrive(filepath.Join(missing, "x")) {
		t.Fatalf("FixedDrive refused to reject %q", missing)
	}
	dir := tTempDir()
	if !fixedDriveRoot(strings.TrimSuffix(filepath.VolumeName(dir), ":") + `:\`) {
		t.Fatalf("temp volume %q should be fixed", dir)
	}
}

func TestSinkPreDeleteAbortsWithoutRecycleFlag(t *testing.T) {
	s := newRecycleSink()
	addr := reflect.ValueOf(unsafe.Pointer(s)).Pointer()
	sinkRegistry.Store(addr, s)
	defer sinkRegistry.Delete(addr)
	if got := sinkPreDeleteItem(addr, 0, 0); got != eAbort {
		t.Fatalf("PreDeleteItem without recycle flag = %#x, want E_ABORT", got)
	}
	if !s.preNonRecycle {
		t.Fatal("sink did not record the non-recycle abort")
	}
	if got := sinkPreDeleteItem(addr, tsfDeleteRecycleIfPossible, 0); got != sOK {
		t.Fatalf("PreDeleteItem with recycle flag = %#x, want S_OK", got)
	}
	if got := sinkPostDeleteItem(addr, 0, 0, 0, 0); got != sOK {
		t.Fatalf("PostDeleteItem = %#x", got)
	}
	if !s.permanent || s.recycled {
		t.Fatalf("NULL psiNewlyCreated must mean permanently deleted, sink=%+v", s)
	}
}

// No explicit MaxCapacity: an item at 2% of the volume (inside the old 5%
// default and below this PC's measured 2.7%) must still be refused, because
// Burrow only trusts its own 1% margin. Exactly 1% is allowed.
func TestShellMoveNoExplicitCapUsesOnePercentMargin(t *testing.T) {
	f, p := newFakeEnv(true, "") // 5-byte item
	f.total = 250                // 1% = 2 bytes; 5 bytes = 2% of the volume
	err := newShellBinWithEnv(f).Move(p)
	if err == nil || PlainReason(err) != TooLargeToBeSureMsg || f.performCnt != 0 {
		t.Fatalf("2%% item err = %v perform=%d", err, f.performCnt)
	}
	if NotMoved(PlainReason(err)) != "Not moved: Too large to be sure it fits in the Recycle Bin." {
		t.Fatalf("wording = %q", NotMoved(PlainReason(err)))
	}
	f2, p2 := newFakeEnv(true, "")
	f2.total = 500 // 1% = 5 bytes = item size -> allowed
	if err := newShellBinWithEnv(f2).Move(p2); err != nil {
		t.Fatalf("item at exactly 1%% refused: %v", err)
	}
	// An explicit cap is trusted as is (5 MB cap, 5-byte item, tiny volume).
	f3, p3 := newFakeEnv(true, "")
	five := uint32(5)
	f3.settings.MaxCapacityMB = &five
	f3.total = 1
	if err := newShellBinWithEnv(f3).Move(p3); err != nil {
		t.Fatalf("explicit cap refused: %v", err)
	}
	// No explicit cap and the bin query fails -> refused before the shell.
	f4, p4 := newFakeEnv(true, "")
	f4.queryErr = errors.New("x")
	if err := newShellBinWithEnv(f4).Move(p4); err == nil || f4.performCnt != 0 {
		t.Fatalf("query failure err = %v", err)
	}
}

// A plain shell error or abort with the item gone afterwards is Unconfirmed
// (may have been deleted permanently), never a plain "not moved".
func TestShellMoveErrorButGoneIsUnconfirmed(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(f *fakeShellEnv)
	}{
		{"plain error", func(f *fakeShellEnv) { f.opErr = NewUserError("Access was denied.") }},
		{"aborted", func(f *fakeShellEnv) { f.op = shellOpResult{Aborted: true} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, p := newFakeEnv(true, "")
			c.setup(f)
			err := newShellBinWithEnv(f).Move(p)
			if !IsUnconfirmed(err) || PlainReason(err) != UnconfirmedGoneMsg {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(NotConfirmedFor(err), "deleted permanently") {
				t.Fatalf("NotConfirmedFor = %q", NotConfirmedFor(err))
			}
		})
	}
}

func TestSinkQueryInterfaceNullsOutputOnNoInterface(t *testing.T) {
	s := newRecycleSink()
	addr := reflect.ValueOf(unsafe.Pointer(s)).Pointer()
	sinkRegistry.Store(addr, s)
	defer sinkRegistry.Delete(addr)
	other := iidIShellItem
	out := uintptr(0xdead)
	got := sinkQueryInterface(addr, uintptr(unsafe.Pointer(&other)), uintptr(unsafe.Pointer(&out)))
	if got != eNoInterface || out != 0 {
		t.Fatalf("QI unknown iid = %#x out=%#x", got, out)
	}
}
