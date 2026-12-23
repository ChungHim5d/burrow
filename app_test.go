package main

import (
	"errors"
	"testing"

	"Burrow/internal/appview"
)

func TestInitKeepsDestructiveActionsOffAndUpdateEmpty(t *testing.T) {
	a := NewApp()
	defer a.stopAll()
	p := a.Init()
	if p.Actions.Clean || p.Actions.Uninstall {
		t.Fatalf("actions must stay false: %+v", p.Actions)
	}
	if p.Update != nil {
		t.Fatalf("update notice must be null until step 5, got %v", p.Update)
	}
	if p.Drive.Path != `C:\` {
		t.Fatalf("drive path = %q", p.Drive.Path)
	}
	if p.Now == "" {
		t.Fatal("now is empty")
	}
}

func TestOpenAppFolderResolvesPathFromStoredApps(t *testing.T) {
	a := NewApp()
	defer a.stopAll()
	dir := t.TempDir()
	path := dir
	a.apps = []appview.AppView{
		{ID: "registry:demo", Name: "Demo", Path: &path, HasFolder: true},
		{ID: "registry:nofolder", Name: "No folder", HasFolder: false},
	}
	var opened []string
	a.openFolder = func(p string) error { opened = append(opened, p); return nil }

	if err := a.OpenAppFolder("registry:demo"); err != nil {
		t.Fatalf("OpenAppFolder: %v", err)
	}
	if len(opened) != 1 || opened[0] != dir {
		t.Fatalf("opened = %v, want [%s]", opened, dir)
	}
	if err := a.OpenAppFolder("registry:nofolder"); !errors.Is(err, appview.ErrNoFolder) {
		t.Fatalf("no-folder err = %v, want ErrNoFolder", err)
	}
	if err := a.OpenAppFolder("unknown-id"); !errors.Is(err, appview.ErrAppNotFound) {
		t.Fatalf("unknown id err = %v, want ErrAppNotFound", err)
	}
	if len(opened) != 1 {
		t.Fatalf("open called for a rejected id: %v", opened)
	}
}
