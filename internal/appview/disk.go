package appview

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"Burrow/internal/mole"
)

// AnalyzeFunc runs mo analyze for one path.
type AnalyzeFunc func(ctx context.Context, path string) (mole.AnalyzeResult, error)

// DriveFunc returns total and free bytes for the scanned drive.
type DriveFunc func() (total, free int64, err error)

// AnalyzeEntryView is one entry inside the current disk view. ID is an opaque
// token owned by the backend; the frontend sends it back for drill-down and
// never sends a path.
type AnalyzeEntryView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	Size       *int64 `json:"size"`
	IsDir      bool   `json:"is_dir"`
	ScanStatus string `json:"scan_status"`
}

// LargeFileView is one of the folder's biggest files. The frontend receives
// only the name and size, never a path.
type LargeFileView struct {
	Name string `json:"name"`
	Size *int64 `json:"size"`
}

// AnalyzeView is the scanned folder shown by the frontend.
type AnalyzeView struct {
	ScanStatus string             `json:"scan_status"`
	Path       string             `json:"path"`
	Entries    []AnalyzeEntryView `json:"entries"`
	TotalSize  *int64             `json:"total_size"`
}

// Crumb is one step in the path back to the drive root.
type Crumb struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DriveView is the Windows drive space plus the scan root.
type DriveView struct {
	Path  string `json:"path"`
	Total *int64 `json:"total"`
	Free  *int64 `json:"free"`
	Error string `json:"error,omitempty"`
}

// ScanStatusView describes whether a scan is running or how the last one ended.
type ScanStatusView struct {
	Scanning   bool   `json:"scanning"`
	Kind       string `json:"kind"` // "scan" or "drill"
	TargetName string `json:"targetName"`
	StartedAt  int64  `json:"startedAt"`
	Error      string `json:"error"`
	Cancelled  bool   `json:"cancelled"`
	Missing    bool   `json:"missing"`
}

// DiskFolderView describes the folder currently shown on the Disk screen.
type DiskFolderView struct {
	HasScan    bool               `json:"hasScan"`
	ScannedAt  int64              `json:"scannedAt"`
	Path       string             `json:"path"`
	Name       string             `json:"name"`
	ScanStatus string             `json:"scanStatus"`
	Partial    bool               `json:"partial"`
	Unscanned  *int64             `json:"unscanned"`
	TotalSize  *int64             `json:"totalSize"`
	Entries    []AnalyzeEntryView `json:"entries"`
	Breadcrumb []Crumb            `json:"breadcrumb"`
	CanBack    bool               `json:"canBack"`
}

// DriveCardView is one drive shown in the Disk picker and the Status strip.
type DriveCardView struct {
	Letter    string `json:"letter"`
	Label     string `json:"label"`
	Type      string `json:"type"` // windows | fixed | usb | network
	Total     *int64 `json:"total"`
	Free      *int64 `json:"free"`
	ScannedAt int64  `json:"scannedAt"` // ms since epoch, 0 when never scanned
	Scanning  bool   `json:"scanning"`
	Current   bool   `json:"current"`
	Default   bool   `json:"default"`
}

// DiskTargetView says what the Disk screen is looking at: a drive from the
// drive list or a folder chosen through Burrow's folder dialog.
type DiskTargetView struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // drive | folder
	Letter string `json:"letter"`
	Label  string `json:"label"`
	Name   string `json:"name"`
	Path   string `json:"path"`
}

// DiskPayload is everything the Disk screen needs in one response.
// BiggestFiles maps a folder entry id in the current view to up to five of the
// large_files from that view that are inside that folder (resolved here so the
// frontend never sends or filters by paths).
type DiskPayload struct {
	Drive        DriveView                  `json:"drive"`
	Scan         ScanStatusView             `json:"scan"`
	View         DiskFolderView             `json:"view"`
	Analyze      map[string]AnalyzeView     `json:"analyze"`
	BiggestFiles map[string][]LargeFileView `json:"biggestFiles"`
	Drives       []DriveCardView            `json:"drives"`
	Target       DiskTargetView             `json:"target"`
	Notice       string                     `json:"notice"`
	CanAutoScan  bool                       `json:"canAutoScan"`
}

