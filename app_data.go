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

// LoadApps runs mo uninstall --list (read-only) and keeps the list so
// "Open folder" can resolve an app id to its path.
func (a *App) LoadApps() AppsResponse {
	a.appsMu.Lock()
	defer a.appsMu.Unlock()
	empty := []appview.AppView{}
	if a.rootCtx.Err() != nil {
		return AppsResponse{State: "error", Error: "Burrow is closing.", Apps: empty}
	}
	entries, err := a.client.UninstallList(a.rootCtx)
	if err != nil {
		return AppsResponse{State: stateFor(err), Error: err.Error(), Apps: empty}
	}
	p := appview.ConvertApps(entries)
	a.apps = p.Apps
	return AppsResponse{State: "ready", Apps: p.Apps}
}

// OpenAppFolder takes only an app id. The path comes from the last list
// Burrow loaded; it is checked on disk before Explorer is started.
func (a *App) OpenAppFolder(id string) error {
	a.appsMu.Lock()
	apps := append([]appview.AppView{}, a.apps...)
	a.appsMu.Unlock()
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
