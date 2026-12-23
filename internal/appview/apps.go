package appview

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"Burrow/internal/mole"
)

// AppView is one installed app shown on the Apps screen.
type AppView struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Publisher *string `json:"publisher"`
	Version   *string `json:"version"`
	SizeBytes *int64  `json:"size_bytes"` // nil means Unknown
	Path      *string `json:"path"`
	HasFolder bool    `json:"hasFolder"`
	Source    string  `json:"source"`
}

// AppsPayload is the converted mo uninstall --list output.
type AppsPayload struct {
	Apps []AppView `json:"apps"`
}

// ConvertApps converts Mole's installed app list. "Open folder" is only
// offered when Mole recorded a folder path.
func ConvertApps(entries []mole.UninstallEntry) AppsPayload {
	apps := make([]AppView, 0, len(entries))
	for _, e := range entries {
		a := AppView{
			ID:        e.ID.String(),
			Name:      e.Name.String(),
			Publisher: optStr(e.Publisher),
			Version:   optStr(e.Version),
			Path:      optStr(e.Path),
		}
		if e.Source.OK {
			a.Source = e.Source.Value
		}
		if e.SizeBytes.OK {
			v := e.SizeBytes.Value
			a.SizeBytes = &v
		}
		a.HasFolder = a.Path != nil
		apps = append(apps, a)
	}
	return AppsPayload{Apps: apps}
}

// FindApp looks an app up by its id only. The frontend never sends a path.
func FindApp(apps []AppView, id string) (AppView, bool) {
	if id == "" {
		return AppView{}, false
	}
	for _, a := range apps {
		if a.ID == id {
			return a, true
		}
	}
	return AppView{}, false
}

// Errors returned by OpenAppFolder are written for people.
var (
	ErrAppNotFound = errors.New("That app is no longer in the list. Load the list again.")
	ErrNoFolder    = errors.New("This app has no folder on record.")
	ErrFolderGone  = errors.New("That folder could not be found on this PC.")
	ErrNotAFolder  = errors.New("That location is not a folder.")
	ErrOpenFailed  = errors.New("Windows could not open that folder.")
)

// OpenAppFolder looks up the app by id in the last scanned list, checks that
// the folder still exists, then calls open with the resolved path.
func OpenAppFolder(apps []AppView, id string, stat func(string) (os.FileInfo, error), open func(string) error) error {
	app, ok := FindApp(apps, id)
	if !ok {
		return ErrAppNotFound
	}
	if !app.HasFolder || app.Path == nil || strings.TrimSpace(*app.Path) == "" {
		return ErrNoFolder
	}
	info, err := stat(*app.Path)
	if err != nil {
		return ErrFolderGone
	}
	if !info.IsDir() {
		return ErrNotAFolder
	}
	if err := open(*app.Path); err != nil {
		return fmt.Errorf("%w: %v", ErrOpenFailed, err)
	}
	return nil
}
