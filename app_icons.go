package main

import (
	"strings"

	"Burrow/internal/appview"
	"Burrow/internal/icons"
)

// GetAppIcon returns a real icon (PNG data URL) or a letter tile for one app
// in the last list Mole returned. The frontend sends only an app id and a
// pixel size; Go looks the app up itself and never accepts a path or a file
// name from the frontend.
func (a *App) GetAppIcon(id string, size int) icons.Result {
	if !icons.AllowedSize(size) || strings.TrimSpace(id) == "" {
		return icons.Result{Kind: icons.KindNone}
	}
	if a.appsSession == nil {
		return icons.Result{Kind: icons.KindNone}
	}
	app, ok := appview.FindApp(a.appsSession.Apps(), id)
	if !ok {
		return icons.Result{Kind: icons.KindNone}
	}
	fallback := icons.LetterResult(app.Name, app.ID)
	if a.icons == nil {
		return fallback
	}
	ver, path := "", ""
	if app.Version != nil {
		ver = *app.Version
	}
	if app.Path != nil {
		path = *app.Path
	}
	return a.icons.AppIcon(icons.App{
		ID:      app.ID,
		Name:    app.Name,
		Version: ver,
		Source:  app.Source,
		Path:    path,
	}, size)
}

// GetProcessIcon returns the icon of a running process shown on Status. Only
// a process that is in Burrow's own latest status sample is accepted; the
// frontend sends the process id and name it was given, never a path.
func (a *App) GetProcessIcon(pid int, name string) icons.Result {
	name = strings.TrimSpace(name)
	if name == "" {
		return icons.Result{Kind: icons.KindNone}
	}
	allowed := false
	if a.status != nil {
		if p := a.status.Payload(); p.Status != nil {
			for _, tp := range p.Status.TopProcesses {
				if tp.Name != name {
					continue
				}
				if pid <= 0 || (tp.PID != nil && *tp.PID == pid) {
					allowed = true
					break
				}
			}
		}
	}
	if !allowed {
		return icons.Result{Kind: icons.KindNone}
	}
	fallback := icons.LetterResult(name, name)
	if a.icons == nil {
		return fallback
	}
	return a.icons.ProcessIcon(pid, name)
}
