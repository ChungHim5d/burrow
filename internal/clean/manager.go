// Package clean drives Burrow's real Clean flow: fresh dry-run preview,
// confirm, single real `mo clean` with no flags, honest progress and result,
// an interruption marker, and the Keep (whitelist) operations.
package clean

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"Burrow/internal/appview"
	"Burrow/internal/mole"
	"Burrow/internal/whitelist"
)

// Client is the small seam to Mole used by the Clean flow.
type Client interface {
	CleanDryRun(ctx context.Context) (mole.CleanResult, error)
	CleanReal(onStart func(pid int), onLine func(line string)) mole.CleanRealResult
	CleanRunning() bool
}

// Config wires the Clean flow. Paths and side effects are injectable so tests
// can point everything inside a sandbox.
type Config struct {
	Client        Client
	WhitelistPath string
	DataDir       string // %APPDATA%\Burrow
	WindowsDrive  string // e.g. "C"
	Now           func() time.Time
	FreeSpace     func(root string) (freeBytes int64, err error)
	FixedDrive    func(letter string) bool
	ResolvePath   func(path string) (string, error)
	ProcessAlive  func(pid int) bool
	// ProcessInfo returns the image path and start time of a live process.
	// Default is DefaultProcessInfo.
	ProcessInfo func(pid int) (ProcessInfo, error)
	// MoBusy reports another mo-affecting action in progress (e.g. an update).
	MoBusy func() (message string, busy bool)
	// MoPath returns the mo.exe path this app uses (legacy marker check).
	MoPath     func() (string, error)
	PreviewTTL time.Duration
	// Guard, when set (tests), is called before every filesystem side effect
	// of the Clean flow and must abort on paths outside the sandbox.
	Guard func(op, path string) error
}

// MaxSectionKeepPaths is the most paths KeepSection will write at once.
const MaxSectionKeepPaths = 20

// Phases reported in StateView.
const (
	PhaseIdle      = "idle"
	PhasePreparing = "preparing"
	PhaseReady     = "ready"
	PhaseRunning   = "running"
	PhaseDone      = "done"
)

// ItemView is one detail line in a preview section, with its Keep state.
type ItemView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Bytes        *int64 `json:"bytes"`
	AtLeast      bool   `json:"atLeast"`
	Count        *int   `json:"count"`
	CountAtLeast bool   `json:"countAtLeast"`
	PathCount    int    `json:"pathCount"`
	CanKeep      bool   `json:"canKeep"`
	KeepReason   string `json:"keepReason,omitempty"`
}

// SectionView is one preview section.
type SectionView struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Note           string     `json:"note"`
	Bytes          *int64     `json:"bytes"`
	AtLeast        bool       `json:"atLeast"`
	Count          *int       `json:"count"`
	CountAtLeast   bool       `json:"countAtLeast"`
	PathCount      int        `json:"pathCount"`
	CanKeepSection bool       `json:"canKeepSection"`
	KeepReason     string     `json:"keepReason,omitempty"`
	Items          []ItemView `json:"items"`
}

// PreviewView is a fresh dry-run preview.
type PreviewView struct {
	ID           string        `json:"id"`
	CreatedAt    string        `json:"createdAt"`
	ExpiresAt    string        `json:"expiresAt"`
	TotalBytes   *int64        `json:"totalBytes"`
	TotalAtLeast bool          `json:"totalAtLeast"`
	TotalText    string        `json:"totalText"`
	Potential    string        `json:"potential"` // Mole's Potential space text, if printed
	ItemCount    *int          `json:"itemCount"`
	Places       int           `json:"places"`
	Sections     []SectionView `json:"sections"`
}

// RunView is the live/final state of a real clean.
type RunView struct {
	Status       string   `json:"status"` // running, ok, failed
	StartedAt    string   `json:"startedAt"`
	ElapsedMs    int64    `json:"elapsedMs"`
	PID          int      `json:"pid"`
	Places       []string `json:"places"` // only lines Mole's own output reported
	FreedBytes   *int64   `json:"freedBytes"`
	FreedSource  string   `json:"freedSource"` // mole, windows, or empty (unknown)
	FreedText    string   `json:"freedText"`
	SummaryText  string   `json:"summaryText"`
	ItemsCleaned *int     `json:"itemsCleaned"`
	ErrorLines   int      `json:"errorLines"`
	Error        string   `json:"error"`
	ExitCode     *int     `json:"exitCode,omitempty"`
}

// InterruptedView explains a clean marker left behind by an ended process.
type InterruptedView struct {
	StartTime string `json:"startTime"`
	Message   string `json:"message"`
}

// StateView is everything the Clean screen polls.
type StateView struct {
	Phase       string           `json:"phase"`
	Preview     *PreviewView     `json:"preview"`
	Run         *RunView         `json:"run"`
	Interrupted *InterruptedView `json:"interrupted"`
	Message     string           `json:"message,omitempty"`
}

