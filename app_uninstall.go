package main

import (
	"errors"
	"os"

	"Burrow/internal/recycle"
	"Burrow/internal/settings"
	"Burrow/internal/uninstall"
)

// uninstallManager lazily builds the uninstall manager so tests can inject
// sandbox fakes (registry, launcher, recycle bin, clock) first.
func (a *App) uninstallManager() *uninstall.Manager {
	a.uninstallOnce.Do(func() {
		if a.uninstallMgr != nil {
			return
		}
		exe, _ := os.Executable()
		a.uninstallMgr = uninstall.New(uninstall.Config{
			Registry: uninstall.NewRealRegistry(),
			Launcher: uninstall.NewShellLauncher(),
			Bin:      recycle.NewShellBin(),
			Guard:    a.cleanGuard,
			DataDir:  settings.DataDir(),
			ListApps: a.listedApps,
			OnGone:   a.onAppGone,
			Self: uninstall.SelfInfo{
				ExePath:    exe,
				OwnFolders: []string{settings.DataDir()},
			},
		})
	})
	return a.uninstallMgr
}

func (a *App) listedApps() []uninstall.ListedApp {
	if a.appsSession == nil {
		return nil
	}
	apps := a.appsSession.Apps()
	out := make([]uninstall.ListedApp, 0, len(apps))
	for _, v := range apps {
		var version, publisher, path string
		if v.Version != nil {
			version = *v.Version
		}
		if v.Publisher != nil {
			publisher = *v.Publisher
		}
		if v.Path != nil {
			path = *v.Path
		}
		out = append(out, uninstall.ListedApp{
			ID: v.ID, Name: v.Name, Version: version, Publisher: publisher,
			Path: path, Source: v.Source,
		})
	}
	return out
}

// onAppGone invalidates the cached mo uninstall --list right away and starts
// a read-only rescan (`mo uninstall --list --rescan`) in the background.
func (a *App) onAppGone(appID string) {
	if a.appsSession == nil {
		return
	}
	a.appsSession.MarkRemoved(appID)
	a.appsSession.StartRescan(a.cleanContext())
}

func (a *App) uninstallActive() bool {
	if a.uninstallMgr == nil {
		return false
	}
	return a.uninstallMgr.Active()
}

func (a *App) recycleBatchMoving() bool {
	if a.uninstallMgr != nil && a.uninstallMgr.Moving() {
		return true
	}
	if a.setupMgr != nil && a.setupMgr.Moving() {
		return true
	}
	return false
}

// StartUninstall starts removing one app from Burrow's last list by its id.
// The frontend sends no path, command text or flags.
func (a *App) StartUninstall(appID string) (uninstall.StateView, error) {
	mgr := a.uninstallManager()
	if a.cleanIsRunning() {
		return mgr.GetState(), errors.New("Clean is running. Wait for it to finish before uninstalling.")
	}
	if a.updateRunning() {
		return mgr.GetState(), errors.New("Mole is being updated. Wait for it to finish before uninstalling.")
	}
	if a.setupMgr != nil && a.setupMgr.Moving() {
		return mgr.GetState(), errors.New("Files are being moved to the Recycle Bin. Wait for that to finish before uninstalling.")
	}
	return mgr.StartUninstall(appID)
}

// GetUninstallState returns the current/last uninstall state for polling.
func (a *App) GetUninstallState() uninstall.StateView {
	return a.uninstallManager().GetState()
}

// CheckUninstallAgain re-reads the registry for the app Burrow last started.
func (a *App) CheckUninstallAgain(appID string) (uninstall.StateView, error) {
	return a.uninstallManager().CheckUninstallAgain(appID)
}

// ScanLeftovers lists leftover candidates for the app whose registry entry is
// gone. Nothing is ticked; the registry is read and folders are only measured.
func (a *App) ScanLeftovers(appID string) (uninstall.LeftoversView, error) {
	return a.uninstallManager().ScanLeftovers(appID)
}

// MoveLeftoversToRecycleBin moves chosen leftover ids to the Recycle Bin.
// Unknown/stale ids are refused; failed items stay where they are.
func (a *App) MoveLeftoversToRecycleBin(appID string, itemIDs []string) (recycle.MoveResult, error) {
	if a.cleanIsRunning() {
		return recycle.MoveResult{}, errors.New("Clean is running. Wait for it to finish before moving files to the Recycle Bin.")
	}
	return a.uninstallManager().MoveLeftoversToRecycleBin(appID, itemIDs)
}

// recycleBusyMessage explains why closing is blocked while a Recycle Bin
// batch runs. Closing is not blocked while a vendor uninstaller runs: it is a
// separate process that keeps going, and a marker lets the next launch show
// "interrupted" with a Check again button.
func (a *App) recycleBusyMessage() (string, bool) {
	if a.recycleBatchMoving() {
		return "Files are still being moved to the Recycle Bin. Wait for that to finish before closing Burrow.", true
	}
	return "", false
}
