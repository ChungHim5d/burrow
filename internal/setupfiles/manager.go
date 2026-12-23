// Package setupfiles finds old .msi setup files directly inside the user's
// Downloads folder and moves chosen ones to the Recycle Bin through the shared
// recycle seam. It never runs `mo installer`, never recurses, never offers
// .exe files, and Burrow itself never calls a permanent-delete function: it
// asks Windows to move each file to the Recycle Bin and reports "Moved" only
// when that is confirmed.
package setupfiles

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"Burrow/internal/recycle"
)

// MinimumAge is how old a setup file must be (modified time). Confirmed
// against Mole 1.48.0: $script:InstallerMinimumAgeDays = 14 at
// bin/installer.ps1:38 and Test-InstallerOldEnough at bin/installer.ps1:101-105;
// the user's rules win where they differ (modified time only, .msi only,
// direct children only).
const MinimumAge = 14 * 24 * time.Hour

// Item is one old .msi directly in Downloads. Never ticked by default.
type Item struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	SizeBytes  int64  `json:"size_bytes"`
	ModifiedAt int64  `json:"modified_at"` // ms since epoch
	Selected   bool   `json:"selected"`
}

// ScanView is the read-only setup-files scan result.
type ScanView struct {
	ScannedAt int64  `json:"scanned_at"` // ms since epoch
	Notice    string `json:"notice,omitempty"`
	Items     []Item `json:"items"`
}

// Config wires the setup-files flow.
type Config struct {
	DownloadsDir func() (string, error) // default: KnownFolderDownloads
	FS           recycle.FS
	Bin          recycle.Bin
	Now          func() time.Time
	Guard        func(op, path string) error
}

type candidate struct {
	item     Item
	snapshot recycle.Snapshot
}

type scanState struct {
	downloads string
	items     map[string]*candidate // by id
	paths     map[string]bool
	moved     map[string]bool
	view      ScanView
}

// Manager owns the latest scan and one Recycle batch at a time.
type Manager struct {
	cfg    Config
	flowMu sync.Mutex
	mu     sync.Mutex

	scan     *scanState
	nextID   int
	moving   bool
	scanning bool
}

// New creates the setup-files manager.
func New(cfg Config) *Manager {
	if cfg.DownloadsDir == nil {
		cfg.DownloadsDir = KnownFolderDownloads
	}
	if cfg.FS == nil {
		cfg.FS = &recycle.LocalFS{Guard: cfg.Guard}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Manager{cfg: cfg}
}

func (m *Manager) guard(op, p string) error {
	if m.cfg.Guard == nil {
		return nil
	}
	return m.cfg.Guard(op, p)
}

// Moving reports whether a Recycle Bin batch is in progress.
func (m *Manager) Moving() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.moving
}

// isCandidateName reports whether name is a plausible .msi setup file: .msi
// extension (case-insensitive), something before the extension, no leading dot.
// Hidden and system attributes are checked on the snapshot.
func isCandidateName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || len(name) <= len(".msi") {
		return false
	}
	if !strings.EqualFold(filepath.Ext(name), ".msi") {
		return false
	}
	return true
}

// eligible checks shape, attributes and age against one snapshot.
func eligible(snap recycle.Snapshot, name, downloads string, now time.Time) bool {
	if !snap.Exists || snap.IsDir || snap.Reparse || snap.Hidden || snap.System {
		return false
	}
	if snap.Size <= 0 {
		return false // an empty file is not a setup package
	}
	if !isCandidateName(name) {
		return false
	}
	mod := time.Unix(0, snap.ModTimeUnixNano)
	return !now.Before(mod) && now.Sub(mod) >= MinimumAge
}