// KeepOutcome is returned by KeepItem, KeepSection and UndoKeep.
type KeepOutcome struct {
	Added         []string           `json:"added"`
	AlreadyInList []string           `json:"alreadyInList"`
	Backup        string             `json:"backup"`
	Message       string             `json:"message"`
	Kept          whitelist.KeptList `json:"kept"`
}

type previewState struct {
	view         PreviewView
	created      time.Time
	expires      time.Time
	fp           whitelistFingerprint
	itemPaths    map[string][]string
	sectionPaths map[string][]string
	itemNames    map[string]string
	sectionNames map[string]string
}

type markerFile struct {
	State        string `json:"state"` // running or done
	StartTime    string `json:"startTime"`
	PID          int    `json:"pid"`
	ImagePath    string `json:"imagePath,omitempty"`
	ProcessStart string `json:"processStart,omitempty"`
}

const stillRunningMsg = "A clean may still be running. Wait for it to finish before cleaning again."

// whitelistFingerprint captures the protected list exactly as Mole will read
// it so ConfirmClean can tell if it changed after the preview.
type whitelistFingerprint struct {
	Exists bool
	Size   int64
	SHA256 string
	Err    string
}

type earlierState struct {
	marker markerFile
	// refreshed is true when the marker was found by a re-read after this
	// manager started (another Burrow instance wrote it).
	refreshed bool
}

// Manager owns the Clean flow for one app instance.
type Manager struct {
	cfg   Config
	now   func() time.Time
	ttl   time.Duration
	alive func(pid int) bool
	store *whitelist.Store

	flowMu   sync.Mutex
	mu       sync.Mutex
	phase    string
	prev     *previewState
	run      *RunView
	runAt    time.Time
	inter    *InterruptedView
	msg      string
	earlier  *earlierState
	procInfo func(pid int) (ProcessInfo, error)
	runLk    *runLock // OS-level lock held for the whole real run
}

// New creates a Manager. If DataDir holds a stale "running" marker (Burrow
// ended while Mole was cleaning), Interrupted() reports it until acknowledged.
func New(cfg Config) *Manager {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.PreviewTTL <= 0 {
		cfg.PreviewTTL = 5 * time.Minute
	}
	if cfg.ProcessAlive == nil {
		cfg.ProcessAlive = mole.ProcessAlive
	}
	if cfg.FixedDrive == nil {
		cfg.FixedDrive = whitelist.DefaultFixedDrive
	}
	if cfg.ResolvePath == nil {
		cfg.ResolvePath = whitelist.DefaultResolve
	}
	if cfg.ProcessInfo == nil {
		cfg.ProcessInfo = DefaultProcessInfo
	}
	m := &Manager{
		cfg:      cfg,
		now:      cfg.Now,
		ttl:      cfg.PreviewTTL,
		alive:    cfg.ProcessAlive,
		phase:    PhaseIdle,
		procInfo: cfg.ProcessInfo,
	}
	m.store = &whitelist.Store{
		File:      cfg.WhitelistPath,
		BackupDir: filepath.Join(cfg.DataDir, "backups"),
		KeptPath:  filepath.Join(cfg.DataDir, "kept.json"),
		Now:       cfg.Now,
		ValidateOpts: whitelist.ValidateOptions{
			FixedDrive: cfg.FixedDrive,
			Resolve:    cfg.ResolvePath,
		},
		Guard: cfg.Guard,
	}
	m.loadMarker()
	return m
}

func (m *Manager) markerPath() string {
	return filepath.Join(m.cfg.DataDir, "clean-run.json")
}

// lockPath is the file held exclusively while a real clean runs, so no other
// manager or Burrow process can start one at the same time.
func (m *Manager) lockPath() string {
	return filepath.Join(m.cfg.DataDir, "clean-run.lock")
}

// acquireRun takes the OS-level run lock. held is true when another manager
// or process holds it.
func (m *Manager) acquireRun() (lk *runLock, held bool, err error) {
	if m.cfg.DataDir == "" {
		return nil, false, errors.New("Burrow's data folder is not set.")
	}
	if err := m.guard("mkdir", m.cfg.DataDir); err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(m.cfg.DataDir, 0o755); err != nil {
		return nil, false, err
	}
	p := m.lockPath()
	if err := m.guard("write", p); err != nil {
		return nil, false, err
	}
	lk, err = acquireRunLock(p)
	if errors.Is(err, errRunLockHeld) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return lk, false, nil
}

// refreshMarker re-reads the marker so a clean started by another Burrow
// instance after this manager was created still blocks a new one. The own
// run is skipped (its marker is this manager's).
func (m *Manager) refreshMarker() {
	if m.cfg.DataDir == "" {
		return
	}
	m.mu.Lock()
	own := m.phase == PhaseRunning || m.runLk != nil
	m.mu.Unlock()
	if own {
		return
	}
	p := m.markerPath()
	if err := m.guard("read", p); err != nil {
		return
	}
	var mk markerFile
	data, err := os.ReadFile(p)
	live := err == nil && json.Unmarshal(data, &mk) == nil && mk.State == "running" && m.markerStillRunning(mk)
	m.mu.Lock()
	defer m.mu.Unlock()
	if live {
		if m.earlier == nil || m.earlier.marker != mk {
			m.earlier = &earlierState{marker: mk, refreshed: true}
		}
		return
	}
	// Another instance's run ended (or its marker went away): no notice here,
	// that instance reports its own result.
	if m.earlier != nil && m.earlier.refreshed {
		m.earlier = nil
		if m.msg == stillRunningMsg {
			m.msg = ""
		}
	}
}

