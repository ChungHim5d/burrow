package appview

import (
	"path/filepath"
	"sort"
	"strings"

	"Burrow/internal/mole"
)

// UsedByWindowsNote marks Windows' own paging/hibernation files.
const UsedByWindowsNote = "Used by Windows"

// LargestFileView is one of the largest files from the current/last Disk
// scan. The frontend gets an id, not a path; Go remembers the path itself.
type LargestFileView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Size       *int64 `json:"size"`
	Parent     string `json:"parent"` // parent folder shown to the user
	Note       string `json:"note,omitempty"`
	SystemFile bool   `json:"systemFile,omitempty"`
}

// LargestPayload is the read-only largest-files list (up to 20).
type LargestPayload struct {
	Files []LargestFileView `json:"files"`
}

// LargeFiles returns a copy of the large_files from the current node of this
// Disk session's scan result.
func (s *DiskSession) LargeFiles() []mole.LargeFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.current == nil {
		return nil
	}
	out := make([]mole.LargeFile, len(s.current.largeFiles))
	copy(out, s.current.largeFiles)
	return out
}

// LargeFiles returns large_files from the current/last Disk scan (the current
// target's scan result; a cached drive scan counts as the last result).
func (h *DiskHub) LargeFiles() []mole.LargeFile {
	h.mu.Lock()
	s, _ := h.currentSessionLocked()
	h.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.LargeFiles()
}

// IsWindowsSystemFile reports whether path is pagefile.sys, hiberfil.sys or
// swapfile.sys directly in a drive root (case-insensitive).
func IsWindowsSystemFile(path string) bool {
	clean := filepath.Clean(strings.TrimSpace(path))
	vol := filepath.VolumeName(clean)
	if len(vol) != 2 || vol[1] != ':' {
		return false
	}
	root := vol + `\`
	if !strings.EqualFold(filepath.Dir(clean), root) {
		return false
	}
	switch strings.ToLower(filepath.Base(clean)) {
	case "pagefile.sys", "hiberfil.sys", "swapfile.sys":
		return true
	}
	return false
}

// BuildLargestFiles turns Mole's large_files into up to limit rows, largest
// first, with ids issued by nextID. It also returns the id -> path map that
// stays in Go (the frontend receives ids, never paths).
func BuildLargestFiles(files []mole.LargeFile, limit int, nextID func() string) ([]LargestFileView, map[string]string) {
	out := []LargestFileView{}
	paths := map[string]string{}
	if limit <= 0 {
		return out, paths
	}
	type row struct {
		view  LargestFileView
		path  string
		bytes int64
		has   bool
	}
	rows := make([]row, 0, len(files))
	for _, f := range files {
		if !f.Path.OK || strings.TrimSpace(f.Path.Value) == "" {
			continue
		}
		path := filepath.Clean(strings.TrimSpace(f.Path.Value))
		name := filepath.Base(path)
		if f.Name.OK && strings.TrimSpace(f.Name.Value) != "" {
			name = f.Name.Value
		}
		v := LargestFileView{
			ID:     nextID(),
			Name:   name,
			Parent: filepath.Dir(path),
		}
		r := row{view: v, path: path}
		if f.Size.OK {
			s := f.Size.Value
			v.Size = &s
			r.bytes = s
			r.has = true
		}
		if IsWindowsSystemFile(path) {
			v.Note = UsedByWindowsNote
			v.SystemFile = true
		}
		r.view = v
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].has != rows[j].has {
			return rows[i].has
		}
		if rows[i].bytes != rows[j].bytes {
			return rows[i].bytes > rows[j].bytes
		}
		return strings.ToLower(rows[i].view.Name) < strings.ToLower(rows[j].view.Name)
	})
	for i := 0; i < len(rows) && i < limit; i++ {
		out = append(out, rows[i].view)
		paths[rows[i].view.ID] = rows[i].path
	}
	return out, paths
}
