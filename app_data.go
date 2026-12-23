package main

import (
	"os"

	"Burrow/internal/appview"
)

// LoadClean runs mo clean --dry-run (never a real clean) and returns the
// preview broken into sections.
func (a *App) LoadClean() CleanResponse {
	a.cleanMu.Lock()
	defer a.cleanMu.Unlock()
	empty := []appview.CleanItem{}
	if a.rootCtx.Err() != nil {
		return CleanResponse{State: "error", Error: "Burrow is closing.", Items: empty}
	}
	res, err := a.client.CleanDryRun(a.rootCtx)
	if err != nil {
		return CleanResponse{State: stateFor(err), Error: err.Error(), Items: empty}
	}
	c := appview.ConvertClean(res)
	return CleanResponse{
		State:         "ready",
		Items:         c.Items,
		HeadlineBytes: c.HeadlineBytes,
		ItemCount:     c.ItemCount,
		Places:        c.Places,
	}
}

// LoadApps starts mo uninstall --list (read-only, up to 3 minutes) in the
// background and returns the current state immediately. Any saved list is
// included so the Apps screen can keep showing it while the new scan runs.
func (a *App) LoadApps() appview.AppsStateView {
	a.appsSession.Start(a.rootCtx)
	return a.appsSession.Payload()
}

// GetApps returns the current Apps scan state and list for polling.
func (a *App) GetApps() appview.AppsStateView {
	return a.appsSession.Payload()
}

// CancelApps cancels the running mo uninstall --list process and keeps any
// list already shown.
func (a *App) CancelApps() appview.AppsStateView {
	a.appsSession.Cancel()
	return a.appsSession.Payload()
}

// OpenAppFolder takes only an app id. The path comes from the last list
// Burrow loaded; it is checked on disk before Explorer is started.
func (a *App) OpenAppFolder(id string) error {
	apps := a.appsSession.Apps()
	open := a.openFolder
	if open == nil {
		open = launchExplorer
	}
	return appview.OpenAppFolder(apps, id, os.Stat, open)
}

// LoadHistory runs mo history --json --limit 200 and returns sessions.
func (a *App) LoadHistory() HistoryResponse {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	empty := []appview.HistorySession{}
	if a.rootCtx.Err() != nil {
		return HistoryResponse{State: "error", Error: "Burrow is closing.", Sessions: empty}
	}
	h, err := a.client.History(a.rootCtx)
	if err != nil {
		return HistoryResponse{State: stateFor(err), Error: err.Error(), Sessions: empty}
	}
	p := appview.ConvertHistory(h)
	return HistoryResponse{State: "ready", Sessions: p.Sessions}
}