type diskNode struct {
	id         string
	name       string
	path       string
	isDir      bool
	size       *int64
	parent     *diskNode
	children   []*diskNode
	view       *AnalyzeView
	largeFiles []mole.LargeFile
	scannedAt  int64
	scanState  string
	partial    bool
	unscanned  *int64
}

// DiskSession owns the disk scan and its drill-down tree. Scan jobs run in
// the background so the frontend can show elapsed time and cancel them.
type DiskSession struct {
	mu         sync.Mutex
	rootPath   string
	analyze    AnalyzeFunc
	drive      DriveFunc
	baseCtx    context.Context
	baseCancel context.CancelFunc

	root    *diskNode
	current *diskNode
	nodes   map[string]*diskNode
	nextID  int

	scanning   bool
	kind       string
	target     *diskNode
	targetName string
	startedAt  time.Time
	cancel     context.CancelFunc
	done       chan struct{}
	errMsg     string
	cancelled  bool
	missing    bool

	// now is the clock; nil means time.Now (tests set it through DiskHub).
	now func() time.Time
}

func (s *DiskSession) nowTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// NewDiskSession creates a session rooted at rootPath (for example `C:\`).
func NewDiskSession(rootPath string, analyze AnalyzeFunc, drive DriveFunc) *DiskSession {
	if strings.TrimSpace(rootPath) == "" {
		rootPath = `C:\`
	}
	ctx, cancel := context.WithCancel(context.Background())
	root := &diskNode{id: "root", name: RootLabel(rootPath), path: rootPath, isDir: true}
	return &DiskSession{
		rootPath:   rootPath,
		analyze:    analyze,
		drive:      drive,
		baseCtx:    ctx,
		baseCancel: cancel,
		root:       root,
		current:    root,
		nodes:      map[string]*diskNode{"root": root},
	}
}

// RootLabel turns `C:\` into `C:`.
func RootLabel(path string) string {
	p := strings.TrimSpace(path)
	if len(p) >= 2 && p[1] == ':' {
		return p[:2]
	}
	p = strings.TrimRight(p, `\/`)
	if p == "" {
		return path
	}
	return p
}

// rootInfo reports the root result's scan time and whether a scan is running.
func (s *DiskSession) rootInfo() (scannedAt int64, scanning bool, hasScan bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.root.scannedAt, s.scanning, s.root.view != nil
}

// Close cancels any running scan and stops the session.
func (s *DiskSession) Close() {
	s.baseCancel()
	s.Cancel()
}

// StartScan starts a scan of the current folder (the root on first use).
// Calling it while a scan is running does nothing.
func (s *DiskSession) StartScan() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.baseCtx.Err() != nil {
		return errors.New("Burrow is closing.")
	}
	if s.scanning {
		return nil
	}
	s.startLocked(s.current, "scan")
	return nil
}

// Drill starts scanning the folder with the given entry id. Only a folder
// that is a direct child of the current view can be opened.
func (s *DiskSession) Drill(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.baseCtx.Err() != nil {
		return errors.New("Burrow is closing.")
	}
	if s.scanning {
		return errors.New("A scan is already running.")
	}
	n := s.nodes[id]
	if n == nil || n.parent != s.current {
		return errors.New("That item is no longer in this folder.")
	}
	if !n.isDir {
		return errors.New("Only folders can be opened.")
	}
	s.startLocked(n, "drill")
	return nil
}

// Back moves the view to the parent folder. The parent keeps its last result.
func (s *DiskSession) Back() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scanning {
		return errors.New("Cancel the scan before going back.")
	}
	if s.current == nil || s.current.parent == nil {
		return nil
	}
	s.current = s.current.parent
	return nil
}

// Cancel stops the running scan (killing the mo process tree through the
// context) and waits for it to finish.
func (s *DiskSession) Cancel() {
	s.mu.Lock()
	if !s.scanning || s.cancel == nil {
		s.mu.Unlock()
		return
	}
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

func (s *DiskSession) startLocked(target *diskNode, kind string) {
	ctx, cancel := context.WithCancel(s.baseCtx)
	done := make(chan struct{})
	s.scanning = true
	s.kind = kind
	s.target = target
	s.targetName = target.name
	s.startedAt = s.nowTime()
	s.cancel = cancel
	s.done = done
	s.errMsg = ""
	s.cancelled = false
	s.missing = false
	go s.runScan(ctx, cancel, target, done)
}

func (s *DiskSession) runScan(ctx context.Context, cancel context.CancelFunc, target *diskNode, done chan struct{}) {
	res, err := s.analyze(ctx, target.path)
	s.mu.Lock()
	if err != nil {
		s.scanning = false
		if errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
			s.cancelled = true
		} else {
			s.errMsg = err.Error()
			s.missing = errors.Is(err, mole.ErrNotInstalled)
		}
		s.mu.Unlock()
		cancel()
		close(done)
		return
	}
	if ctx.Err() != nil {
		s.scanning = false
		s.cancelled = true
		s.mu.Unlock()
		cancel()
		close(done)
		return
	}
	s.attachLocked(target, res, s.nowTime().UnixMilli())
	s.current = target
	s.scanning = false
	s.mu.Unlock()
	cancel()
	close(done)
}

func (s *DiskSession) removeSubtreeLocked(n *diskNode) {
	delete(s.nodes, n.id)
	for _, c := range n.children {
		s.removeSubtreeLocked(c)
	}
	n.children = nil
}

func (s *DiskSession) attachLocked(target *diskNode, res mole.AnalyzeResult, scannedAt int64) {
	for _, c := range target.children {
		s.removeSubtreeLocked(c)
	}
	target.children = nil

	scanState := mole.Unknown
	if res.ScanStatus.OK && strings.TrimSpace(res.ScanStatus.Value) != "" {
		scanState = res.ScanStatus.Value
	}
	entries := make([]AnalyzeEntryView, 0)
	var sumKnown int64
	knownAny := false
	if res.Entries.OK {
		for _, e := range res.Entries.Value {
			name := mole.Unknown
			if e.Name.OK && strings.TrimSpace(e.Name.Value) != "" {
				name = e.Name.Value
			}
			entryPath := ""
			if e.Path.OK {
				entryPath = e.Path.Value
			} else {
				entryPath = joinPath(target.path, name)
			}
			var size *int64
			if e.Size.OK {
				v := e.Size.Value
				size = &v
				sumKnown += v
				knownAny = true
			}
			isDir := e.IsDir.OK && e.IsDir.Value
			es := mole.Unknown
			if e.ScanStatus.OK && strings.TrimSpace(e.ScanStatus.Value) != "" {
				es = e.ScanStatus.Value
			}
			s.nextID++
			id := fmt.Sprintf("e%d", s.nextID)
			n := &diskNode{id: id, name: name, path: entryPath, isDir: isDir, size: size, parent: target}
			target.children = append(target.children, n)
			s.nodes[id] = n
			entries = append(entries, AnalyzeEntryView{
				ID: id, Name: name, Path: entryPath, Size: size, IsDir: isDir, ScanStatus: es,
			})
		}
	}

	var total *int64
	if res.TotalSize.OK {
		v := res.TotalSize.Value
		total = &v
	}
	target.largeFiles = nil
	if res.LargeFiles.OK {
		target.largeFiles = append([]mole.LargeFile{}, res.LargeFiles.Value...)
	}
	target.view = &AnalyzeView{ScanStatus: scanState, Path: target.path, Entries: entries, TotalSize: total}
	target.scannedAt = scannedAt
	target.scanState = scanState
	target.partial = scanState == mole.ScanPartial
	target.unscanned = nil
	if target.partial {
		var scanned int64
		ok := false
		if total != nil {
			scanned, ok = *total, true
		} else if knownAny {
			scanned, ok = sumKnown, true
		}
		if ok {
			if used, usedOK := s.usedBytesLocked(target); usedOK {
				u := used - scanned
				if u < 0 {
					u = 0
				}
				target.unscanned = &u
			}
		}
	}
}

// usedBytesLocked is the space the folder holds according to what we knew
// before scanning it: Windows' used space for the root (total minus free),
// or the folder's size in its parent's scan.
func (s *DiskSession) usedBytesLocked(target *diskNode) (int64, bool) {
	if target.parent == nil {
		if s.drive == nil {
			return 0, false
		}
		total, free, err := s.drive()
		if err != nil || total < 0 || free < 0 {
			return 0, false
		}
		used := total - free
		if used < 0 {
			used = 0
		}
		return used, true
	}
	if target.size == nil {
		return 0, false
	}
	return *target.size, true
}

// Payload returns a consistent snapshot for the frontend.
func (s *DiskSession) Payload() DiskPayload {
	s.mu.Lock()
	defer s.mu.Unlock()
	drive := s.driveViewLocked()
	scan := ScanStatusView{
		Scanning:   s.scanning,
		Kind:       s.kind,
		TargetName: s.targetName,
		Error:      s.errMsg,
		Cancelled:  s.cancelled,
		Missing:    s.missing,
	}
	if !s.startedAt.IsZero() {
		scan.StartedAt = s.startedAt.UnixMilli()
	}
	cur := s.current
	view := DiskFolderView{
		Path:       cur.path,
		Name:       cur.name,
		Entries:    []AnalyzeEntryView{},
		ScannedAt:  cur.scannedAt,
		ScanStatus: cur.scanState,
		Partial:    cur.partial,
		Unscanned:  cur.unscanned,
		CanBack:    cur.parent != nil,
		Breadcrumb: crumbsFor(cur),
	}
	analyze := map[string]AnalyzeView{}
	biggest := map[string][]LargeFileView{}
	if cur.view != nil {
		view.HasScan = true
		view.Entries = cur.view.Entries
		view.TotalSize = cur.view.TotalSize
		if view.Entries == nil {
			view.Entries = []AnalyzeEntryView{}
		}
		analyze[cur.path] = *cur.view
		for _, child := range cur.children {
			if !child.isDir {
				continue
			}
			biggest[child.id] = TopLargeFiles(cur.largeFiles, child.path, 5)
		}
	}
	return DiskPayload{Drive: drive, Scan: scan, View: view, Analyze: analyze, BiggestFiles: biggest}
}

// TopLargeFiles returns up to limit of Mole's large_files whose paths are
// inside folderPath, largest first. Files outside the folder are ignored.
func TopLargeFiles(files []mole.LargeFile, folderPath string, limit int) []LargeFileView {
	out := []LargeFileView{}
	if limit <= 0 {
		return out
	}
	type item struct {
		view  LargeFileView
		bytes int64
		has   bool
	}
	items := make([]item, 0, len(files))
	for _, f := range files {
		if !f.Path.OK || !PathInsideFolder(f.Path.Value, folderPath) {
			continue
		}
		name := mole.Unknown
		if f.Name.OK && f.Name.Value != "" {
			name = f.Name.Value
		}
		v := LargeFileView{Name: name}
		it := item{view: v}
		if f.Size.OK {
			s := f.Size.Value
			v.Size = &s
			it.view = v
			it.bytes = s
			it.has = true
		}
		items = append(items, it)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].has != items[j].has {
			return items[i].has
		}
		if items[i].bytes != items[j].bytes {
			return items[i].bytes > items[j].bytes
		}
		return items[i].view.Name < items[j].view.Name
	})
	for i := 0; i < len(items) && i < limit; i++ {
		out = append(out, items[i].view)
	}
	return out
}

// PathInsideFolder reports whether filePath is a descendant of folderPath.
// Windows paths are compared case-insensitively and either slash is accepted.
func PathInsideFolder(filePath, folderPath string) bool {
	file := normalizePath(filePath)
	folder := normalizePath(folderPath)
	if file == "" || folder == "" {
		return false
	}
	if strings.HasSuffix(folder, "/") {
		folder = strings.TrimSuffix(folder, "/")
	}
	if file == folder {
		return false
	}
	return strings.HasPrefix(file, folder+"/")
}

func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.ToLower(p)
	return p
}

func (s *DiskSession) driveViewLocked() DriveView {
	dv := DriveView{Path: s.rootPath}
	if s.drive == nil {
		dv.Error = "Drive information is not available."
		return dv
	}
	total, free, err := s.drive()
	if err != nil {
		dv.Error = err.Error()
		return dv
	}
	if total >= 0 {
		t := total
		dv.Total = &t
	}
	if free >= 0 {
		f := free
		dv.Free = &f
	}
	return dv
}

func crumbsFor(n *diskNode) []Crumb {
	var chain []Crumb
	for cur := n; cur != nil; cur = cur.parent {
		chain = append(chain, Crumb{ID: cur.id, Name: cur.name})
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	if chain == nil {
		return []Crumb{}
	}
	return chain
}

func joinPath(dir, name string) string {
	if dir == "" {
		return name
	}
	if strings.HasSuffix(dir, `\`) || strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + `\` + name
}
