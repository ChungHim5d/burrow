package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"Burrow/internal/appview"
	"Burrow/internal/mole"
	"Burrow/internal/update"
)

func TestInitKeepsDestructiveActionsOffAndUpdateEmpty(t *testing.T) {
	a := NewApp()
	defer a.stopAll()
	a.updateChecker = &update.Checker{} // no state file, no network
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	p := a.Init()
	if p.Actions.Clean || p.Actions.Uninstall {
		t.Fatalf("actions must stay false: %+v", p.Actions)
	}
	if p.Update != nil {
		t.Fatalf("update notice must be null when no check has run, got %v", p.Update)
	}
	if p.BurrowVersion != BurrowVersion || p.BurrowVersion == "" {
		t.Fatalf("burrowVersion = %q", p.BurrowVersion)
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
	entry := func(id, name string, path *string) mole.UninstallEntry {
		e := mole.UninstallEntry{
			Name:   mole.Opt[string]{Value: name, OK: true},
			ID:     mole.Opt[string]{Value: id, OK: true},
			Source: mole.Opt[string]{Value: "Registry", OK: true},
		}
		if path != nil {
			e.Path = mole.Opt[string]{Value: *path, OK: true}
		}
		return e
	}
	a.appsSession = appview.NewAppsSession("", func(context.Context) ([]mole.UninstallEntry, error) {
		return []mole.UninstallEntry{entry("registry:demo", "Demo", &dir), entry("registry:nofolder", "No folder", nil)}, nil
	})
	a.appsSession.Start(a.rootCtx)
	deadline := time.Now().Add(2 * time.Second)
	for a.appsSession.Payload().Scanning && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !a.appsSession.Payload().HasList {
		t.Fatalf("apps list did not load: %+v", a.appsSession.Payload())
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
