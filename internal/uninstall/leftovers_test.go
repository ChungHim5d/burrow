package uninstall_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"Burrow/internal/uninstall"
)

func mkJunctionT(t *testing.T, link, target string) {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
}

func mkSymlinkT(t *testing.T, link, target string, dir bool) bool {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Logf("symlink not permitted here: %v", err)
		return false
	}
	return true
}

// finishGone starts the app's uninstaller, removes its registry entry and
// exits 0, leaving the run in status gone.
func (h *harness) finishGone(app uninstall.ListedApp, key string) {
	h.t.Helper()
	if _, err := h.mgr.StartUninstall(app.ID); err != nil {
		h.t.Fatalf("StartUninstall: %v", err)
	}
	h.reg.DeleteKey(key)
	h.launch.LastProcess().Exit(0)
	h.waitStatus(uninstall.StatusGone)
}

// addLeftoverApp registers an app whose exe lives in a separate sandbox
// folder, so installLoc can be any candidate folder.
func (h *harness) addLeftoverApp(name, installLoc, exeName string) (uninstall.ListedApp, string) {
	h.t.Helper()
	exe := h.makeExe(filepath.Join("bin", exeName+".exe"))
	key := testRootHKLM + `\` + exeName
	app := h.addEntry(key, name, "1.0", "Publisher", installLoc, `"`+exe+`" /x`, "")
	return app, key
}

func idsOf(items []uninstall.LeftoverItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func itemByPath(view uninstall.LeftoversView) map[string]uninstall.LeftoverItem {
	m := map[string]uninstall.LeftoverItem{}
	for _, it := range view.Items {
		m[strings.ToLower(it.Path)] = it
	}
	return m
}

func TestLeftoversExactNameAndExclusions(t *testing.T) {
	h := newHarness(t)
	sb := h.sb
	install := filepath.Join(sb.Root, "Programs", "Test App")
	_ = sb.WriteFile(filepath.Join(install, "main.bin"), make([]byte, 10), 0o644)
	_ = sb.WriteFile(filepath.Join(install, "sub", "extra.bin"), make([]byte, 5), 0o644)
	appDataFolder := filepath.Join(sb.AppData, "Test App")
	localFolder := filepath.Join(sb.LocalAppData, "test app")
	_ = sb.WriteFile(filepath.Join(appDataFolder, "a.txt"), make([]byte, 7), 0o644)
	_ = sb.WriteFile(filepath.Join(localFolder, "b.txt"), make([]byte, 3), 0o644)
	// Never offered:
	_ = sb.WriteFile(filepath.Join(sb.AppData, "Test App 2", "c.txt"), []byte("x"), 0o644)
	_ = sb.WriteFile(filepath.Join(sb.AppData, "Other", "Test App", "d.txt"), []byte("x"), 0o644)
	_ = sb.WriteFile(filepath.Join(sb.AppData, "TestApp", "e.txt"), []byte("x"), 0o644)
	_ = sb.WriteFile(filepath.Join(sb.Home, "Documents", "Test App", "f.txt"), []byte("x"), 0o644)

	app, key := h.addLeftoverApp("Test App", install, "testapp")
	h.finishGone(app, key)

	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("ScanLeftovers: %v", err)
	}
	if len(view.Items) != 3 {
		t.Fatalf("items = %+v, want 3", view.Items)
	}
	byPath := itemByPath(view)
	for _, kind := range []string{"install-folder", "appdata-folder"} {
		found := false
		for _, it := range view.Items {
			if it.Kind == kind {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing kind %s in %+v", kind, view.Items)
		}
	}
	for _, it := range view.Items {
		if it.Selected {
			t.Fatalf("item must not be ticked by default: %+v", it)
		}
		if it.Source != "Burrow found" {
			t.Fatalf("source wording = %q", it.Source)
		}
		if it.SizeBytes == nil || it.ItemCount == nil {
			t.Fatalf("size/count should be known: %+v", it)
		}
	}
	inst := byPath[strings.ToLower(install)]
	// Items counts every entry in the tree: main.bin, sub, sub\extra.bin.
	if *inst.SizeBytes != 15 || *inst.ItemCount != 3 {
		t.Fatalf("install candidate size=%d count=%d, want 15/3", *inst.SizeBytes, *inst.ItemCount)
	}
	ad := byPath[strings.ToLower(appDataFolder)]
	if *ad.SizeBytes != 7 || *ad.ItemCount != 1 {
		t.Fatalf("appdata candidate = %+v", ad)
	}
	lf := byPath[strings.ToLower(localFolder)]
	if *lf.SizeBytes != 3 || *lf.ItemCount != 1 {
		t.Fatalf("localappdata candidate = %+v", lf)
	}
	if _, ok := byPath[strings.ToLower(filepath.Join(sb.Home, "Documents", "Test App"))]; ok {
		t.Fatal("Documents must never be offered")
	}

	res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, idsOf(view.Items))
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	if len(res.Moved) != 3 || len(res.Left) != 0 || len(res.Failed) != 0 {
		t.Fatalf("result = %+v", res)
	}
	for _, p := range []string{install, appDataFolder, localFolder} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s still exists after move (err %v)", p, err)
		}
	}
}

func TestLeftoversUnicodeTrailingDotSpaceAndLongPath(t *testing.T) {
	h := newHarness(t)
	sb := h.sb
	name := "音乐 应用 β"
	install := filepath.Join(sb.Root, "Programs", name)
	_ = sb.WriteFile(filepath.Join(install, "数据.bin"), []byte("12345"), 0o644)
	unicodeAppData := filepath.Join(sb.AppData, name)
	_ = sb.WriteFile(filepath.Join(unicodeAppData, "x.txt"), []byte("12"), 0o644)

	app, key := h.addLeftoverApp(name, install, "unicodeapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan unicode: %v", err)
	}
	byPath := itemByPath(view)
	if _, ok := byPath[strings.ToLower(install)]; !ok {
		t.Fatalf("unicode install folder missing: %+v", view.Items)
	}
	if _, ok := byPath[strings.ToLower(unicodeAppData)]; !ok {
		t.Fatalf("unicode appdata folder missing: %+v", view.Items)
	}

	// Long path (>260 chars) inside the unicode install folder.
	deep := install
	for len(deep) < 280 {
		deep = filepath.Join(deep, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Logf("long path create failed: %v", err)
	} else if err := os.WriteFile(filepath.Join(deep, "long.bin"), make([]byte, 9), 0o644); err != nil {
		t.Logf("long file write failed: %v", err)
	} else {
		v2, err := h.mgr.ScanLeftovers(app.ID)
		if err != nil {
			t.Fatalf("rescan: %v", err)
		}
		it := itemByPath(v2)[strings.ToLower(install)]
		if it.SizeBytes != nil && *it.SizeBytes != 14 {
			t.Fatalf("long path size = %d, want 14 (5+9)", *it.SizeBytes)
		}
		if it.SizeBytes == nil && it.Note == "" {
			t.Fatalf("unknown size must carry a note: %+v", it)
		}
		res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{it.ID})
		if err != nil {
			t.Fatalf("move long: %v", err)
		}
		if len(res.Moved) != 1 {
			t.Fatalf("long path move = %+v", res)
		}
	}

	// Trailing dot / space folders: created with the extended prefix so
	// Windows keeps the trailing character. Never offered for "Test App".
	h2 := newHarness(t)
	_ = os.MkdirAll(`\\?\`+filepath.Join(h2.sb.AppData, "Test App."), 0o755)
	_ = os.MkdirAll(`\\?\`+filepath.Join(h2.sb.AppData, "Test App "), 0o755)
	_ = h2.sb.WriteFile(filepath.Join(h2.sb.AppData, "Test App", "ok.bin"), []byte("12"), 0o644)
	trailInstall := filepath.Join(h2.sb.Root, "Programs", "Test App")
	_ = h2.sb.WriteFile(filepath.Join(trailInstall, "t.bin"), []byte("t"), 0o644)
	tapp, tkey := h2.addLeftoverApp("Test App", trailInstall, "trailapp")
	h2.finishGone(tapp, tkey)
	tview, err := h2.mgr.ScanLeftovers(tapp.ID)
	if err != nil {
		t.Fatalf("scan trailing: %v", err)
	}
	foundExact := false
	for _, it := range tview.Items {
		base := filepath.Base(it.Path)
		if base == "Test App." || base == "Test App " {
			t.Fatalf("trailing dot/space folder offered: %+v", it)
		}
		if base == "Test App" && it.Kind == "appdata-folder" {
			foundExact = true
		}
	}
	if !foundExact {
		t.Fatalf("exact Test App folder missing: %+v", tview.Items)
	}
}

func TestLeftoversBadInstallLocationsNeverOffered(t *testing.T) {
	cases := []struct {
		name string
		loc  func(h *harness) string
	}{
		{"documents", func(h *harness) string { return filepath.Join(h.sb.Home, "Documents", "App") }},
		{"programdata", func(h *harness) string { return filepath.Join(h.sb.Root, "ProgramData", "App") }},
		{"windows", func(h *harness) string { return filepath.Join(h.sb.Root, "Windows", "App") }},
		{"profile root", func(h *harness) string { return h.sb.Home }},
		{"program files root", func(h *harness) string { return filepath.Join(h.sb.Root, "Program Files") }},
		{"drive root", func(h *harness) string { return filepath.VolumeName(h.sb.Root) + `\` }},
		{"ads colon", func(h *harness) string { return filepath.Join(h.sb.Root, "Programs", "App:stream") }},
		{"burrow own folder", func(h *harness) string { return filepath.Join(h.sb.AppData, "Burrow", "Inner") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			loc := c.loc(h)
			if c.name != "drive root" {
				_ = h.sb.MkdirAll(loc, 0o755)
			}
			app, key := h.addLeftoverApp("App", loc, "bad"+strings.ReplaceAll(c.name, " ", ""))
			if _, err := h.mgr.StartUninstall(app.ID); err != nil {
				// Refusing to start an uninstall whose folder is Burrow's own is fine.
				if strings.Contains(err.Error(), "itself") {
					return
				}
				t.Fatalf("StartUninstall: %v", err)
			}
			h.reg.DeleteKey(key)
			h.launch.LastProcess().Exit(0)
			h.waitStatus(uninstall.StatusGone)
			view, err := h.mgr.ScanLeftovers(app.ID)
			if err != nil {
				t.Fatalf("scan: %v", err)
			}
			for _, it := range view.Items {
				if strings.EqualFold(it.Path, loc) {
					t.Fatalf("bad install location offered: %+v", it)
				}
			}
		})
	}
}

func TestLeftoversJunctionAndSymlinkRootsAndInside(t *testing.T) {
	// Junction as the registered install folder: not offered.
	h := newHarness(t)
	target := filepath.Join(h.sb.Root, "target-install")
	_ = h.sb.WriteFile(filepath.Join(target, "x.bin"), []byte("123"), 0o644)
	link := filepath.Join(h.sb.Root, "Programs", "LinkApp")
	_ = h.sb.MkdirAll(filepath.Dir(link), 0o755)
	mkJunctionT(t, link, target)
	app, key := h.addLeftoverApp("LinkApp", link, "linkapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, it := range view.Items {
		if strings.EqualFold(it.Path, link) || strings.EqualFold(it.Path, target) {
			t.Fatalf("junction install folder offered: %+v", it)
		}
	}

	// Junction as the exact-name AppData folder: not offered.
	h2 := newHarness(t)
	target2 := filepath.Join(h2.sb.Root, "target-appdata")
	_ = h2.sb.WriteFile(filepath.Join(target2, "y.bin"), []byte("12"), 0o644)
	link2 := filepath.Join(h2.sb.AppData, "LinkApp")
	mkJunctionT(t, link2, target2)
	app2, key2 := h2.addLeftoverApp("LinkApp", filepath.Join(h2.sb.Root, "Programs", "missing"), "linkapp2")
	h2.finishGone(app2, key2)
	view2, err := h2.mgr.ScanLeftovers(app2.ID)
	if err != nil {
		t.Fatalf("scan2: %v", err)
	}
	for _, it := range view2.Items {
		if strings.EqualFold(it.Path, link2) {
			t.Fatalf("junction appdata folder offered: %+v", it)
		}
	}

	// Junction inside the install folder: offered with a link note, move leaves it.
	h3 := newHarness(t)
	install := filepath.Join(h3.sb.Root, "Programs", "InnerLink")
	_ = h3.sb.WriteFile(filepath.Join(install, "a.bin"), []byte("1"), 0o644)
	outside := filepath.Join(h3.sb.Root, "outside-target")
	_ = h3.sb.WriteFile(filepath.Join(outside, "keep.bin"), []byte("keep"), 0o644)
	mkJunctionT(t, filepath.Join(install, "ju"), outside)
	app3, key3 := h3.addLeftoverApp("InnerLink", install, "innerlink")
	h3.finishGone(app3, key3)
	view3, err := h3.mgr.ScanLeftovers(app3.ID)
	if err != nil {
		t.Fatalf("scan3: %v", err)
	}
	if len(view3.Items) != 1 {
		t.Fatalf("items = %+v", view3.Items)
	}
	it := view3.Items[0]
	if !it.HasLinks || it.SizeBytes != nil || it.ItemCount != nil || !strings.Contains(it.Note, "link") {
		t.Fatalf("inner-link candidate = %+v", it)
	}
	res, err := h3.mgr.MoveLeftoversToRecycleBin(app3.ID, []string{it.ID})
	if err != nil {
		t.Fatalf("move3: %v", err)
	}
	if len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "link") || len(res.Moved) != 0 {
		t.Fatalf("inner-link move = %+v", res)
	}
	if len(h3.bin.Attempts()) != 0 {
		t.Fatalf("inner-link reached the Recycle Bin: %v", h3.bin.Attempts())
	}
	if _, err := os.Stat(filepath.Join(outside, "keep.bin")); err != nil {
		t.Fatalf("outside target touched: %v", err)
	}
	if _, err := os.Lstat(install); err != nil {
		t.Fatalf("folder with link moved: %v", err)
	}

	// Symbolic link as root and inside (only where Windows allows creating one).
	t.Run("symlink", func(t *testing.T) {
		hs := newHarness(t)
		tgt := filepath.Join(hs.sb.Root, "sym-target")
		_ = hs.sb.WriteFile(filepath.Join(tgt, "z.bin"), []byte("1"), 0o644)
		ro := filepath.Join(hs.sb.Root, "Programs", "SymApp")
		_ = hs.sb.MkdirAll(filepath.Dir(ro), 0o755)
		if !mkSymlinkT(t, ro, tgt, true) {
			t.Skip("symlink privilege not available")
		}
		a, k := hs.addLeftoverApp("SymApp", ro, "symapp")
		hs.finishGone(a, k)
		v, err := hs.mgr.ScanLeftovers(a.ID)
		if err != nil {
			t.Fatalf("scan sym: %v", err)
		}
		for _, it := range v.Items {
			if strings.EqualFold(it.Path, ro) {
				t.Fatalf("symlink root offered: %+v", it)
			}
		}
		// Symlink inside a real folder.
		inst := filepath.Join(hs.sb.Root, "Programs", "RealWithSym")
		_ = hs.sb.WriteFile(filepath.Join(inst, "f.bin"), []byte("1"), 0o644)
		mkSymlinkT(t, filepath.Join(inst, "sl"), tgt, true)
		a2, k2 := hs.addLeftoverApp("RealWithSym", inst, "realwithsym")
		hs.finishGone(a2, k2)
		v2, err := hs.mgr.ScanLeftovers(a2.ID)
		if err != nil {
			t.Fatalf("scan inner sym: %v", err)
		}
		if len(v2.Items) != 1 || !v2.Items[0].HasLinks {
			t.Fatalf("inner symlink candidate = %+v", v2.Items)
		}
		r, err := hs.mgr.MoveLeftoversToRecycleBin(a2.ID, []string{v2.Items[0].ID})
		if err != nil || len(r.Left) != 1 || len(hs.bin.Attempts()) != 0 {
			t.Fatalf("inner symlink move = %+v, %v, attempts %v", r, err, hs.bin.Attempts())
		}
	})
}

func TestLeftoversOtherAppOwnershipSharedNameAndFailClosed(t *testing.T) {
	h := newHarness(t)
	install := filepath.Join(h.sb.Root, "Programs", "SharedOwner")
	_ = h.sb.WriteFile(filepath.Join(install, "a.bin"), []byte("abc"), 0o644)
	_ = h.sb.WriteFile(filepath.Join(h.sb.AppData, "SharedOwner", "d.bin"), []byte("de"), 0o644)
	app, key := h.addLeftoverApp("SharedOwner", install, "sharedowner")
	h.finishGone(app, key)

	// Another installed app registers a folder inside the install folder:
	// skip it (overlap), without being an exact same-location reinstall.
	other := testRootHKLM + `\Other App`
	h.reg.Set(other, "DisplayName", "Other App")
	h.reg.Set(other, "UninstallString", `"C:\Other\un.exe"`)
	h.reg.Set(other, "InstallLocation", filepath.Join(install, "child"))
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	for _, it := range view.Items {
		if strings.EqualFold(it.Path, install) {
			t.Fatalf("folder owned by another app offered: %+v", it)
		}
	}
	if len(view.Items) != 1 || !strings.Contains(view.Items[0].Path, "SharedOwner") {
		t.Fatalf("items = %+v, want only the AppData folder", view.Items)
	}

	// Another live app with the same display name shares the exact-name folder.
	h.reg.DeleteKey(other)
	same := testRootHKLM + `\SharedOwner second`
	h.reg.Set(same, "DisplayName", "SharedOwner")
	h.reg.Set(same, "UninstallString", `"C:\Other\un.exe"`)
	h.reg.Set(same, "InstallLocation", filepath.Join(h.sb.Root, "Programs", "Elsewhere"))
	// Another live app with the same display name counts as the app being
	// installed again: Burrow refuses to offer any leftovers at all.
	view, err = h.mgr.ScanLeftovers(app.ID)
	if err == nil || len(view.Items) != 0 || !strings.Contains(err.Error(), "installed again") {
		t.Fatalf("scan shared = %+v, %v, want installed-again refusal", view, err)
	}

	// Unreadable registry inventory: fail closed, offer nothing.
	h.reg.FailSubKeys = true
	view, err = h.mgr.ScanLeftovers(app.ID)
	if err == nil || len(view.Items) != 0 {
		t.Fatalf("fail-closed scan = %+v, %v", view, err)
	}
	h.reg.FailSubKeys = false
}

func TestLeftoversMoveFailuresPoisonIdempotentAndStale(t *testing.T) {
	h := newHarness(t)
	sb := h.sb
	install := filepath.Join(sb.Root, "Programs", "Move App")
	appData := filepath.Join(sb.AppData, "Move App")
	local := filepath.Join(sb.LocalAppData, "Move App")
	_ = sb.WriteFile(filepath.Join(install, "a.bin"), []byte("1234"), 0o644)
	_ = sb.WriteFile(filepath.Join(appData, "b.bin"), []byte("12"), 0o644)
	_ = sb.WriteFile(filepath.Join(local, "c.bin"), []byte("1"), 0o644)
	app, key := h.addLeftoverApp("Move App", install, "moveapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	byPath := itemByPath(view)
	instID := byPath[strings.ToLower(install)].ID
	adID := byPath[strings.ToLower(appData)].ID
	lfID := byPath[strings.ToLower(local)].ID

	h.bin.FailPath(appData, syscall.Errno(32)) // sharing violation -> in use
	h.bin.PoisonPath(local)                    // claims success but does not move
	res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{instID, adID, lfID})
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if len(res.Moved) != 1 || res.Moved[0].ID != instID {
		t.Fatalf("moved = %+v", res.Moved)
	}
	if len(res.Failed) != 1 || len(res.Unconfirmed) != 1 {
		t.Fatalf("failed = %+v unconfirmed = %+v, want 1 each", res.Failed, res.Unconfirmed)
	}
	failedByID := map[string]string{}
	for _, f := range res.Failed {
		failedByID[f.ID] = f.Reason
	}
	unconfByID := map[string]string{}
	for _, f := range res.Unconfirmed {
		unconfByID[f.ID] = f.Reason
	}
	if failedByID[adID] != "Not moved: It is in use by another program." {
		t.Fatalf("in-use reason = %q", failedByID[adID])
	}
	if unconfByID[lfID] != "Not confirmed: Windows reported it done but Burrow could not confirm it is in the Recycle Bin." {
		t.Fatalf("unconfirmed reason = %q", unconfByID[lfID])
	}
	if _, err := os.Lstat(install); !os.IsNotExist(err) {
		t.Fatal("moved folder still exists")
	}
	if _, err := os.Lstat(appData); err != nil {
		t.Fatal("failed (in use) folder was removed")
	}
	if _, err := os.Lstat(local); err != nil {
		t.Fatal("failed (not taken) folder was removed")
	}
	if len(h.bin.Attempts()) != 3 {
		t.Fatalf("attempts = %v", h.bin.Attempts())
	}
	if _, err := os.Lstat(filepath.Join(sb.Root, "recycle", "Move App")); err != nil {
		t.Fatalf("moved folder not in fake recycle: %v", err)
	}
	if res.Moved[0].SizeBytes == nil || *res.Moved[0].SizeBytes != 4 {
		t.Fatalf("moved size = %v, want 4 (measured at scan)", res.Moved[0].SizeBytes)
	}

	// Unknown/stale id refuses the whole call and moves nothing.
	h.bin.FailPath(appData, nil)
	before := len(h.bin.Attempts())
	if _, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{adID, "left-99999"}); err == nil {
		t.Fatal("stale id must be refused")
	}
	if len(h.bin.Attempts()) != before {
		t.Fatal("stale id call moved something")
	}
	if _, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{`C:\Windows\System32\cmd.exe`}); err == nil {
		t.Fatal("path text must be refused as a stale id")
	}

	// Double click after success: already-moved id returns as moved, no second move.
	res, err = h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{instID})
	if err != nil || len(res.Moved) != 1 || len(h.bin.Attempts()) != before {
		t.Fatalf("idempotent move = %+v, %v, attempts %v", res, err, h.bin.Attempts())
	}
	// Retrying the failed item now works (it is still in this scan).
	res, err = h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{adID})
	if err != nil || len(res.Moved) != 1 || len(h.bin.Attempts()) != before+1 {
		t.Fatalf("retry = %+v, %v", res, err)
	}
}

func TestLeftoversSnapshotChangesBeforeMove(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, h *harness, dir string)
		want   string
	}{
		{"modified root", func(t *testing.T, h *harness, dir string) {
			later := time.Now().Add(3 * time.Hour)
			if err := os.Chtimes(dir, later, later); err != nil {
				t.Fatal(err)
			}
		}, "changed"},
		{"deleted", func(t *testing.T, h *harness, dir string) {
			if err := h.sb.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		}, "no longer there"},
		{"replaced by file", func(t *testing.T, h *harness, dir string) {
			if err := h.sb.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if err := h.sb.WriteFile(dir, []byte("now a file"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "changed"},
		{"replaced by junction", func(t *testing.T, h *harness, dir string) {
			if err := h.sb.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(h.sb.Root, "replacement-target")
			_ = h.sb.MkdirAll(target, 0o755)
			mkJunctionT(t, dir, target)
		}, "link"},
		{"inner junction added", func(t *testing.T, h *harness, dir string) {
			target := filepath.Join(h.sb.Root, "late-target")
			_ = h.sb.MkdirAll(target, 0o755)
			mkJunctionT(t, filepath.Join(dir, "late-link"), target)
		}, "link"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			dir := filepath.Join(h.sb.Root, "Programs", "Snap App")
			_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
			app, key := h.addLeftoverApp("Snap App", dir, "snapapp")
			h.finishGone(app, key)
			view, err := h.mgr.ScanLeftovers(app.ID)
			if err != nil || len(view.Items) != 1 {
				t.Fatalf("scan = %+v, %v", view, err)
			}
			c.change(t, h, dir)
			res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
			if err != nil {
				t.Fatalf("move: %v", err)
			}
			if len(res.Left) != 1 || len(res.Moved) != 0 {
				t.Fatalf("result = %+v, want left alone", res)
			}
			if !strings.Contains(strings.ToLower(res.Left[0].Reason), c.want) {
				t.Fatalf("reason = %q, want contains %q", res.Left[0].Reason, c.want)
			}
			if len(h.bin.Attempts()) != 0 {
				t.Fatalf("changed item reached the bin: %v", h.bin.Attempts())
			}
		})
	}

	// Ownership changed between scan and move.
	t.Run("ownership added after scan", func(t *testing.T) {
		h := newHarness(t)
		dir := filepath.Join(h.sb.Root, "Programs", "Owner App")
		_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
		app, key := h.addLeftoverApp("Owner App", dir, "ownerapp")
		h.finishGone(app, key)
		view, err := h.mgr.ScanLeftovers(app.ID)
		if err != nil || len(view.Items) != 1 {
			t.Fatalf("scan = %+v, %v", view, err)
		}
		other := testRootHKLM + `\New Owner`
		h.reg.Set(other, "DisplayName", "New Owner")
		h.reg.Set(other, "UninstallString", `"C:\Other\un.exe"`)
		h.reg.Set(other, "InstallLocation", filepath.Join(dir, "child"))
		res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
		if err != nil || len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "Another installed app") {
			t.Fatalf("ownership move = %+v, %v", res, err)
		}
		if len(h.bin.Attempts()) != 0 {
			t.Fatal("newly owned folder reached the bin")
		}
	})

	// Shared display name added between scan and move.
	t.Run("shared name added after scan", func(t *testing.T) {
		h := newHarness(t)
		dir := filepath.Join(h.sb.Root, "Programs", "Name App")
		_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
		_ = h.sb.WriteFile(filepath.Join(h.sb.AppData, "Name App", "d.bin"), []byte("d"), 0o644)
		app, key := h.addLeftoverApp("Name App", dir, "nameapp")
		h.finishGone(app, key)
		view, err := h.mgr.ScanLeftovers(app.ID)
		if err != nil || len(view.Items) != 2 {
			t.Fatalf("scan = %+v, %v", view, err)
		}
		var adID string
		for _, it := range view.Items {
			if it.Kind == "appdata-folder" {
				adID = it.ID
			}
		}
		other := testRootHKLM + `\Name App other`
		h.reg.Set(other, "DisplayName", "Name App")
		h.reg.Set(other, "UninstallString", `"C:\Other\un.exe"`)
		res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{adID})
		if err != nil || len(res.Left) != 1 || !strings.Contains(res.Left[0].Reason, "installed again") {
			t.Fatalf("shared-name (reinstalled) move = %+v, %v", res, err)
		}
	})
}

func TestLeftoversConcurrentDoubleClickIsSingleFlight(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.sb.Root, "Programs", "Click App")
	_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
	app, key := h.addLeftoverApp("Click App", dir, "clickapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil || len(view.Items) != 1 {
		t.Fatalf("scan = %+v, %v", view, err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h.bin.BeforeMove = func(string) {
		once.Do(func() { close(entered) })
		<-release
	}
	done := make(chan error, 1)
	go func() {
		res, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID})
		if err == nil && len(res.Moved) != 1 {
			err = os.ErrInvalid
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("move never reached the fake bin")
	}
	if _, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view.Items[0].ID}); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("concurrent move err = %v, want already moving", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first move: %v", err)
	}
	if len(h.bin.Attempts()) != 1 {
		t.Fatalf("attempts = %v", h.bin.Attempts())
	}
}

func TestLeftoversStaleIdsAcrossScansAndAppSwitch(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.sb.Root, "Programs", "Stale App")
	_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
	app, key := h.addLeftoverApp("Stale App", dir, "staleapp")
	h.finishGone(app, key)
	view1, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil || len(view1.Items) != 1 {
		t.Fatalf("scan1 = %+v, %v", view1, err)
	}
	oldID := view1.Items[0].ID
	view2, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil || len(view2.Items) != 1 {
		t.Fatalf("scan2 = %+v, %v", view2, err)
	}
	if view2.Items[0].ID == oldID {
		t.Fatal("a new scan must issue new ids")
	}
	if _, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{oldID}); err == nil {
		t.Fatal("old scan id must be refused")
	}
	// Starting another uninstall clears the previous scan.
	dir2 := filepath.Join(h.sb.Root, "Programs", "Next App")
	_ = h.sb.WriteFile(filepath.Join(dir2, "f.bin"), []byte("data"), 0o644)
	app2, _ := h.addLeftoverApp("Next App", dir2, "nextapp")
	if _, err := h.mgr.StartUninstall(app2.ID); err != nil {
		t.Fatalf("start next: %v", err)
	}
	if _, err := h.mgr.MoveLeftoversToRecycleBin(app.ID, []string{view2.Items[0].ID}); err == nil {
		t.Fatal("old app leftovers must be refused after starting another uninstall")
	}
	if _, err := h.mgr.ScanLeftovers(app.ID); err == nil {
		t.Fatal("ScanLeftovers for the old app must be refused")
	}
}

func TestLeftoversWith200RegisteredEntries(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.sb.Root, "Programs", "Many App")
	_ = h.sb.WriteFile(filepath.Join(dir, "f.bin"), []byte("data"), 0o644)
	for i := 0; i < 200; i++ {
		key := fmt.Sprintf("%s\\Other %d", testRootHKLM, i)
		h.reg.Set(key, "DisplayName", "Other App")
		h.reg.Set(key, "UninstallString", `"C:\Other\un.exe"`)
		h.reg.Set(key, "InstallLocation", filepath.Join(h.sb.Root, "Others", fmt.Sprintf("o%d", i)))
	}
	app, key := h.addLeftoverApp("Many App", dir, "manyapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if len(view.Items) != 1 || !strings.EqualFold(view.Items[0].Path, dir) {
		t.Fatalf("items = %+v", view.Items)
	}
}
