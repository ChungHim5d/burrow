package uninstall_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"Burrow/internal/uninstall"
)

func TestLeftoversInstallFolderTaggedCheckFirst(t *testing.T) {
	h := newHarness(t)
	sb := h.sb
	install := filepath.Join(sb.Root, "Programs", "Plain App")
	_ = sb.WriteFile(filepath.Join(install, "app.exe"), []byte("MZ"), 0o755)
	_ = sb.WriteFile(filepath.Join(install, "lib", "data.dll"), []byte("dll"), 0o644)
	app, key := h.addLeftoverApp("Plain App", install, "plainapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("ScanLeftovers: %v", err)
	}
	byPath := itemByPath(view)
	inst, ok := byPath[strings.ToLower(install)]
	if !ok {
		t.Fatalf("plain install folder should be offered: %+v", view.Items)
	}
	if inst.Note != "Check first: may hold your own files" {
		t.Fatalf("install folder note = %q", inst.Note)
	}
	if len(view.Skipped) != 0 {
		t.Fatalf("unexpected skipped = %+v", view.Skipped)
	}
	// AppData leftovers keep their own note (no install-folder tag).
	for _, it := range view.Items {
		if it.Kind != "install-folder" && strings.Contains(it.Note, "Check first") {
			t.Fatalf("appdata folder must not get the install-folder tag: %+v", it)
		}
	}
}

func TestLeftoversPersonalContentNotOfferedWithReason(t *testing.T) {
	cases := []struct {
		name  string
		setup func(sb *testSandboxLike, install string)
	}{
		{"saves folder", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "saves", "slot1.sav"), []byte("x"), 0o644)
		}},
		{"savegames in child folder", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "Game", "savegames", "a.sav"), []byte("x"), 0o644)
		}},
		{"roms folder", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "roms", "game.nes"), []byte("x"), 0o644)
		}},
		{"projects folder", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "projects", "mine.txt"), []byte("x"), 0o644)
		}},
		{"documents folder", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "Documents", "letter.docx"), []byte("x"), 0o644)
		}},
		{"virtual disk vhdx", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "ext4.vhdx"), make([]byte, 16), 0o644)
		}},
		{"virtual disk vmdk in child", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "vm", "disk.vmdk"), []byte("x"), 0o644)
		}},
		{"goggame info", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "goggame-123.info"), []byte("x"), 0o644)
		}},
		{"galaxy db", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "galaxy-2.0.db"), []byte("x"), 0o644)
		}},
		{"libraryfolder vdf", func(sb *testSandboxLike, install string) {
			_ = sb.WriteFile(filepath.Join(install, "libraryfolder.vdf"), []byte("x"), 0o644)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			install := filepath.Join(h.sb.Root, "Programs", "Own App")
			if err := h.sb.WriteFile(filepath.Join(install, "app.exe"), []byte("MZ"), 0o755); err != nil {
				t.Fatal(err)
			}
			tc.setup(&testSandboxLike{sb: h.sb}, install)
			app, key := h.addLeftoverApp("Own App", install, "ownapp")
			h.finishGone(app, key)
			view, err := h.mgr.ScanLeftovers(app.ID)
			if err != nil {
				t.Fatalf("ScanLeftovers: %v", err)
			}
			if _, offered := itemByPath(view)[strings.ToLower(install)]; offered {
				t.Fatalf("folder with personal content was offered: %+v", view.Items)
			}
			found := false
			for _, sk := range view.Skipped {
				if strings.EqualFold(sk.Path, install) {
					found = true
					if sk.Reason == "" || !strings.Contains(sk.Reason, "own files") {
						t.Fatalf("skip reason = %q, want plain own-files reason", sk.Reason)
					}
				}
			}
			if !found {
				t.Fatalf("skipped list = %+v, want install folder with reason", view.Skipped)
			}
		})
	}
}

type testSandboxLike struct {
	sb interface {
		WriteFile(string, []byte, os.FileMode) error
	}
}

func (s *testSandboxLike) WriteFile(p string, data []byte, perm os.FileMode) error {
	return s.sb.WriteFile(p, data, perm)
}

func (s *testSandboxLike) MkdirAll(p string, perm os.FileMode) error {
	return os.MkdirAll(p, perm)
}

func TestLeftoversInstallFolderLinkStillOfferedWithLinkNote(t *testing.T) {
	h := newHarness(t)
	install := filepath.Join(h.sb.Root, "Programs", "Linked App")
	target := filepath.Join(h.sb.Root, "Elsewhere")
	if err := h.sb.WriteFile(filepath.Join(install, "app.exe"), []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.sb.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(install, "linked")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
	app, key := h.addLeftoverApp("Linked App", install, "linkedapp")
	h.finishGone(app, key)
	view, err := h.mgr.ScanLeftovers(app.ID)
	if err != nil {
		t.Fatalf("ScanLeftovers: %v", err)
	}
	it, offered := itemByPath(view)[strings.ToLower(install)]
	if !offered {
		t.Fatalf("install folder with a link should be offered with a warning note: %+v skipped=%+v", view.Items, view.Skipped)
	}
	if !it.HasLinks || !strings.Contains(it.Note, "Check first") || !strings.Contains(it.Note, "link") {
		t.Fatalf("link install folder = %+v", it)
	}
}

var _ = uninstall.LeftoverItem{}
