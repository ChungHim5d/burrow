package main

import (
	"context"

	"Burrow/internal/clean"
	"Burrow/internal/settings"
	"Burrow/internal/whitelist"
)

// cleanManager lazily builds the Clean manager so tests can install their
// sandbox guard and fake paths before the first Clean call.
func (a *App) cleanManager() *clean.Manager {
	a.cleanOnce.Do(func() {
		whitelistPath := a.protectedPath
		if whitelistPath == "" {
			whitelistPath = defaultProtectedPath()
		}
		a.cleanMgr = clean.New(clean.Config{
			Client:        a.client,
			WhitelistPath: whitelistPath,
			DataDir:       settings.DataDir(),
			WindowsDrive:  a.windowsDrive,
			FreeSpace:     clean.DefaultFreeSpace,
			ProcessInfo:   clean.DefaultProcessInfo,
			MoBusy:        a.cleanMoBusy,
			MoPath:        func() (string, error) { return a.client.Path() },
			Guard:         a.cleanGuard,
		})
	})
	return a.cleanMgr
}

// cleanMoBusy reports another mo-affecting action that must block
// ConfirmClean (an update replaces mo.exe while the clean would start).
func (a *App) cleanMoBusy() (string, bool) {
	if a.updateRunning() {
		return "Mole is being updated. Wait for it to finish before running Clean.", true
	}
	if a.uninstallActive() {
		return "An uninstall is in progress. Wait for it to finish before running Clean.", true
	}
	if a.recycleBatchMoving() {
		return "Files are being moved to the Recycle Bin. Wait for that to finish before running Clean.", true
	}
	return "", false
}

// cleanIsRunning reports whether a real clean is running, without creating
// the manager (so callers such as stopAll stay cheap and side-effect free).
func (a *App) cleanIsRunning() bool {
	if a.cleanMgr == nil {
		return false
	}
	return a.cleanMgr.Running()
}

func (a *App) cleanContext() context.Context {
	if a.rootCtx != nil {
		return a.rootCtx
	}
	return context.Background()
}

// PrepareClean always runs a fresh `mo clean --dry-run` and returns a preview
// with an id. The frontend sends no command text or paths.
func (a *App) PrepareClean() (clean.StateView, error) {
	return a.cleanManager().PrepareClean(a.cleanContext())
}

// ConfirmClean starts the real `mo clean` (no flags). previewID must be the
// latest unexpired preview from this app instance; this is the only way a
// real clean starts.
func (a *App) ConfirmClean(previewID string) (clean.StateView, error) {
	return a.cleanManager().ConfirmClean(previewID)
}

// GetCleanState returns the current Clean phase, preview, live run, result
// and any interruption notice. Progress is elapsed time and places parsed
// from Mole's own output lines only; no percentage is invented.
func (a *App) GetCleanState() clean.StateView {
	return a.cleanManager().GetState()
}

// AckCleanInterrupted clears the one-time "Interrupted" notice left by a
// clean whose Burrow process ended before it finished.
func (a *App) AckCleanInterrupted() error {
	return a.cleanManager().AckInterrupted()
}

// KeepItem adds one preview detail line's exact paths to Mole's protected
// list, after the user's click.
func (a *App) KeepItem(previewID, itemID string) (clean.KeepOutcome, error) {
	return a.cleanManager().KeepItem(a.cleanContext(), previewID, itemID)
}

// KeepSection adds every path of one preview section when it has 20 paths or
// fewer, after the user's click.
func (a *App) KeepSection(previewID, sectionID string) (clean.KeepOutcome, error) {
	return a.cleanManager().KeepSection(a.cleanContext(), previewID, sectionID)
}

// ListKept lists lines Burrow added (undoable) and the file's own lines as
// read-only "In the file" entries, plus a note about Mole's built-in list.
func (a *App) ListKept() (whitelist.KeptList, error) {
	return a.cleanManager().ListKept()
}

// UndoKeep removes only the exact line Burrow added for entryID.
func (a *App) UndoKeep(entryID string) (clean.KeepOutcome, error) {
	return a.cleanManager().UndoKeep(entryID)
}
