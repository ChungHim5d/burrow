package appview

import (
	"errors"
	"os"
	"testing"
	"time"
)

type fakeInfo struct {
	name string
	dir  bool
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() os.FileMode  { return 0 }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.dir }
func (f fakeInfo) Sys() any           { return nil }

func TestConvertAppsTestdata(t *testing.T) {
	entries := mustApps(t, "uninstall-list.json")
	p := ConvertApps(entries)
	if len(p.Apps) != len(entries) {
		t.Fatalf("apps = %d, want %d", len(p.Apps), len(entries))
	}
	hasFolderCount := 0
	unknownSize := 0
	for _, a := range p.Apps {
		if a.ID == "" || a.Name == "" {
			t.Errorf("missing id/name: %+v", a)
		}
		if a.SizeBytes == nil {
			unknownSize++
		}
		if a.HasFolder {
			hasFolderCount++
			if a.Path == nil {
				t.Errorf("HasFolder without path: %+v", a)
			}
		} else if a.Path != nil {
			t.Errorf("HasFolder false but path set: %+v", a)
		}
		if a.Path != nil && !a.HasFolder {
			t.Errorf("path set but HasFolder false: %+v", a)
		}
	}
	if hasFolderCount != len(p.Apps) {
		t.Errorf("testdata apps all have folders, got %d/%d", hasFolderCount, len(p.Apps))
	}
	if unknownSize != 1 {
		t.Errorf("unknown size apps = %d, want 1 (size_bytes null)", unknownSize)
	}
	// Null publisher/version stay unknown (nil), never empty strings.
	second := p.Apps[1]
	if second.Publisher != nil || second.Version != nil {
		t.Errorf("null publisher/version should be nil: %+v", second)
	}
	// size text without size_bytes is Unknown, not parsed into a guess.
	var sample AppView
	for _, a := range p.Apps {
		if a.SizeBytes == nil {
			sample = a
		}
	}
	if sample.Name == "" {
		t.Error("expected an app with unknown size")
	}
}

func TestConvertAppsNulls(t *testing.T) {
	entries := mustApps(t, "uninstall-null.json")
	p := ConvertApps(entries)
	if len(p.Apps) != 2 {
		t.Fatalf("apps = %d, want 2", len(p.Apps))
	}
	first := p.Apps[0]
	if first.HasFolder || first.Path != nil || first.Publisher != nil || first.Version != nil || first.SizeBytes != nil {
		t.Errorf("first app should be all Unknown / no folder: %+v", first)
	}
	second := p.Apps[1]
	if !second.HasFolder || second.Path == nil || second.SizeBytes == nil || *second.SizeBytes != 512000 {
		t.Errorf("second app = %+v", second)
	}
}

func TestFindAppAndOpenAppFolderByID(t *testing.T) {
	entries := mustApps(t, "uninstall-list.json")
	p := ConvertApps(entries)
	withFolder := p.Apps[0]
	noFolder := p.Apps[1]
	noFolder.HasFolder = false
	noFolder.Path = nil
	apps := []AppView{withFolder, noFolder}

	got, ok := FindApp(apps, withFolder.ID)
	if !ok || got.ID != withFolder.ID {
		t.Fatalf("FindApp(%q) = %+v, %v", withFolder.ID, got, ok)
	}
	if _, ok := FindApp(apps, "missing"); ok {
		t.Fatal("FindApp found unknown id")
	}
	if _, ok := FindApp(apps, ""); ok {
		t.Fatal("FindApp accepted empty id")
	}

	var opened []string
	statOK := func(p string) (os.FileInfo, error) { return fakeInfo{name: p, dir: true}, nil }
	open := func(p string) error { opened = append(opened, p); return nil }

	// The id is resolved to the path stored in the last scanned list.
	if err := OpenAppFolder(apps, withFolder.ID, statOK, open); err != nil {
		t.Fatalf("OpenAppFolder: %v", err)
	}
	if len(opened) != 1 || opened[0] != *withFolder.Path {
		t.Fatalf("opened = %v, want [%s]", opened, *withFolder.Path)
	}

	// Unknown id: not opened.
	if err := OpenAppFolder(apps, "nope", statOK, open); !errors.Is(err, ErrAppNotFound) {
		t.Fatalf("unknown id err = %v, want ErrAppNotFound", err)
	}
	// No folder: not opened, stat not called.
	statCalled := false
	if err := OpenAppFolder(apps, noFolder.ID, func(string) (os.FileInfo, error) {
		statCalled = true
		return fakeInfo{dir: true}, nil
	}, open); !errors.Is(err, ErrNoFolder) {
		t.Fatalf("no folder err = %v, want ErrNoFolder", err)
	}
	if statCalled {
		t.Error("stat should not be called when the app has no folder")
	}
	// Folder gone: not opened.
	goneStat := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	if err := OpenAppFolder(apps, withFolder.ID, goneStat, open); !errors.Is(err, ErrFolderGone) {
		t.Fatalf("gone err = %v, want ErrFolderGone", err)
	}
	// Path is a file, not a folder: not opened.
	fileStat := func(string) (os.FileInfo, error) { return fakeInfo{dir: false}, nil }
	if err := OpenAppFolder(apps, withFolder.ID, fileStat, open); !errors.Is(err, ErrNotAFolder) {
		t.Fatalf("file err = %v, want ErrNotAFolder", err)
	}
	if len(opened) != 1 {
		t.Fatalf("open must only be called for the valid folder, opened = %v", opened)
	}
	// Opener failure is reported.
	badOpen := func(string) error { return errors.New("boom") }
	if err := OpenAppFolder(apps, withFolder.ID, statOK, badOpen); !errors.Is(err, ErrOpenFailed) {
		t.Fatalf("bad open err = %v, want ErrOpenFailed", err)
	}
}
