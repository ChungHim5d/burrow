package uninstall_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"Burrow/internal/testsandbox"
	"Burrow/internal/uninstall"
)

// A Publisher that appears only between scan and move must still stop the move.
func TestLeftoversPublisherRuleAtMoveTime(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.sb.Root, "Programs", "Late Pub")
	_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
	app, key := h.addLeftoverApp("Late Pub", dir, "latepub")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	other := testRootHKLM + `\Unrelated Tool`
	h.reg.Set(other, "DisplayName", "Unrelated Tool")
	h.reg.Set(other, "UninstallString", `"C:\Other\un.exe"`)
	h.reg.Set(other, "Publisher", "Late Pub")
	res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
	if err != nil || len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "publisher") {
		t.Fatalf("move = %+v, %v", res, err)
	}
	if len(h.bin.Attempts()) != 0 {
		t.Fatal("publisher folder reached the bin")
	}
}

// Changes that keep every mtime (root and newest) must still be caught by the
// file count or total size in the aggregate snapshot.
func TestLeftoversAggregateCountAndSizeOnly(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour)
	newest := time.Now().Add(-1 * time.Hour)
	cases := []struct {
		name   string
		change func(h *harness, dir string)
	}{
		{"count only (empty file removed)", func(h *harness, dir string) {
			_ = h.sb.Remove(filepath.Join(dir, "deep", "empty.bin"))
		}},
		{"size only (old file resized, mtime restored)", func(h *harness, dir string) {
			f := filepath.Join(dir, "deep", "old.bin")
			_ = h.sb.WriteFile(f, []byte("abcdefgh"), 0o644)
			_ = os.Chtimes(f, old, old)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			dir := filepath.Join(h.sb.Root, "Programs", "Agg2 App")
			deep := filepath.Join(dir, "deep")
			_ = h.sb.WriteFile(filepath.Join(deep, "old.bin"), []byte("abc"), 0o644)
			_ = h.sb.WriteFile(filepath.Join(deep, "empty.bin"), nil, 0o644)
			_ = h.sb.WriteFile(filepath.Join(deep, "new.bin"), []byte("n"), 0o644)
			for _, p := range []string{filepath.Join(deep, "old.bin"), filepath.Join(deep, "empty.bin"), deep, dir} {
				_ = os.Chtimes(p, old, old)
			}
			_ = os.Chtimes(filepath.Join(deep, "new.bin"), newest, newest)
			app, key := h.addLeftoverApp("Agg2 App", dir, "agg2app")
			h.finishGone(app, key)
			view, err := h.mgr.ScanLeftovers(app.ID)
			if err != nil || len(view.Items) != 1 {
				t.Fatalf("scan = %+v, %v", view, err)
			}
			c.change(h, dir)
			for _, p := range []string{deep, dir} {
				_ = os.Chtimes(p, old, old)
			}
			res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
			if err != nil || len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "changed since the scan") {
				t.Fatalf("result = %+v, %v", res, err)
			}
			if len(h.bin.Attempts()) != 0 {
				t.Fatal("changed item reached the bin")
			}
		})
	}
}

// APPDATA configured through a junction alias: the real folder (no link in
// its own spelling) must still be recognised as APPDATA and never offered.
func TestLeftoversAppDataJunctionAliasRejected(t *testing.T) {
	var real string
	h := newHarness(t, func(sb *testsandbox.Sandbox, cfg *uninstall.Config) {
		real = filepath.Join(sb.Root, "RealRoaming")
		_ = sb.MkdirAll(real, 0o755)
		alias := filepath.Join(sb.Root, "AliasRoaming")
		mkJunctionT(t, alias, real)
		cfg.AppData = alias
	})
	_ = h.sb.WriteFile(filepath.Join(real, "x.txt"), []byte("x"), 0o644)
	app, key := h.addLeftoverApp("Alias App", real, "aliasapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, it := range view.Items {
		if strings.EqualFold(it.Path, real) {
			t.Fatalf("APPDATA (via junction alias) offered: %+v", it)
		}
	}
}

// The user profile configured with an 8.3 alias must still block the real
// profile folder.
func TestLeftoversProfileShortNameAliasRejected(t *testing.T) {
	var real string
	h := newHarness(t, func(sb *testsandbox.Sandbox, cfg *uninstall.Config) {
		real = filepath.Join(sb.Root, "Users", "LongProfileName")
		_ = sb.MkdirAll(real, 0o755)
		cfg.UserProfile = filepath.Join(sb.Root, "Users", "LONGPR~1")
	})
	short := filepath.Join(h.sb.Root, "Users", "LONGPR~1")
	defer uninstall.SetLongPathNameForTest(func(p string) string {
		if strings.EqualFold(filepath.Clean(p), short) {
			return real
		}
		return p
	})()
	_ = h.sb.WriteFile(filepath.Join(real, "x.txt"), []byte("x"), 0o644)
	app, key := h.addLeftoverApp("Short App", real, "shortapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, it := range view.Items {
		if strings.EqualFold(it.Path, real) {
			t.Fatalf("profile (8.3 alias) offered: %+v", it)
		}
	}
}

// A plain error from the bin with the item gone afterwards is Unconfirmed
// ("may have been deleted permanently"), never Failed/left.
func TestLeftoversPlainErrorButGoneIsUnconfirmed(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.sb.Root, "Programs", "Gone App")
	_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
	app, key := h.addLeftoverApp("Gone App", dir, "goneapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	h.bin.BeforeMove = func(p string) { _ = h.sb.RemoveAll(p) }
	h.bin.FailPath(dir, syscall.Errno(5))
	res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
	if err != nil || len(res.Unconfirmed) != 1 || len(res.Failed) != 0 || len(res.Moved) != 0 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if !strings.Contains(res.Unconfirmed[0].Reason, "deleted permanently") {
		t.Fatalf("reason = %q", res.Unconfirmed[0].Reason)
	}
}
