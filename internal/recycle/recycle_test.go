package recycle_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	. "Burrow/internal/recycle"
	"Burrow/internal/testsandbox"
)

// These tests only use a temp sandbox. The real ShellBin is never asked to
// move a file (only its pre-checks that return before the shell are called).

func mkJunction(t *testing.T, link, target string) {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
}

func TestSnapshotDetectsChangesAndTreeFindsLinks(t *testing.T) {
	sb := testsandbox.New(t)
	fs := NewFS(sb.Guard)
	dir := filepath.Join(sb.Root, "folder")
	if err := sb.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := fs.Snapshot(dir)
	if err != nil || !snap.Exists || !snap.IsDir || snap.Reparse {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	same, err := fs.Snapshot(dir)
	if err != nil || !Same(snap, same) {
		t.Fatalf("unchanged snapshot differs: %+v vs %+v (%v)", snap, same, err)
	}
	tree, err := fs.Tree(dir)
	if err != nil || tree.ItemCount != 1 || tree.Size != 5 || tree.HasReparse || tree.Truncated {
		t.Fatalf("tree = %+v, %v", tree, err)
	}
	// Modify the root mtime: snapshot must differ.
	later := time.Unix(0, snap.ModTimeUnixNano).Add(2 * time.Hour)
	if err := os.Chtimes(dir, later, later); err != nil {
		t.Fatal(err)
	}
	changed, err := fs.Snapshot(dir)
	if err != nil || Same(snap, changed) {
		t.Fatalf("modified snapshot must differ: %+v vs %+v", snap, changed)
	}
	// A junction inside the folder sets HasReparse and is not descended.
	target := filepath.Join(sb.Root, "target")
	if err := sb.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sb.WriteFile(filepath.Join(target, "x.bin"), []byte("1234567"), 0o644); err != nil {
		t.Fatal(err)
	}
	mkJunction(t, filepath.Join(dir, "link"), target)
	tree, err = fs.Tree(dir)
	if err != nil || !tree.HasReparse {
		t.Fatalf("tree with junction = %+v, %v; want HasReparse", tree, err)
	}
	has, err := fs.PathHasReparse(filepath.Join(dir, "link"))
	if err != nil || !has {
		t.Fatalf("PathHasReparse(link) = %v, %v", has, err)
	}
	has, err = fs.PathHasReparse(dir)
	if err != nil || has {
		t.Fatalf("PathHasReparse(folder) = %v, %v", has, err)
	}
}

func TestSnapshotMissingAndPlainReasons(t *testing.T) {
	sb := testsandbox.New(t)
	fs := NewFS(sb.Guard)
	snap, err := fs.Snapshot(filepath.Join(sb.Root, "nope"))
	if err != nil || snap.Exists {
		t.Fatalf("missing snapshot = %+v, %v", snap, err)
	}
	if got := PlainReason(syscall.Errno(32)); !strings.Contains(got, "in use") {
		t.Fatalf("sharing reason = %q", got)
	}
	if got := PlainReason(errors.New("Access is denied.")); got != "Access was denied." {
		t.Fatalf("access reason = %q", got)
	}
	if got := PlainReason(&UserError{Msg: "It is in use by another program."}); got != "It is in use by another program." {
		t.Fatalf("user error reason = %q", got)
	}
	if got := PlainReason(errors.New("weird")); !strings.Contains(got, "Recycle Bin") {
		t.Fatalf("fallback reason = %q", got)
	}
	if got := NotMoved("It changed since the scan."); got != "Not moved: It changed since the scan." {
		t.Fatalf("NotMoved = %q", got)
	}
}

func TestShellBinPreChecksNeverReachTheShell(t *testing.T) {
	sb := testsandbox.New(t)
	bin := NewShellBin()
	// Missing path: refused before COM is touched.
	err := bin.Move(filepath.Join(sb.Root, "does-not-exist"))
	if err == nil || !strings.Contains(PlainReason(err), "no longer there") {
		t.Fatalf("missing err = %v (%q)", err, PlainReason(err))
	}
	if err := bin.Move(`\\server\share\file.txt`); err == nil {
		t.Fatal("UNC path must be refused")
	}
	// A junction is refused before the shell too.
	dir := filepath.Join(sb.Root, "real")
	if err := sb.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(sb.Root, "link")
	mkJunction(t, link, dir)
	if err := bin.Move(link); err == nil || !strings.Contains(strings.ToLower(PlainReason(err)), "link") {
		t.Fatalf("junction err = %v (%q)", err, PlainReason(err))
	}
	// A folder containing a link is refused before the shell.
	inner := filepath.Join(dir, "inner-link")
	mkJunction(t, inner, filepath.Join(sb.Root, "target2"))
	if err := bin.Move(dir); err == nil || !strings.Contains(strings.ToLower(PlainReason(err)), "link") {
		t.Fatalf("tree-with-link err = %v (%q)", err, PlainReason(err))
	}
}

func TestFixedDriveRejectsUNC(t *testing.T) {
	if FixedDrive(`\\server\share\x`) {
		t.Fatal("UNC must not be a fixed drive")
	}
	if !FixedDrive(filepath.Join(os.TempDir(), "x")) {
		t.Skip("temp folder is not on a fixed drive here")
	}
}