func (m *Manager) guard(op, p string) error {
	if m.cfg.Guard == nil {
		return nil
	}
	return m.cfg.Guard(op, p)
}

func (m *Manager) loadMarker() {
	if m.cfg.DataDir == "" {
		return
	}
	p := m.markerPath()
	if err := m.guard("read", p); err != nil {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		// An unreadable marker cannot prove the last clean finished.
		m.inter = interruptedOrUnknown()
		return
	}
	var mk markerFile
	if err := json.Unmarshal(data, &mk); err != nil {
		m.inter = interruptedOrUnknown()
		return
	}
	switch mk.State {
	case "done":
		return
	case "running":
		if m.markerStillRunning(mk) {
			m.earlier = &earlierState{marker: mk}
			m.msg = stillRunningMsg
			return
		}
		m.inter = interruptedView(mk.StartTime)
	default:
		m.inter = interruptedOrUnknown()
	}
}

func interruptedView(start string) *InterruptedView {
	return &InterruptedView{
		StartTime: start,
		Message:   "Clean was interrupted before it finished. Some files may have been removed. Check what is left, then preview again before cleaning.",
	}
}

func interruptedOrUnknown() *InterruptedView {
	return &InterruptedView{
		Message: "Interrupted or unknown: a clean may have been running when Burrow last closed. Some files may have been removed. Check what is left, then preview again before cleaning.",
	}
}

// markerStillRunning verifies the marker PID is alive AND is the same program
// with the same start time; a reused PID belonging to another program is stale.
func (m *Manager) markerStillRunning(mk markerFile) bool {
	if mk.PID <= 0 {
		return false
	}
	info, err := m.procInfo(mk.PID)
	if err != nil {
		return false
	}
	if mk.ImagePath != "" {
		if !strings.EqualFold(filepath.Clean(info.ImagePath), filepath.Clean(mk.ImagePath)) {
			return false
		}
	} else if m.cfg.MoPath != nil {
		if p, perr := m.cfg.MoPath(); perr == nil && p != "" {
			if !strings.EqualFold(filepath.Clean(info.ImagePath), filepath.Clean(p)) {
				return false
			}
		}
	}
	if mk.ProcessStart != "" {
		if info.StartTime.UTC().Format(time.RFC3339Nano) != mk.ProcessStart {
			return false
		}
	}
	return true
}

// blockedByEarlier reports whether an earlier mo clean is still running
// (from the marker or this client), refreshing a stale marker to an
// interruption notice when its process has ended.
func (m *Manager) blockedByEarlier() bool {
	m.refreshMarker()
	m.mu.Lock()
	earlier := m.earlier
	m.mu.Unlock()
	if earlier != nil {
		if m.markerStillRunning(earlier.marker) {
			m.mu.Lock()
			m.msg = stillRunningMsg
			m.mu.Unlock()
			return true
		}
		m.mu.Lock()
		if m.earlier != nil && m.earlier.marker.PID == earlier.marker.PID {
			m.earlier = nil
			if m.inter == nil {
				m.inter = interruptedView(earlier.marker.StartTime)
			}
			if m.msg == stillRunningMsg {
				m.msg = ""
			}
		}
		m.mu.Unlock()
	}
	if m.cfg.Client != nil && m.cfg.Client.CleanRunning() {
		m.mu.Lock()
		m.msg = stillRunningMsg
		m.mu.Unlock()
		return true
	}
	return false
}

func (m *Manager) whitelistFingerprint() whitelistFingerprint {
	p := m.cfg.WhitelistPath
	if p == "" {
		return whitelistFingerprint{Err: "no path"}
	}
	if err := m.guard("read", p); err != nil {
		return whitelistFingerprint{Err: "guard"}
	}
	data, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return whitelistFingerprint{}
		}
		return whitelistFingerprint{Err: "unreadable"}
	}
	sum := sha256.Sum256(data)
	return whitelistFingerprint{Exists: true, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
}

func (m *Manager) writeMarker(mk markerFile) error {
	if m.cfg.DataDir == "" {
		return errors.New("Burrow's data folder is not set.")
	}
	if err := m.guard("mkdir", m.cfg.DataDir); err != nil {
		return err
	}
	if err := os.MkdirAll(m.cfg.DataDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(mk, "", "  ")
	if err != nil {
		return err
	}
	p := m.markerPath()
	tmp := p + ".tmp"
	if err := m.guard("write", tmp); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := m.guard("rename", tmp); err != nil {
		return err
	}
	if err := m.guard("rename", p); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Interrupted returns the one-time interruption notice, if any.
func (m *Manager) Interrupted() *InterruptedView {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inter == nil {
		return nil
	}
	c := *m.inter
	return &c
}

// AckInterrupted clears the interruption notice and removes the marker.
func (m *Manager) AckInterrupted() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inter == nil {
		return nil
	}
	p := m.markerPath()
	if err := m.guard("remove", p); err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("The interrupted clean notice could not be cleared.")
	}
	m.inter = nil
	return nil
}

