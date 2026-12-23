package main

import "Burrow/internal/appview"

// GetDisk returns Windows' drive space and the last disk scan result (if any).
func (a *App) GetDisk() appview.DiskPayload {
	return a.disk.Payload()
}

// StartScan starts scanning the currently shown folder (C:\ on first use) in
// the background. Progress is reported by GetDisk as elapsed time.
func (a *App) StartScan() (appview.DiskPayload, error) {
	if err := a.disk.StartScan(); err != nil {
		return a.disk.Payload(), err
	}
	return a.disk.Payload(), nil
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
