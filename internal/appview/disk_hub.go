package appview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"Burrow/internal/mole"
)

// diskTarget is one drive or chosen folder the Disk screen can look at. The
// frontend receives its id and never sends a path back; paths stay in Go.
type diskTarget struct {
	id     string
	kind   string // drive | folder
	letter string
	label  string
	name   string
	path   string
}

type cachedDriveScan struct {
	ScannedAt int64              `json:"scannedAt"`
	Scan      mole.AnalyzeResult `json:"scan"`
}

type diskCacheFile struct {
	Drives map[string]cachedDriveScan `json:"drives"`
}

// DiskHub owns one DiskSession per drive or chosen folder. It lists drives,
// opens on the default drive (falling back to the Windows drive with a
// notice), only auto-scans a local default drive, never scans USB or network
// drives on its own, and remembers the last scan result per drive.
type DiskHub struct {
	mu          sync.Mutex
	drivesMu    sync.Mutex
	analyze     AnalyzeFunc
	listDrives  func() ([]DriveInfo, error)
	windows     string
	defaultDrv  string
	cachePath   string
	now         func() time.Time
	drives      []DriveInfo
	sessions    map[string]*DiskSession
	targets     map[string]*diskTarget
	folderSeq   int
	current     string
	notice      string
	opened      bool
	autoPending bool
	cache       map[string]cachedDriveScan
	cacheLoaded bool
}

// NewDiskHub creates a hub with injectable analyze, drive list, clock and
// cache path (tests use synthetic values and a temp cache path).
func NewDiskHub(analyze AnalyzeFunc, listDrives func() ([]DriveInfo, error), windowsLetter, cachePath string) *DiskHub {
	w := normalizeDriveLetter(windowsLetter)
	if w == "" {
		w = "C"
	}
	return &DiskHub{
		analyze:    analyze,
		listDrives: listDrives,
		windows:    w,
		defaultDrv: w,
		cachePath:  cachePath,
		now:        time.Now,
		sessions:   map[string]*DiskSession{},
		targets:    map[string]*diskTarget{},
		cache:      map[string]cachedDriveScan{},
	}
}

func normalizeDriveLetter(s string) string {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ":"))
	if len(s) == 1 && s[0] >= 'a' && s[0] <= 'z' {
		s = strings.ToUpper(s)
	}
	if len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z' {
		return s
	}
	return ""
}

// SetDefaultDrive changes which drive Disk opens on. It is safe to call
// before or after Disk was opened; the current view is kept.
func (h *DiskHub) SetDefaultDrive(letter string) {
	h.mu.Lock()
	h.defaultDrv = normalizeDriveLetter(letter)
	h.mu.Unlock()
}

func (h *DiskHub) setDrives(drives []DriveInfo) {
	h.drivesMu.Lock()
	h.drives = drives
	h.drivesMu.Unlock()
}

func (h *DiskHub) driveSnapshot() []DriveInfo {
	h.drivesMu.Lock()
	defer h.drivesMu.Unlock()
	return append([]DriveInfo{}, h.drives...)
}

func (h *DiskHub) refreshDrivesLocked() error {
	if h.listDrives == nil {
		return errors.New("no drive list")
	}
	ds, err := h.listDrives()
	if err != nil {
		return err
	}
	h.setDrives(ds)
	return nil
}

func (h *DiskHub) driveSpace(letter string) (int64, int64, error) {
	h.drivesMu.Lock()
	defer h.drivesMu.Unlock()
	d, ok := FindDrive(h.drives, letter)
	if !ok || d.Total == nil || d.Free == nil {
		return 0, 0, errors.New("drive space is unknown")
	}
	return *d.Total, *d.Free, nil
}

func (h *DiskHub) loadCacheLocked() {
	if h.cacheLoaded {
		return
	}
	h.cacheLoaded = true
	if h.cachePath == "" {
		return
	}
	data, err := os.ReadFile(h.cachePath)
	if err != nil {
		return
	}
	var f diskCacheFile
	if err := json.Unmarshal(data, &f); err != nil || f.Drives == nil {
		return
	}
	for k, v := range f.Drives {
		if v.ScannedAt > 0 {
			h.cache[strings.ToUpper(k)] = v
		}
	}
}