// Running reports whether a real clean is running.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.phase == PhaseRunning
}

// NoteCloseBlocked records the plain message shown when closing is blocked.
func (m *Manager) NoteCloseBlocked() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.msg = "Clean is still running. Burrow will stay open until it finishes."
	return m.msg
}

// GetState returns the current phase, preview, run and interruption notice.
func (m *Manager) GetState() StateView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked()
}

func (m *Manager) stateLocked() StateView {
	st := StateView{Phase: m.phase, Message: m.msg}
	if m.prev != nil {
		v := m.prev.view
		st.Preview = &v
	}
	if m.run != nil {
		r := *m.run
		r.Places = append([]string{}, m.run.Places...)
		if m.phase == PhaseRunning {
			r.ElapsedMs = m.now().Sub(m.runAt).Milliseconds()
		}
		st.Run = &r
	}
	if m.inter != nil {
		c := *m.inter
		st.Interrupted = &c
	}
	return st
}

// runningStateLocked returns a state view when a real clean is in progress.
func (m *Manager) runningLocked() bool {
	return m.phase == PhaseRunning || m.phase == PhasePreparing
}

// PrepareClean runs a fresh mo clean --dry-run and returns the preview.
// A second call while preparing or while a real clean runs is refused.
func (m *Manager) PrepareClean(ctx context.Context) (StateView, error) {
	// An earlier clean whose process is still alive blocks a new preview.
	if m.blockedByEarlier() {
		return m.GetState(), errors.New(stillRunningMsg)
	}
	// Refuse immediately (without waiting) when another preview or a real
	// clean is already under way, so a double click starts only one command.
	m.mu.Lock()
	if m.phase == PhaseRunning {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("A clean is already running. Wait for it to finish.")
	}
	if m.phase == PhasePreparing {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("A clean preview is already being prepared.")
	}
	m.mu.Unlock()
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	if m.blockedByEarlier() {
		return m.GetState(), errors.New(stillRunningMsg)
	}
	// Another manager or Burrow process holding the run lock is cleaning.
	if m.cfg.DataDir != "" {
		if lk, held, err := m.acquireRun(); held {
			m.noteStillRunning()
			return m.GetState(), errors.New(stillRunningMsg)
		} else if err == nil {
			lk.release()
		}
	}

	m.mu.Lock()
	if m.phase == PhaseRunning {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("A clean is already running. Wait for it to finish.")
	}
	if m.phase == PhasePreparing {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("A clean preview is already being prepared.")
	}
	m.phase = PhasePreparing
	m.msg = ""
	m.mu.Unlock()

	fpBefore := m.whitelistFingerprint()
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := m.cfg.Client.CleanDryRun(ctx)
	if err != nil {
		m.mu.Lock()
		m.phase = PhaseIdle
		m.prev = nil
		st := m.stateLocked()
		m.mu.Unlock()
		if errors.Is(err, mole.ErrNotInstalled) {
			return st, errors.New("Mole is not installed.")
		}
		return st, err
	}
	now := m.now()
	id, err := randomID("p-")
	if err != nil {
		m.mu.Lock()
		m.phase = PhaseIdle
		m.prev = nil
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("The preview could not be started. Preview again.")
	}
	// The protected list must not change while the preview is prepared.
	if m.whitelistFingerprint() != fpBefore {
		m.mu.Lock()
		m.phase = PhaseIdle
		m.prev = nil
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("Mole's protected list changed while the preview was being prepared. Preview again before running Clean.")
	}
	ps := buildPreview(res, id, now, now.Add(m.ttl))
	ps.fp = fpBefore
	m.mu.Lock()
	m.prev = ps
	m.phase = PhaseReady
	st := m.stateLocked()
	m.mu.Unlock()
	return st, nil
}

