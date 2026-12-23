package main

import (
	"strings"

	"Burrow/internal/appview"
)

// GetDisk returns the drive list, current target and last disk scan result.
// The first call opens on the default drive from Settings (or the Windows
// drive with a notice when that drive is missing).
func (a *App) GetDisk() appview.DiskPayload {
	a.disk.SetDefaultDrive(a.ensureSettingsLoaded().DefaultDrive)
	return a.disk.Payload()
}

// StartScan starts scanning the current drive or chosen folder. It never runs
// on its own for USB/network drives or another drive picked in the list.
func (a *App) StartScan() (appview.DiskPayload, error) {
	if err := a.disk.StartScan(); err != nil {
		return a.disk.Payload(), err
	}
	return a.disk.Payload(), nil
}

// SelectDrive switches Disk to a drive letter from Go's own drive list. Go
// validates the letter again; the frontend never sends a path or command.
func (a *App) SelectDrive(letter string) (appview.DiskPayload, error) {
	return a.disk.SelectDrive(letter)
}

// ChooseFolder opens Burrow's own folder dialog, re-validates the chosen
// folder in Go and shows it. A cancelled dialog changes nothing.
func (a *App) ChooseFolder() (appview.DiskPayload, error) {
	path, err := a.chooseFolderFn(a.rootCtx)
	if err != nil {
		return a.disk.Payload(), err
	}
	if strings.TrimSpace(path) == "" {
		return a.disk.Payload(), nil
	}
	return a.disk.ChooseFolder(path)
}

// Drill opens the folder with the given entry id. The frontend never sends a
// path: the id is resolved against the current scan result in the backend.
func (a *App) Drill(id string) (appview.DiskPayload, error) {
	if err := a.disk.Drill(id); err != nil {
		return a.disk.Payload(), err
	}
	return a.disk.Payload(), nil
}

// CancelScan stops the running mo analyze process tree and keeps the last
// result.
func (a *App) CancelScan() (appview.DiskPayload, error) {
	a.disk.Cancel()
	return a.disk.Payload(), nil
}

// Back returns to the parent folder in the drill-down tree.
func (a *App) Back() (appview.DiskPayload, error) {
	if err := a.disk.Back(); err != nil {
		return a.disk.Payload(), err
	}
	return a.disk.Payload(), nil
}
