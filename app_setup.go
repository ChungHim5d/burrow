package main

import (
	"errors"

	"Burrow/internal/recycle"
	"Burrow/internal/setupfiles"
)

// setupManager lazily builds the setup-files manager (injectable in tests).
func (a *App) setupManager() *setupfiles.Manager {
	a.setupOnce.Do(func() {
		if a.setupMgr != nil {
			return
		}
		a.setupMgr = setupfiles.New(setupfiles.Config{
			DownloadsDir: setupfiles.KnownFolderDownloads,
			Bin:          recycle.NewShellBin(),
			Guard:        a.cleanGuard,
		})
	})
	return a.setupMgr
}

// ScanSetupFiles lists old .msi files directly in Downloads (read-only). None
// is ticked; `mo installer` is never run.
func (a *App) ScanSetupFiles() (setupfiles.ScanView, error) {
	return a.setupManager().ScanSetupFiles()
}

// MoveSetupFilesToRecycleBin moves chosen setup-file ids to the Recycle Bin.
// Unknown/stale ids are refused; failures leave the file in place.
func (a *App) MoveSetupFilesToRecycleBin(itemIDs []string) (recycle.MoveResult, error) {
	if a.cleanIsRunning() {
		return recycle.MoveResult{}, errors.New("Clean is running. Wait for it to finish before moving files to the Recycle Bin.")
	}
	if a.updateRunning() {
		return recycle.MoveResult{}, errors.New("Mole is being updated. Wait for it to finish before moving files to the Recycle Bin.")
	}
	return a.setupManager().MoveSetupFilesToRecycleBin(itemIDs)
}
