package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"Burrow/internal/appview"
	"Burrow/internal/recycle"
)

const largestFilesLimit = 20

// LargestFiles returns up to 20 largest files from the current/last Disk
// scan, largest first, with ids issued here. Paths stay in Go.
func (a *App) LargestFiles() appview.LargestPayload {
	files := a.disk.LargeFiles()
	a.largestMu.Lock()
	defer a.largestMu.Unlock()
	views, paths := appview.BuildLargestFiles(files, largestFilesLimit, func() string {
		a.largestSeq++
		return "file-" + strconv.Itoa(a.largestSeq)
	})
	a.largestPaths = paths
	return appview.LargestPayload{Files: views}
}

// ShowInFolder opens Explorer on the file's parent folder with the file
// selected. The id must come from the latest LargestFiles call; the frontend
// never sends a path.
func (a *App) ShowInFolder(itemID string) error {
	itemID = strings.TrimSpace(itemID)
	a.largestMu.Lock()
	path, ok := a.largestPaths[itemID]
	a.largestMu.Unlock()
	if itemID == "" || !ok {
		return errors.New("That file is not in the latest Disk scan. Scan Disk again.")
	}
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || !recycle.FixedDrive(path) {
		return errors.New("That file is not on a local fixed drive.")
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return errors.New("That file could no longer be found on this PC.")
	}
	open := a.selectFileFn
	if open == nil {
		open = launchExplorerSelect
	}
	if err := open(path); err != nil {
		return errors.New("Windows could not open that folder.")
	}
	return nil
}

// explorerSelectArgs is the exact argument list given to explorer.exe: one
// argument "/select,<path>". Arguments are passed as a list, never a shell.
func explorerSelectArgs(path string) []string {
	return []string{"/select," + path}
}

// launchExplorerSelect opens Explorer with the file selected. The path is a
// single argument; commas, spaces and Unicode in the path are fine.
func launchExplorerSelect(path string) error {
	args := explorerSelectArgs(path)
	cmd := exec.Command("explorer.exe", args...)
	return cmd.Start()
}
