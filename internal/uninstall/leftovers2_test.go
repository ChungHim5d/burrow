package uninstall_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/testsandbox"
	"Burrow/internal/uninstall"
)

func TestLeftoversReinstallRefusedAtMove(t *testing.T) {
	t.Run("same key registered again", func(t *testing.T) {
		h := newHarness(t)
		dir := filepath.Join(h.sb.Root, "Programs", "Reinstall App")
		_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
		app, key := h.addLeftoverApp("Reinstall App", dir, "reinstallapp")
		h.finishGone(app, key)
		view, err := h.mgr.ScanLeftovers(app.ID)
		if err != nil || len(view.Items) != 1 {
			t.Fatalf("scan = %+v, %v", view, err)
		}
		// The app is reinstalled between scan and move (same key).
		h.reg.Set(key, "DisplayName", "Reinstall App")
		h.reg.Set(key, "UninstallString", `"C:\Other\un.exe"`)
		res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
		if err != nil {
			t.Fatalf("move: %v", err)
		}
		if len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "installed again") || len(res.Moved) != 0 {
			t.Fatalf("move after reinstall = %+v", res)
		}
		if len(h.bin.Attempts()) != 0 {
			t.Fatalf("reinstalled app folder reached the bin: %v", h.bin.Attempts())
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatal("reinstalled folder must stay")
		}
		if _, err := h.mgr.ScanLeftovers(app.ID); err == nil || !strings.Contains(err.Error(), "installed again") {
			t.Fatalf("rescan after reinstall err = %v", err)
		}
	})

	t.Run("new key same InstallLocation", func(t *testing.T) {
		h := newHarness(t)
		dir := filepath.Join(h.sb.Root, "Programs", "Relocated App")
		_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
		app, key := h.addLeftoverApp("Relocated App", dir, "relocatedapp")
		h.finishGone(app, key)
		view, err := h.mgr.ScanLeftovers(app.ID)
		if err != nil || len(view.Items) != 1 {
			t.Fatalf("scan = %+v, %v", view, err)
		}
		other := testRootHKLM + `\Relocated App new key`
		h.reg.Set(other, "DisplayName", "Relocated App (new edition)")
		h.reg.Set(other, "UninstallString", `"C:\Other\un.exe"`)
		h.reg.Set(other, "InstallLocation", dir)
		res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
		if err != nil || len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "installed again") {
			t.Fatalf("move after same-location install = %+v, %v", res, err)
		}
		if len(h.bin.Attempts()) != 0 {
			t.Fatal("folder reached the bin despite reinstall")
		}
	})
}

func TestLeftoversNeverPublisherFolders(t *testing.T) {
	h := newHarness(t)
	sb := h.sb
	// Another installed app publishes as "PubFolder"; the removed app is
	// named exactly that. Its folders must never be offered.
	pubFolder := filepath.Join(sb.AppData, "PubFolder")
	_ = sb.WriteFile(filepath.Join(pubFolder, "a.txt"), []byte("a"), 0o644)
	installPub := filepath.Join(sb.Root, "Programs", "PubFolder")
	_ = sb.WriteFile(filepath.Join(installPub, "b.bin"), []byte("b"), 0o644)
	other := testRootHKLM + `\Some Other App`
	h.reg.Set(other, "DisplayName", "Some Other App")
	h.reg.Set(other, "UninstallString", `"C:\Other\un.exe"`)
	h.reg.Set(other, "Publisher", "PubFolder")
	app, key := h.addLeftoverApp("PubFolder", installPub, "pubfolder")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, it := range view.Items {
		if strings.EqualFold(filepath.Base(it.Path), "PubFolder") {
			t.Fatalf("folder matching another app's Publisher offered: %+v", it)
		}
	}

	// The removed app's own Publisher also blocks folders with that name.
	ownFolder := filepath.Join(sb.AppData, "OwnPublisher")
	_ = sb.WriteFile(filepath.Join(ownFolder, "c.txt"), []byte("c"), 0o644)
	exe2 := h.makeExe(filepath.Join("bin", "ownpub.exe"))
	key2 := testRootHKLM + `\ownpub`
	app2 := h.addEntry(key2, "OwnPublisher", "1.0", "OwnPublisher", filepath.Join(sb.Root, "Programs", "OwnPublisherPkg"), `"`+exe2+`" /x`, "")
	if _, err := h.mgr.StartUninstall(app2.ID); err != nil {
		t.Fatalf("start own publisher: %v", err)
	}
	h.reg.DeleteKey(key2)
	h.launch.LastProcess().Exit(0)
	h.waitStatus(uninstall.StatusGone)
	view2, err := h.mgr.ScanLeftovers(app2.ID)
	if err != nil {
		t.Fatalf("scan own publisher: %v", err)
	}
	for _, it := range view2.Items {
		if strings.EqualFold(filepath.Base(it.Path), "OwnPublisher") {
			t.Fatalf("folder matching the removed app's own Publisher offered: %+v", it)
		}
	}
}