func (h *DiskHub) saveCache(letter string, res mole.AnalyzeResult, at int64) {
	letter = strings.ToUpper(letter)
	h.mu.Lock()
	h.loadCacheLocked()
	h.cache[letter] = cachedDriveScan{ScannedAt: at, Scan: res}
	snapshot := make(map[string]cachedDriveScan, len(h.cache))
	for k, v := range h.cache {
		snapshot[k] = v
	}
	path := h.cachePath
	h.mu.Unlock()
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(diskCacheFile{Drives: snapshot})
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func (h *DiskHub) analyzeFor(t *diskTarget) AnalyzeFunc {
	return func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		if h.analyze == nil {
			return mole.AnalyzeResult{}, errors.New("mole analyze is not available")
		}
		res, err := h.analyze(ctx, path)
		if err == nil && t.kind == "drive" && strings.EqualFold(filepath.Clean(path), filepath.Clean(t.path)) {
			h.saveCache(t.letter, res, h.now().UnixMilli())
		}
		return res, err
	}
}

func (h *DiskHub) ensureSessionLocked(t *diskTarget) *DiskSession {
	if s := h.sessions[t.id]; s != nil {
		return s
	}
	s := NewDiskSession(t.path, h.analyzeFor(t), func() (int64, int64, error) {
		return h.driveSpace(t.letter)
	})
	s.now = h.now
	if t.kind == "drive" {
		if c, ok := h.cache[t.letter]; ok {
			s.mu.Lock()
			s.current = s.root
			s.attachLocked(s.root, c.Scan, c.ScannedAt)
			s.mu.Unlock()
		}
	}
	h.sessions[t.id] = s
	h.targets[t.id] = t
	return s
}

func (h *DiskHub) selectDriveLocked(letter string) {
	label := ""
	if d, ok := FindDrive(h.driveSnapshot(), letter); ok {
		label = d.Label
	}
	id := "drive:" + letter
	if h.targets[id] == nil {
		t := &diskTarget{id: id, kind: "drive", letter: letter, label: label, name: RootLabel(DriveRoot(letter)), path: DriveRoot(letter)}
		h.ensureSessionLocked(t)
	}
	h.current = id
}

func (h *DiskHub) ensureOpenLocked() {
	h.loadCacheLocked()
	if h.opened {
		return
	}
	h.opened = true
	_ = h.refreshDrivesLocked()
	drives := h.driveSnapshot()
	wanted := h.defaultDrv
	if wanted == "" {
		wanted = h.windows
	}
	letter := wanted
	h.notice = ""
	if _, ok := FindDrive(drives, wanted); !ok {
		notice := "Default drive not found, using the Windows drive"
		if d, okW := FindDrive(drives, h.windows); okW {
			letter = d.Letter
		} else if len(drives) > 0 {
			letter = drives[0].Letter
		} else {
			letter = h.windows
		}
		h.notice = notice
	}
	h.selectDriveLocked(letter)
	t := h.targets[h.current]
	if t != nil && t.kind == "drive" {
		if d, ok := FindDrive(drives, t.letter); ok && IsLocalDrive(d.Type) {
			h.autoPending = true
		}
	}
}

// anyScanningLocked reports whether any target session is scanning.
func (h *DiskHub) anyScanningLocked() bool {
	for _, s := range h.sessions {
		if _, scanning, _ := s.rootInfo(); scanning {
			return true
		}
	}
	return false
}

func (h *DiskHub) currentSessionLocked() (*DiskSession, *diskTarget) {
	h.ensureOpenLocked()
	return h.sessions[h.current], h.targets[h.current]
}