func randomID(prefix string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

var categoryNotes = map[string]string{
	"User essentials":    "Temporary files, crash reports and old logs",
	"Browser caches":     "Cached pages and files browsers rebuild on demand",
	"Application caches": "Caches apps rebuild the next time they need them",
	"Applications":       "Leftovers from apps and their updates",
	"Developer tools":    "Caches and old versions from developer tools",
	"System cleanup":     "Old system and update leftovers",
}

// buildPreview turns a fresh dry-run into a preview, attaching the exact
// paths from clean-list.txt to each section (by name) and detail line (by
// description title).
func buildPreview(res mole.CleanResult, id string, created, expires time.Time) *previewState {
	ps := &previewState{
		created:      created,
		expires:      expires,
		itemPaths:    map[string][]string{},
		sectionPaths: map[string][]string{},
		itemNames:    map[string]string{},
		sectionNames: map[string]string{},
	}
	byTitle := map[string][]string{}
	for _, cat := range res.Categories {
		key := strings.ToLower(strings.TrimSpace(cat.Title))
		for _, p := range cat.Paths {
			p = strings.TrimSpace(p)
			if p != "" {
				byTitle[key] = append(byTitle[key], p)
			}
		}
	}
	conv := appview.ConvertClean(res)

	// Total: Mole's Potential space; "At least" when any size is unknown.
	unknown := false
	var knownSum int64
	knownCountSum := 0
	anyCount := false
	for _, sec := range res.Sections {
		for _, ln := range sec.Lines {
			if ln.Bytes.OK {
				knownSum += ln.Bytes.Value
			} else {
				unknown = true
			}
			if ln.ItemCount.OK {
				knownCountSum += ln.ItemCount.Value
				anyCount = true
			}
		}
	}
	atLeast := unknown
	var total *int64
	if res.PotentialBytes.OK {
		v := res.PotentialBytes.Value
		total = &v
	} else if knownSum > 0 {
		v := knownSum
		total = &v
		atLeast = true
	}
	view := PreviewView{
		ID:           id,
		CreatedAt:    created.Format(time.RFC3339),
		ExpiresAt:    expires.Format(time.RFC3339),
		TotalBytes:   total,
		TotalAtLeast: atLeast && total != nil,
		Sections:     make([]SectionView, 0, len(conv.Items)),
	}
	if total == nil {
		view.TotalText = "Unknown"
	} else {
		view.TotalText = formatBytes(*total)
		if view.TotalAtLeast {
			view.TotalText = "At least " + view.TotalText
		}
	}
	if res.PotentialSpace.OK {
		view.Potential = res.PotentialSpace.Value
	}
	if res.ItemCount.OK {
		v := res.ItemCount.Value
		view.ItemCount = &v
	} else if anyCount && knownCountSum > 0 {
		v := knownCountSum
		view.ItemCount = &v
	}
	view.Places = len(conv.Items)

	for si, it := range conv.Items {
		secID := fmt.Sprintf("sec-%d", si)
		sv := SectionView{
			ID:           secID,
			Name:         it.Name,
			Note:         it.Note,
			Bytes:        it.Bytes,
			AtLeast:      it.AtLeast,
			Count:        it.Count,
			CountAtLeast: it.CountAtLeast,
			Items:        make([]ItemView, 0, len(it.Files)),
		}
		if desc, ok := categoryNotes[it.Name]; ok {
			sv.Note = desc
		}
		ps.sectionNames[secID] = it.Name
		var secPaths []string
		seenSec := map[string]bool{}
		for fi, f := range it.Files {
			itemID := fmt.Sprintf("item-%d-%d", si, fi)
			paths := byTitle[strings.ToLower(strings.TrimSpace(f.Name))]
			ps.itemPaths[itemID] = append([]string{}, paths...)
			ps.itemNames[itemID] = f.Name
			iv := ItemView{
				ID:           itemID,
				Name:         f.Name,
				Bytes:        f.Bytes,
				AtLeast:      f.AtLeast,
				Count:        f.Count,
				CountAtLeast: f.CountAtLeast,
				PathCount:    len(paths),
				CanKeep:      len(paths) > 0,
			}
			if len(paths) == 0 {
				iv.KeepReason = "Can't be kept here"
			}
			for _, p := range paths {
				key := strings.ToLower(p)
				if !seenSec[key] {
					seenSec[key] = true
					secPaths = append(secPaths, p)
				}
			}
			sv.Items = append(sv.Items, iv)
		}
		ps.sectionPaths[secID] = secPaths
		sv.PathCount = len(secPaths)
		if len(secPaths) == 0 {
			sv.KeepReason = "Can't be kept here"
		} else if len(secPaths) > MaxSectionKeepPaths {
			sv.KeepReason = fmt.Sprintf("This section has more than %d paths, so it can't be kept at once.", MaxSectionKeepPaths)
		} else {
			sv.CanKeepSection = true
		}
		view.Sections = append(view.Sections, sv)
	}
	ps.view = view
	return ps
}

// ConfirmClean is the only way to start a real clean. previewID must be the
// latest, unexpired preview from this app instance, otherwise it refuses.
func (m *Manager) ConfirmClean(previewID string) (StateView, error) {
	if m.blockedByEarlier() {
		return m.GetState(), errors.New(stillRunningMsg)
	}
	m.mu.Lock()
	switch m.phase {
	case PhasePreparing:
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("The preview is still being prepared. Wait for it to finish.")
	case PhaseRunning:
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("A clean is already running.")
	}
	m.mu.Unlock()
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	if m.blockedByEarlier() {
		return m.GetState(), errors.New(stillRunningMsg)
	}
	if m.cfg.MoBusy != nil {
		if msg, busy := m.cfg.MoBusy(); busy {
			if msg == "" {
				msg = "Mole is busy. Wait for it to finish before running Clean."
			}
			return m.GetState(), errors.New(msg)
		}
	}
	// Hold the OS-level run lock from here until the real run ends; if another
	// manager or Burrow process holds it, a clean may still be running.
	lk, held, lerr := m.acquireRun()
	if held {
		m.noteStillRunning()
		return m.GetState(), errors.New(stillRunningMsg)
	}
	if lerr != nil {
		return m.GetState(), errors.New("Burrow could not record the clean state, so nothing was started.")
	}
	started := false
	defer func() {
		if !started {
			lk.release()
		}
	}()
	// Re-check under the lock: a marker written by another instance whose mo
	// is still alive (even if that Burrow has ended) also blocks.
	if m.blockedByEarlier() {
		return m.GetState(), errors.New(stillRunningMsg)
	}

	now := m.now()
	m.mu.Lock()
	switch m.phase {
	case PhasePreparing:
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("The preview is still being prepared. Wait for it to finish.")
	case PhaseRunning:
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("A clean is already running.")
	}
	if m.phase != PhaseReady || m.prev == nil || previewID == "" || m.prev.view.ID != previewID {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("Please preview again before running Clean.")
	}
	if now.After(m.prev.expires) {
		m.prev = nil
		m.phase = PhaseIdle
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("That preview has expired. Preview again before running Clean.")
	}
	// Any outside change to Mole's protected list since the preview means the
	// preview no longer shows what Mole will clean: refuse and require a fresh
	// preview.
	if m.whitelistFingerprint() != m.prev.fp {
		m.prev = nil
		m.phase = PhaseIdle
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("Mole's protected list changed since the preview. Preview again before running Clean.")
	}
	ps := m.prev
	startTime := now.Format(time.RFC3339)
	m.prev = nil
	m.runLk = lk
	m.phase = PhaseRunning
	m.msg = ""
	m.runAt = now
	m.run = &RunView{
		Status:    "running",
		StartedAt: startTime,
		Places:    []string{},
		FreedText: "Unknown",
	}
	m.mu.Unlock()

	// Write the marker before Mole starts.
	if err := m.writeMarker(markerFile{State: "running", StartTime: startTime, PID: 0}); err != nil {
		m.mu.Lock()
		m.prev = ps
		m.phase = PhaseReady
		m.run = nil
		m.runLk = nil
		st := m.stateLocked()
		m.mu.Unlock()
		return st, errors.New("Burrow could not record the clean state, so nothing was started.")
	}

	started = true
	go m.executeReal(ps, startTime)
	m.mu.Lock()
	st := m.stateLocked()
	m.mu.Unlock()
	return st, nil
}

func (m *Manager) measureFree() (int64, bool) {
	if m.cfg.FreeSpace == nil {
		return 0, false
	}
	root := strings.TrimSpace(m.cfg.WindowsDrive)
	if root == "" {
		return 0, false
	}
	if len(root) == 1 {
		root += `:\`
	}
	free, err := m.cfg.FreeSpace(root)
	if err != nil || free < 0 {
		return 0, false
	}
	return free, true
}

func (m *Manager) executeReal(ps *previewState, startTime string) {
	before, beforeOK := m.measureFree()
	runningMarker := markerFile{State: "running", StartTime: startTime}
	res := m.cfg.Client.CleanReal(
		func(pid int) {
			m.mu.Lock()
			if m.run != nil {
				m.run.PID = pid
			}
			m.mu.Unlock()
			runningMarker.PID = pid
			if info, err := m.procInfo(pid); err == nil {
				runningMarker.ImagePath = info.ImagePath
				runningMarker.ProcessStart = info.StartTime.UTC().Format(time.RFC3339Nano)
			}
			_ = m.writeMarker(runningMarker)
		},
		func(line string) {
			// Only places Mole's own result lines report; never invented.
			parsed := mole.ParseCleanReal(line)
			if len(parsed.Items) == 0 {
				return
			}
			m.mu.Lock()
			if m.run != nil {
				for _, it := range parsed.Items {
					m.run.Places = append(m.run.Places, it.Raw)
				}
			}
			m.mu.Unlock()
		},
	)
	after, afterOK := m.measureFree()
	summary := mole.ParseCleanReal(res.Output)

	m.mu.Lock()
	base := *m.run
	m.mu.Unlock()
	final := base
	final.Places = append([]string{}, base.Places...)
	if final.Places == nil {
		final.Places = []string{}
	}
	elapsed := res.FinishedAt.Sub(res.StartedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	final.ElapsedMs = elapsed.Milliseconds()
	final.ErrorLines = summary.ErrorLines
	final.SummaryText = summary.RemovedRaw
	final.FreedBytes = nil
	final.FreedSource = ""
	final.FreedText = "Unknown"

	switch {
	case summary.RemovedLineFound && summary.RemovedBytes.OK:
		v := summary.RemovedBytes.Value
		final.FreedBytes = &v
		final.FreedSource = "mole"
		final.FreedText = "Mole reported: " + summary.RemovedRaw
		if summary.RemovedItems.OK {
			n := summary.RemovedItems.Value
			final.ItemsCleaned = &n
		}
	case summary.RemovedLineFound && !summary.RemovedBytes.OK:
		// Mole printed a Removed line whose size could not be read: Unknown.
	case summary.NothingFound:
		var zero int64
		final.FreedBytes = &zero
		final.FreedSource = "mole"
		final.FreedText = "Mole reported: " + summary.Note
		var zeroItems int
		if summary.RemovedItems.OK {
			zeroItems = summary.RemovedItems.Value
		}
		final.ItemsCleaned = &zeroItems
	case beforeOK && afterOK && after > before:
		delta := after - before
		final.FreedBytes = &delta
		final.FreedSource = "windows"
		final.FreedText = "Windows reports about " + formatBytes(delta) + " more free space"
	}

	final.Error = ""
	if res.Err != nil {
		final.Status = "failed"
		final.Error = "Mole could not start or finish cleaning. Nothing may have been cleaned."
	} else {
		code := res.ExitCode
		final.ExitCode = &code
		if res.ExitCode != 0 {
			final.Status = "failed"
			msg := "Clean did not finish cleanly. Some items may not have been removed."
			if summary.ErrorLines == 1 {
				msg += " Mole reported 1 error line."
			} else if summary.ErrorLines > 1 {
				msg += fmt.Sprintf(" Mole reported %d error lines.", summary.ErrorLines)
			}
			final.Error = msg
		} else {
			final.Status = "ok"
		}
	}

	runningMarker.State = "done"
	runningMarker.PID = final.PID
	_ = m.writeMarker(runningMarker)

	m.mu.Lock()
	m.run = &final
	m.phase = PhaseDone
	m.msg = ""
	lk := m.runLk
	m.runLk = nil
	m.mu.Unlock()
	lk.release()
	_ = ps
}

func (m *Manager) noteStillRunning() {
	m.mu.Lock()
	m.msg = stillRunningMsg
	m.mu.Unlock()
}

// checkPreviewForKeep returns the current preview if it matches and is usable.
func (m *Manager) checkPreviewForKeep(previewID string) (*previewState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.phase == PhaseRunning {
		return nil, errors.New("A clean is running. Wait for it to finish before changing the protected list.")
	}
	if m.phase == PhasePreparing {
		return nil, errors.New("A preview is being prepared. Wait for it to finish.")
	}
	if m.phase != PhaseReady || m.prev == nil || previewID == "" || m.prev.view.ID != previewID {
		return nil, errors.New("Please preview again before keeping items.")
	}
	if m.now().After(m.prev.expires) {
		m.prev = nil
		m.phase = PhaseIdle
		return nil, errors.New("That preview has expired. Preview again before keeping items.")
	}
	return m.prev, nil
}

func (m *Manager) invalidatePreview(ps *previewState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.prev == ps {
		m.prev = nil
		if m.phase == PhaseReady {
			m.phase = PhaseIdle
		}
	}
}

func normalizePaths(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		n := whitelist.NormalizeKeepPath(p)
		key := strings.ToLower(strings.TrimRight(n, `\`))
		if n == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, n)
	}
	return out
}

// KeepItem adds the exact paths behind one preview detail line to Mole's
// protected list, then checks a fresh dry-run no longer lists them.
func (m *Manager) KeepItem(ctx context.Context, previewID, itemID string) (KeepOutcome, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	ps, err := m.checkPreviewForKeep(previewID)
	if err != nil {
		return KeepOutcome{}, err
	}
	paths, ok := ps.itemPaths[itemID]
	if !ok {
		return KeepOutcome{}, errors.New("That item is not in the current preview. Preview again.")
	}
	if len(paths) == 0 {
		return KeepOutcome{}, errors.New("Can't be kept here")
	}
	return m.doKeep(ctx, ps, paths, ps.itemNames[itemID], previewID)
}

// KeepSection adds every path behind a preview section when it covers at most
// MaxSectionKeepPaths paths.
func (m *Manager) KeepSection(ctx context.Context, previewID, sectionID string) (KeepOutcome, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	ps, err := m.checkPreviewForKeep(previewID)
	if err != nil {
		return KeepOutcome{}, err
	}
	paths, ok := ps.sectionPaths[sectionID]
	if !ok {
		return KeepOutcome{}, errors.New("That section is not in the current preview. Preview again.")
	}
	if len(paths) == 0 {
		return KeepOutcome{}, errors.New("Can't be kept here")
	}
	if len(paths) > MaxSectionKeepPaths {
		return KeepOutcome{}, fmt.Errorf("This section has more than %d paths, so it can't be kept at once. Keep single items instead.", MaxSectionKeepPaths)
	}
	return m.doKeep(ctx, ps, paths, ps.sectionNames[sectionID], previewID)
}

func (m *Manager) doKeep(ctx context.Context, ps *previewState, rawPaths []string, label, previewID string) (KeepOutcome, error) {
	paths := normalizePaths(rawPaths)
	if len(paths) == 0 {
		return KeepOutcome{}, errors.New("Can't be kept here")
	}
	// Refuse before writing if Burrow's kept record is unreadable.
	if _, err := m.store.ReadKept(); err != nil {
		return KeepOutcome{}, err
	}
	res, err := m.store.AddKept(paths)
	if err != nil {
		return KeepOutcome{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if len(res.Added) == 0 {
		// Already in the file: verify Mole no longer lists it, change nothing.
		fresh, derr := m.cfg.Client.CleanDryRun(ctx)
		if derr != nil {
			return KeepOutcome{}, errors.New("Mole's list could not be checked, so nothing was changed.")
		}
		if still := listedPaths(fresh.Items, res.AlreadyPresent); len(still) > 0 {
			return KeepOutcome{}, errors.New("Mole still lists that path even though it is in the protected list, so nothing was changed.")
		}
		out := KeepOutcome{AlreadyInList: res.AlreadyPresent, Message: "Already in Mole's protected list."}
		out.Kept, _ = m.store.ListKept()
		return out, nil
	}
	restore := func() {
		_ = m.store.Restore(res)
	}
	fresh, derr := m.cfg.Client.CleanDryRun(ctx)
	if derr != nil {
		restore()
		return KeepOutcome{}, errors.New("Mole's list could not be checked after adding the path, so nothing was changed.")
	}
	if still := listedPaths(fresh.Items, res.Added); len(still) > 0 {
		restore()
		if len(still) == 1 {
			return KeepOutcome{}, errors.New("Mole still lists that path after adding it to the protected list, so nothing was changed.")
		}
		return KeepOutcome{}, errors.New("Mole still lists those paths after adding them to the protected list, so nothing was changed.")
	}
	if _, err := m.store.RecordKept(res.Added, res.AddedIndexes, label, previewID, res.Backup); err != nil {
		restore()
		return KeepOutcome{}, errors.New("Burrow could not save the kept item, so the protected list was put back as it was.")
	}
	// A whitelist change invalidates the old preview (the safety plan asks for
	// a fresh preview after any edit).
	m.invalidatePreview(ps)
	out := KeepOutcome{Added: res.Added, Backup: res.Backup, Message: "Kept. Mole's protected list was updated."}
	out.Kept, _ = m.store.ListKept()
	return out, nil
}

func listedPaths(items []string, added []string) []string {
	norm := func(s string) string {
		return strings.ToLower(strings.TrimRight(strings.TrimSpace(strings.ReplaceAll(s, "/", `\`)), `\`))
	}
	want := map[string]string{}
	for _, a := range added {
		want[norm(a)] = a
	}
	var still []string
	seen := map[string]bool{}
	for _, it := range items {
		k := norm(it)
		if orig, ok := want[k]; ok && !seen[k] {
			seen[k] = true
			still = append(still, orig)
		}
	}
	return still
}

// UndoKeep removes only the exact line(s) Burrow added for entryID from the
// current file, leaving the user's own lines and later edits alone.
func (m *Manager) UndoKeep(entryID string) (KeepOutcome, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	m.mu.Lock()
	if m.phase == PhaseRunning {
		m.mu.Unlock()
		return KeepOutcome{}, errors.New("A clean is running. Wait for it to finish before changing the protected list.")
	}
	if m.phase == PhasePreparing {
		m.mu.Unlock()
		return KeepOutcome{}, errors.New("A preview is being prepared. Wait for it to finish.")
	}
	m.mu.Unlock()

	entry, ok, err := m.store.FindKeptEntry(entryID)
	if err != nil {
		return KeepOutcome{}, err
	}
	if !ok {
		return KeepOutcome{}, errors.New("That kept item is no longer in Burrow's list.")
	}
	undo, err := m.store.UndoLine(entry.Line, entry.LineIndex)
	if err != nil {
		return KeepOutcome{}, err
	}
	if !undo.Removed {
		if err := m.store.RemoveKeptEntry(entryID); err != nil {
			return KeepOutcome{}, err
		}
		out := KeepOutcome{Message: "That line is no longer in Mole's protected list file, so nothing was changed."}
		out.Kept, _ = m.store.ListKept()
		return out, nil
	}
	if err := m.store.RemoveKeptEntry(entryID); err != nil {
		out := KeepOutcome{Backup: undo.Backup, Message: "The line was removed from the file, but Burrow could not update its kept list."}
		out.Kept, _ = m.store.ListKept()
		return out, err
	}
	// Any whitelist edit invalidates the preview.
	m.mu.Lock()
	if m.phase == PhaseReady {
		m.prev = nil
		m.phase = PhaseIdle
	}
	m.mu.Unlock()
	out := KeepOutcome{Backup: undo.Backup, Message: "Removed from Mole's protected list."}
	out.Kept, _ = m.store.ListKept()
	return out, nil
}

// ListKept lists Burrow-added entries and the file's own lines.
func (m *Manager) ListKept() (whitelist.KeptList, error) {
	m.mu.Lock()
	running := m.phase == PhaseRunning || m.phase == PhasePreparing
	m.mu.Unlock()
	_ = running
	return m.store.ListKept()
}

func formatBytes(b int64) string {
	if b < 0 {
		return "Unknown"
	}
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v := float64(b)
	for i, u := range units {
		v /= 1024
		if v < 1024 || i == len(units)-1 {
			s := fmt.Sprintf("%.2f", v)
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
			if s == "" {
				s = "0"
			}
			return s + u
		}
	}
	return fmt.Sprintf("%dB", b)
}