func TestLeftoversResolvedPathRules(t *testing.T) {
	// Paths relative to a sandbox root; folder names are non-default
	// (redirected profile/data folders) so a name-only check would miss them.
	bad := []string{
		"MyRoaming/AppDataDir",
		"MyRoaming",
		"MyLocal/LocalDataDir",
		"MyLocal",
		"Users/me",
		"Users",
		"Users/Public",
	}
	for i, rel := range bad {
		t.Run("bad"+string(rune('A'+i)), func(t *testing.T) {
			h2 := newHarness(t, func(sb *testsandbox.Sandbox, cfg *uninstall.Config) {
				cfg.AppData = filepath.Join(sb.Root, "MyRoaming", "AppDataDir")
				cfg.LocalAppData = filepath.Join(sb.Root, "MyLocal", "LocalDataDir")
				cfg.UserProfile = filepath.Join(sb.Root, "Users", "me")
			})
			l2 := filepath.Join(h2.sb.Root, filepath.FromSlash(rel))
			_ = h2.sb.MkdirAll(l2, 0o755)
			a, k := h2.addLeftoverApp("App", l2, "resolved"+string(rune('a'+i)))
			h2.finishGone(a, k)
			v, err := h2.mgr.ScanLeftovers(a.ID)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			for _, it := range v.Items {
				if strings.EqualFold(it.Path, l2) {
					t.Fatalf("special path %q offered: %+v", l2, it)
				}
			}
		})
	}
}

func TestLeftoversGamesContainersNotOffered(t *testing.T) {
	h := newHarness(t)
	sb := h.sb
	// A folder named Games and a Steam library root (steamapps child).
	games := filepath.Join(sb.Root, "Programs", "Games")
	_ = sb.WriteFile(filepath.Join(games, "g.bin"), []byte("g"), 0o644)
	lib := filepath.Join(sb.Root, "Programs", "SteamLibrary")
	_ = sb.MkdirAll(filepath.Join(lib, "steamapps", "common", "Game"), 0o755)
	a1, k1 := h.addLeftoverApp("Games", games, "gamesapp")
	h.finishGone(a1, k1)
	v1, err := h.mgr.ScanLeftovers(a1.ID)
	if err != nil {
		t.Fatalf("scan games: %v", err)
	}
	for _, it := range v1.Items {
		if strings.EqualFold(it.Path, games) {
			t.Fatalf("Games container offered: %+v", it)
		}
	}
	a2, k2 := h.addLeftoverApp("SteamLibrary", lib, "steamlibapp")
	h.finishGone(a2, k2)
	v2, err := h.mgr.ScanLeftovers(a2.ID)
	if err != nil {
		t.Fatalf("scan library: %v", err)
	}
	for _, it := range v2.Items {
		if strings.EqualFold(it.Path, lib) {
			t.Fatalf("Steam library container offered: %+v", it)
		}
	}
}

func TestLeftoversDeepAggregateSnapshotChange(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, h *harness, dir string, rootMtime time.Time)
	}{
		{"deep new file", func(t *testing.T, h *harness, dir string, rootMtime time.Time) {
			_ = h.sb.WriteFile(filepath.Join(dir, "deep", "new.bin"), []byte("new"), 0o644)
			_ = os.Chtimes(dir, rootMtime, rootMtime)
		}},
		{"deep file modified newer", func(t *testing.T, h *harness, dir string, rootMtime time.Time) {
			f := filepath.Join(dir, "deep", "a.bin")
			_ = h.sb.WriteFile(f, []byte("XYZ"), 0o644)
			_ = os.Chtimes(f, time.Now().Add(4*time.Hour), time.Now().Add(4*time.Hour))
			_ = os.Chtimes(dir, rootMtime, rootMtime)
		}},
		{"deep file deleted", func(t *testing.T, h *harness, dir string, rootMtime time.Time) {
			_ = h.sb.Remove(filepath.Join(dir, "deep", "a.bin"))
			_ = os.Chtimes(dir, rootMtime, rootMtime)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			dir := filepath.Join(h.sb.Root, "Programs", "Agg App")
			_ = h.sb.WriteFile(filepath.Join(dir, "deep", "a.bin"), []byte("abc"), 0o644)
			app, key := h.addLeftoverApp("Agg App", dir, "aggapp")
			h.finishGone(app, key)
			view, err := h.mgr.ScanLeftovers(app.ID)
			if err != nil || len(view.Items) != 1 {
				t.Fatalf("scan = %+v, %v", view, err)
			}
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			rootMtime := info.ModTime()
			c.change(t, h, dir, rootMtime)
			// Prove the root directory mtime is unchanged: only the recursive
			// aggregate can detect this change.
			after, _ := os.Stat(dir)
			if after != nil && !after.ModTime().Equal(rootMtime) {
				t.Fatalf("test setup: root mtime changed")
			}
			res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			if len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "changed since the scan") {
				t.Fatalf("result = %+v, want Left changed", res)
			}
			if len(h.bin.Attempts()) != 0 {
				t.Fatal("deep-changed item reached the bin")
			}
		})
	}
}

func TestLeftoversUnconfirmedRecycleIsDistinctOutcome(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.sb.Root, "Programs", "Unconf App")
	_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
	app, key := h.addLeftoverApp("Unconf App", dir, "unconfapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	// The fake bin removes the item but returns UnconfirmedError (e.g. the
	// shell said done but the bin could not be confirmed).
	h.bin.UnconfirmPath(dir)
	res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if len(res.Moved) != 0 || len(res.Unconfirmed) != 1 || len(res.Failed) != 0 {
		t.Fatalf("result = %+v, want only unconfirmed", res)
	}
	if res.Unconfirmed[0].Reason != "Not confirmed: Windows reported it done but Burrow could not confirm it is in the Recycle Bin." {
		t.Fatalf("reason = %q", res.Unconfirmed[0].Reason)
	}
}