// Payload returns everything the Disk screen needs. The first call opens the
// default drive (or the Windows drive with a notice).
func (h *DiskHub) Payload() DiskPayload {
	h.mu.Lock()
	s, t := h.currentSessionLocked()
	if s == nil {
		h.mu.Unlock()
		return DiskPayload{Drives: []DriveCardView{}}
	}
	sessionPtr := s
	auto := h.autoPending
	targetKind := ""
	if t != nil {
		targetKind = t.kind
	}
	h.mu.Unlock()

	p := sessionPtr.Payload()
	if p.Drives == nil {
		p.Drives = []DriveCardView{}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if auto && !p.Scan.Scanning && !p.View.HasScan {
		p.CanAutoScan = true
		h.autoPending = false
	} else if p.Scan.Scanning || p.View.HasScan {
		h.autoPending = false
	}
	_ = targetKind
	p.Notice = h.notice
	if t := h.targets[h.current]; t != nil {
		p.Target = DiskTargetView{ID: t.id, Kind: t.kind, Letter: t.letter, Label: t.label, Name: t.name, Path: t.path}
	}
	wanted := normalizeDriveLetter(h.defaultDrv)
	drives := h.driveSnapshot()
	cards := make([]DriveCardView, 0, len(drives))
	for _, d := range drives {
		id := "drive:" + d.Letter
		var scannedAt int64
		scanning := false
		if sess := h.sessions[id]; sess != nil {
			sc, scan, _ := sess.rootInfo()
			scannedAt = sc
			scanning = scan
		} else if c, ok := h.cache[d.Letter]; ok {
			scannedAt = c.ScannedAt
		}
		cards = append(cards, DriveCardView{
			Letter: d.Letter, Label: d.Label, Type: d.Type, Total: d.Total, Free: d.Free,
			ScannedAt: scannedAt, Scanning: scanning,
			Current: id == h.current, Default: d.Letter == wanted,
		})
	}
	p.Drives = cards
	return p
}

// StartScan scans the current target (drive or chosen folder). For a folder
// the folder is checked again before mo analyze is started.
func (h *DiskHub) StartScan() error {
	h.mu.Lock()
	s, t := h.currentSessionLocked()
	h.autoPending = false
	if s == nil || t == nil {
		h.mu.Unlock()
		return errors.New("No drive is selected.")
	}
	if t.kind == "folder" {
		info, err := os.Stat(t.path)
		if err != nil || !info.IsDir() {
			h.mu.Unlock()
			return errors.New("That folder could not be found.")
		}
	}
	h.mu.Unlock()
	return s.StartScan()
}

// SelectDrive switches to a drive from Go's own drive list. It never starts
// a scan; the user clicks Scan or Scan again. The letter is validated here.
func (h *DiskHub) SelectDrive(letter string) (DiskPayload, error) {
	h.mu.Lock()
	h.ensureOpenLocked()
	if h.anyScanningLocked() {
		h.mu.Unlock()
		return h.Payload(), errors.New("Cancel the scan first.")
	}
	_ = h.refreshDrivesLocked()
	norm := normalizeDriveLetter(letter)
	if norm == "" {
		h.mu.Unlock()
		return h.Payload(), errors.New("That drive letter is not valid.")
	}
	if _, ok := FindDrive(h.driveSnapshot(), norm); !ok {
		h.mu.Unlock()
		return h.Payload(), fmt.Errorf("Drive %s: is not connected.", norm)
	}
	h.selectDriveLocked(norm)
	h.mu.Unlock()
	return h.Payload(), nil
}

// Errors for a chosen folder that Burrow will not scan, written in plain words.
var (
	ErrFolderNetwork   = errors.New("That folder is on a network path. Burrow can only scan folders on this PC.")
	ErrFolderPathShape = errors.New("That folder name is not a normal folder on this PC. Pick a folder on a local drive.")
	ErrFolderNotFound  = errors.New("That folder could not be found.")
)

// ValidateScanFolder checks a chosen folder before Burrow scans it. It accepts
// only a plain absolute folder on a local drive: no UNC/network shares, no
// device paths (\\.\ and \\?\), no trailing dots or spaces and no alternate
// data streams (a colon inside a folder name). A folder on a drive listed as
// a network drive is refused too. The returned path is cleaned.
func ValidateScanFolder(path string, drives []DriveInfo) (clean string, err error) {
	p := path
	if strings.TrimSpace(p) == "" {
		return "", ErrFolderNotFound
	}
	// UNC shares (\\server\share), forward-slash shares (//server/share) and
	// device paths (\\.\, \\?\, \\?\UNC) all start with two separators.
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`) || strings.HasPrefix(p, `\/`) || strings.HasPrefix(p, `/\`) {
		return "", ErrFolderNetwork
	}
	if len(p) < 3 || p[1] != ':' || (p[2] != '\\' && p[2] != '/') {
		return "", ErrFolderPathShape
	}
	c := p[0]
	if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
		return "", ErrFolderPathShape
	}
	letter := string(c)
	if c >= 'a' && c <= 'z' {
		letter = string(c - ('a' - 'A'))
	}
	rest := p[3:]
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' })
	// Reject empty middle or trailing separators written as "C:\\Foo\\"?
	// Plain "C:\\Foo\\" is harmless, so only the parts themselves are checked.
	for _, part := range parts {
		if part == "." || part == ".." {
			return "", ErrFolderPathShape
		}
		if strings.Contains(part, ":") {
			return "", ErrFolderPathShape // alternate data stream or colon in a name
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "", ErrFolderPathShape // Windows would silently drop the dot/space
		}
	}
	if d, ok := FindDrive(drives, letter); ok && d.Type == DriveNetwork {
		return "", ErrFolderNetwork
	}
	// Clean only after the checks: cleaning would strip the very trailing dots
	// and device prefixes that must be refused.
	return filepath.Clean(p), nil
}

// ChooseFolder switches to a folder chosen through Burrow's folder dialog.
// The path comes from Go (the dialog), is re-validated here, and is kept
// under an id; the frontend only sees the id. No scan starts by itself.
func (h *DiskHub) ChooseFolder(path string) (DiskPayload, error) {
	if strings.TrimSpace(path) == "" {
		return h.Payload(), nil
	}
	h.mu.Lock()
	h.ensureOpenLocked()
	drives := h.driveSnapshot()
	h.mu.Unlock()
	clean, verr := ValidateScanFolder(path, drives)
	if verr != nil {
		return h.Payload(), verr
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return h.Payload(), ErrFolderNotFound
	}
	h.mu.Lock()
	h.ensureOpenLocked()
	if h.anyScanningLocked() {
		h.mu.Unlock()
		return h.Payload(), errors.New("Cancel the scan first.")
	}
	windows := h.windows
	h.folderSeq++
	id := fmt.Sprintf("folder:%d", h.folderSeq)
	letter := PathDriveLetter(clean)
	if letter == "" {
		letter = windows
	}
	base := filepath.Base(clean)
	if base == "." || base == string(filepath.Separator) {
		base = clean
	}
	t := &diskTarget{id: id, kind: "folder", letter: letter, label: base, name: base, path: clean}
	h.ensureSessionLocked(t)
	h.current = id
	h.autoPending = false
	h.mu.Unlock()
	return h.Payload(), nil
}

// Drill opens a folder inside the current view by its opaque entry id.
func (h *DiskHub) Drill(id string) error {
	h.mu.Lock()
	s, _ := h.currentSessionLocked()
	h.mu.Unlock()
	if s == nil {
		return errors.New("No drive is selected.")
	}
	return s.Drill(id)
}

// Back returns to the parent folder in the current view.
func (h *DiskHub) Back() error {
	h.mu.Lock()
	s, _ := h.currentSessionLocked()
	h.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.Back()
}

// Cancel stops the running scan and keeps the last result.
func (h *DiskHub) Cancel() {
	h.mu.Lock()
	s, _ := h.currentSessionLocked()
	h.mu.Unlock()
	if s != nil {
		s.Cancel()
	}
}

// Close cancels every running scan; used when the app closes.
func (h *DiskHub) Close() {
	h.mu.Lock()
	sessions := make([]*DiskSession, 0, len(h.sessions))
	for _, s := range h.sessions {
		sessions = append(sessions, s)
	}
	h.mu.Unlock()
	for _, s := range sessions {
		s.Close()
	}
}