// ScanSetupFiles scans Downloads read-only. Only .msi files directly in
// Downloads at least 14 days old by modified time are listed.
func (m *Manager) ScanSetupFiles() (ScanView, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	empty := ScanView{Items: []Item{}}
	m.mu.Lock()
	if m.moving {
		m.mu.Unlock()
		return empty, recycle.NewUserError("Files are being moved to the Recycle Bin. Wait for that to finish.")
	}
	m.mu.Unlock()

	now := m.cfg.Now()
	empty.ScannedAt = now.UnixMilli()
	m.mu.Lock()
	m.scanning = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.scanning = false
		m.mu.Unlock()
	}()
	downloads, err := m.resolveDownloads()
	if err != nil {
		return empty, err
	}
	if downloads == "" {
		empty.Notice = "Your Downloads folder could not be found."
		return empty, nil
	}
	hasLink, lerr := m.cfg.FS.PathHasReparse(downloads)
	if lerr != nil || hasLink {
		empty.Notice = "Your Downloads folder is a link, so Burrow left it alone."
		m.mu.Lock()
		m.scan = nil
		m.mu.Unlock()
		return empty, nil
	}
	snap, serr := m.cfg.FS.Snapshot(downloads)
	if serr != nil || !snap.Exists {
		empty.Notice = "Your Downloads folder could not be found."
		m.mu.Lock()
		m.scan = nil
		m.mu.Unlock()
		return empty, nil
	}
	if !snap.IsDir || snap.Reparse {
		empty.Notice = "Your Downloads folder is not a plain folder, so Burrow left it alone."
		m.mu.Lock()
		m.scan = nil
		m.mu.Unlock()
		return empty, nil
	}
	entries, rerr := os.ReadDir(downloads)
	if rerr != nil {
		return empty, recycle.NewUserError("Burrow could not list your Downloads folder.")
	}
	scan := &scanState{
		downloads: downloads,
		items:     map[string]*candidate{},
		paths:     map[string]bool{},
		moved:     map[string]bool{},
		view:      empty,
	}
	for _, e := range entries {
		name := e.Name()
		if !isCandidateName(name) {
			continue
		}
		full := filepath.Join(downloads, name)
		if err := m.guard("scan", full); err != nil {
			continue
		}
		s, err := m.cfg.FS.Snapshot(full)
		if err != nil {
			continue
		}
		if !eligible(s, name, downloads, now) {
			continue
		}
		m.nextID++
		it := Item{
			ID:         "setup-" + strconv.Itoa(m.nextID),
			Name:       name,
			Path:       full,
			SizeBytes:  s.Size,
			ModifiedAt: time.Unix(0, s.ModTimeUnixNano).UnixMilli(),
			Selected:   false,
		}
		c := &candidate{item: it, snapshot: s}
		scan.items[it.ID] = c
		scan.paths[strings.ToLower(full)] = true
		scan.view.Items = append(scan.view.Items, it)
	}
	sort.SliceStable(scan.view.Items, func(i, j int) bool {
		if scan.view.Items[i].SizeBytes != scan.view.Items[j].SizeBytes {
			return scan.view.Items[i].SizeBytes > scan.view.Items[j].SizeBytes
		}
		return strings.ToLower(scan.view.Items[i].Name) < strings.ToLower(scan.view.Items[j].Name)
	})
	m.mu.Lock()
	m.scan = scan
	m.mu.Unlock()
	return scan.view, nil
}

func (m *Manager) resolveDownloads() (string, error) {
	dir, err := m.cfg.DownloadsDir()
	if err != nil {
		return "", recycle.NewUserError("Burrow could not find your Downloads folder.")
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", nil
	}
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) || !recycle.FixedDrive(dir) {
		return "", recycle.NewUserError("Your Downloads folder is not on a local fixed drive, so Burrow won't scan it.")
	}
	return filepath.Clean(dir), nil
}

// recheck validates one candidate immediately before it is moved.
func (m *Manager) recheck(c *candidate, downloads string, now time.Time) string {
	hasLink, err := m.cfg.FS.PathHasReparse(downloads)
	if err != nil || hasLink {
		return "Your Downloads folder is now a link."
	}
	dSnap, derr := m.cfg.FS.Snapshot(downloads)
	if derr != nil || !dSnap.Exists || !dSnap.IsDir || dSnap.Reparse {
		return "Your Downloads folder changed."
	}
	if !strings.EqualFold(filepath.Dir(c.item.Path), downloads) {
		return "It is no longer directly inside your Downloads folder."
	}
	nowSnap, serr := m.cfg.FS.Snapshot(c.item.Path)
	if serr != nil {
		return "Burrow could not read it just now."
	}
	if !nowSnap.Exists {
		return "It is no longer there."
	}
	if !recycle.Same(nowSnap, c.snapshot) {
		return "It changed since the scan."
	}
	if !eligible(nowSnap, c.item.Name, downloads, now) {
		return "It is no longer an old setup file Burrow can offer."
	}
	return ""
}

// MoveSetupFilesToRecycleBin moves chosen ids to the Recycle Bin. Each file is
// re-checked right before its move; failures leave the file in place and are
// reported with a plain reason. Burrow asks Windows to move each file to the
// Recycle Bin and only reports "Moved" when confirmed; anything it cannot
// confirm is listed as Not confirmed.
func (m *Manager) MoveSetupFilesToRecycleBin(itemIDs []string) (recycle.MoveResult, error) {
	result := recycle.MoveResult{Moved: []recycle.MoveItemResult{}, Left: []recycle.MoveItemResult{}, Failed: []recycle.MoveItemResult{}, Unconfirmed: []recycle.MoveItemResult{}}

	m.mu.Lock()
	scan := m.scan
	if m.moving {
		m.mu.Unlock()
		return result, recycle.NewUserError("Files are already being moved to the Recycle Bin.")
	}
	if m.scanning {
		m.mu.Unlock()
		return result, recycle.NewUserError("Burrow is still scanning setup files. Wait for that to finish.")
	}
	if scan == nil {
		m.mu.Unlock()
		return result, recycle.NewUserError("Scan setup files first, then choose what to move.")
	}
	if len(itemIDs) == 0 {
		m.mu.Unlock()
		return result, recycle.NewUserError("Nothing was chosen to move.")
	}
	for _, id := range itemIDs {
		if _, ok := scan.items[id]; !ok {
			m.mu.Unlock()
			return result, recycle.NewUserError("That list is out of date. Scan again before moving files.")
		}
	}
	if m.cfg.Bin == nil {
		m.mu.Unlock()
		return result, recycle.NewUserError("The Recycle Bin is not available.")
	}
	now := m.cfg.Now()
	m.moving = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.moving = false
		m.mu.Unlock()
	}()

	seen := map[string]bool{}
	for _, id := range itemIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		m.mu.Lock()
		c := scan.items[id]
		already := scan.moved[id]
		m.mu.Unlock()
		if c == nil {
			continue
		}
		size := c.item.SizeBytes
		base := recycle.MoveItemResult{ID: c.item.ID, Name: c.item.Name, Path: c.item.Path, SizeBytes: &size}
		if already {
			result.Moved = append(result.Moved, base)
			continue
		}
		// Re-resolve Downloads so a redirection change is noticed too.
		downloads, derr := m.resolveDownloads()
		if derr != nil || downloads == "" || !strings.EqualFold(downloads, scan.downloads) {
			base.Reason = recycle.NotMoved("Your Downloads folder changed.")
			result.Left = append(result.Left, base)
			continue
		}
		if reason := m.recheck(c, downloads, now); reason != "" {
			base.Reason = recycle.NotMoved(reason)
			result.Left = append(result.Left, base)
			continue
		}
		if err := m.cfg.Bin.Move(c.item.Path); err != nil {
			if recycle.IsUnconfirmed(err) {
				base.Reason = recycle.NotConfirmedFor(err)
				result.Unconfirmed = append(result.Unconfirmed, base)
			} else if gone, gerr := m.cfg.FS.Snapshot(c.item.Path); gerr == nil && !gone.Exists {
				// A plain error, yet the item is gone: it may have been
				// deleted permanently. Never report that as left alone.
				base.Reason = recycle.NotConfirmedFor(recycle.NewUnconfirmedGoneError())
				result.Unconfirmed = append(result.Unconfirmed, base)
			} else {
				base.Reason = recycle.NotMoved(recycle.PlainReason(err))
				result.Failed = append(result.Failed, base)
			}
			continue
		}
		after, serr := m.cfg.FS.Snapshot(c.item.Path)
		if serr != nil || after.Exists {
			base.Reason = recycle.NotConfirmed()
			result.Unconfirmed = append(result.Unconfirmed, base)
			continue
		}
		m.mu.Lock()
		scan.moved[id] = true
		m.mu.Unlock()
		result.Moved = append(result.Moved, base)
	}
	return result, nil
}
