package uninstall

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"Burrow/internal/recycle"
)

const (
	storeSettingsURL = "ms-settings:appsfeatures"
	markerName       = "uninstall-state.json"
)

// Config wires the uninstall flow. Everything with side effects is a seam so
// tests run only against sandbox fakes.
type Config struct {
	Registry     Registry
	Launcher     Launcher
	Bin          recycle.Bin
	FS           recycle.FS
	Clock        Clock
	DataDir      string
	AppData      string
	LocalAppData string
	UserProfile  string
	WindowsDir   string
	Env          func(string) string
	PollInterval time.Duration
	PollWindow   time.Duration
	ProcessAlive func(pid int) bool
	ListApps     func() []ListedApp
	OnGone       func(appID string)
	FixedDrive   func(path string) bool
	Guard        func(op, path string) error
	Self         SelfInfo
}

type markerFile struct {
	AppID           string `json:"appId"`
	Name            string `json:"name"`
	Key             string `json:"key"`
	Kind            string `json:"kind"`
	Publisher       string `json:"publisher"`
	InstallLocation string `json:"installLocation"`
	PID             int    `json:"pid"`
	StartedAt       int64  `json:"startedAt"` // ms since epoch
	State           string `json:"state"`     // active | done
}

type runState struct {
	listed          ListedApp
	entry           Entry
	kind            string
	status          string
	message         string
	hint            string
	exitCode        *int
	regGone         bool
	startedAt       time.Time
	updatedAt       time.Time
	proc            Process
	installLocation string
	active          bool
	procExited      bool
	checkDeadline   time.Time
	onGoneFired     bool
}

// Manager owns the single uninstall in progress (one at a time), the last
// finished uninstall's state, and the leftovers scan/move for that app.
type Manager struct {
	cfg   Config
	clock Clock

	flowMu sync.Mutex
	mu     sync.Mutex

	run      *runState
	scan     *leftoverScan
	nextID   int
	moving   bool
	scanning bool
	stopCh   chan struct{}
	stopOnce sync.Once
}

// New creates the manager and reads any marker left by an earlier Burrow run.
func New(cfg Config) *Manager {
	if cfg.FS == nil {
		cfg.FS = &recycle.LocalFS{Guard: cfg.Guard}
	}
	if cfg.FixedDrive == nil {
		cfg.FixedDrive = recycle.FixedDrive
	}
	if cfg.Env == nil {
		cfg.Env = os.Getenv
	}
	if cfg.Clock == nil {
		cfg.Clock = realClock{}
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = DefaultPollInterval
	}
	if cfg.PollWindow <= 0 {
		cfg.PollWindow = DefaultPollWindow
	}
	if cfg.ProcessAlive == nil {
		cfg.ProcessAlive = defaultProcessAlive
	}
	if cfg.AppData == "" {
		cfg.AppData = cfg.Env("APPDATA")
	}
	if cfg.LocalAppData == "" {
		cfg.LocalAppData = cfg.Env("LOCALAPPDATA")
	}
	if cfg.UserProfile == "" {
		cfg.UserProfile = cfg.Env("USERPROFILE")
	}
	if cfg.WindowsDir == "" {
		cfg.WindowsDir = cfg.Env("SystemRoot")
		if cfg.WindowsDir == "" {
			cfg.WindowsDir = `C:\Windows`
		}
	}
	m := &Manager{cfg: cfg, clock: cfg.Clock, stopCh: make(chan struct{})}
	m.loadMarker()
	return m
}

func (m *Manager) guard(op, p string) error {
	if m.cfg.Guard == nil {
		return nil
	}
	return m.cfg.Guard(op, p)
}

func (m *Manager) markerPath() string {
	if m.cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(m.cfg.DataDir, markerName)
}

func (m *Manager) writeMarker(mk markerFile) error {
	p := m.markerPath()
	if p == "" {
		return nil
	}
	if len(m.cfg.DataDir) > 0 {
		if err := m.guard("mkdir", m.cfg.DataDir); err != nil {
			return err
		}
		if err := os.MkdirAll(m.cfg.DataDir, 0o755); err != nil {
			return err
		}
	}
	if err := m.guard("write", p); err != nil {
		return err
	}
	data, err := json.MarshalIndent(mk, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := m.guard("write", tmp); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (m *Manager) loadMarker() {
	p := m.markerPath()
	if p == "" {
		return
	}
	if err := m.guard("read", p); err != nil {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var mk markerFile
	if err := json.Unmarshal(data, &mk); err != nil || mk.State != "active" || mk.AppID == "" {
		return
	}
	now := m.clock.Now()
	started := time.UnixMilli(mk.StartedAt)
	kind := mk.Kind
	if kind == "" {
		kind = KindRegistry
	}
	msg := "Burrow closed while an uninstall was in progress. Check again to see whether the app is gone."
	if mk.PID > 0 && m.cfg.ProcessAlive(mk.PID) {
		msg = "The uninstaller is still running after Burrow closed. Check again to see whether the app is gone."
	}
	m.run = &runState{
		listed:          ListedApp{ID: mk.AppID, Name: mk.Name},
		entry:           Entry{Key: mk.Key, DisplayName: mk.Name, Publisher: mk.Publisher, Exists: true},
		kind:            kind,
		status:          StatusInterrupted,
		message:         msg,
		startedAt:       started,
		updatedAt:       now,
		installLocation: mk.InstallLocation,
		active:          false,
	}
}

// Shutdown stops background polling; used when Burrow closes and by tests.
func (m *Manager) Shutdown() {
	m.stopOnce.Do(func() { close(m.stopCh) })
}

// Active reports whether an uninstall is waiting/checking (not finished).
func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.run != nil && m.run.active
}

// Moving reports whether a Recycle Bin batch is in progress.
func (m *Manager) Moving() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.moving
}

func (m *Manager) stateLocked() StateView {
	if m.run == nil {
		return StateView{Status: StatusIdle}
	}
	r := m.run
	sv := StateView{
		Status:       r.status,
		AppID:        r.listed.ID,
		Name:         r.entry.DisplayName,
		Kind:         r.kind,
		Message:      r.message,
		Hint:         r.hint,
		RegistryGone: r.regGone,
		StartedAt:    r.startedAt.UnixMilli(),
		UpdatedAt:    r.updatedAt.UnixMilli(),
		Active:       r.active,
	}
	if r.exitCode != nil {
		v := *r.exitCode
		sv.ExitCode = &v
	}
	if sv.Name == "" {
		sv.Name = r.listed.Name
	}
	if !r.active {
		sv.CanCheckAgain = r.kind == KindRegistry || r.kind == KindSteam
		sv.CanScanLeftovers = r.kind == KindRegistry && r.regGone
	}
	return sv
}

// GetState returns the current/last uninstall state.
func (m *Manager) GetState() StateView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked()
}

func (m *Manager) fileExists(path string) bool {
	if m.cfg.Guard != nil {
		if err := m.cfg.Guard("stat", path); err != nil {
			return false
		}
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func isBurrowName(name, publisher string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "Burrow") ||
		strings.EqualFold(strings.TrimSpace(publisher), "Burrow")
}

func sameInstallPath(a, b string) bool {
	na, nb := normInstall(a), normInstall(b)
	return na == nb
}

func normInstall(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	return strings.ToLower(strings.TrimRight(filepath.Clean(p), `\`))
}

func entryChanged(listed ListedApp, e Entry) bool {
	if strings.TrimSpace(listed.Name) != e.DisplayName {
		return true
	}
	if strings.TrimSpace(listed.Version) != e.DisplayVersion {
		return true
	}
	if strings.TrimSpace(listed.Publisher) != e.Publisher {
		return true
	}
	return !sameInstallPath(listed.Path, e.InstallLocation)
}

// StartUninstall re-reads the app's own registry entry, checks it still
// matches the list the user saw, then launches the NORMAL uninstaller (or
// hands Steam/Store apps over). Only ids from Burrow's list are accepted.
func (m *Manager) StartUninstall(appID string) (StateView, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()

	appID = strings.TrimSpace(appID)
	if appID == "" {
		return m.GetState(), recycle.NewUserError("No app was chosen.")
	}
	if m.Moving() {
		return m.GetState(), recycle.NewUserError("Files are being moved to the Recycle Bin. Wait for that to finish.")
	}
	m.mu.Lock()
	if m.run != nil && m.run.active {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("An uninstall is already in progress.")
	}
	m.mu.Unlock()

	if m.cfg.ListApps == nil {
		return m.GetState(), recycle.NewUserError("The app list is not available. Load Apps again.")
	}
	var listed *ListedApp
	for _, a := range m.cfg.ListApps() {
		if a.ID == appID {
			cp := a
			listed = &cp
			break
		}
	}
	if listed == nil {
		return m.GetState(), recycle.NewUserError("That app is not in the list from your last scan. Load the list again.")
	}
	if isBurrowName(listed.Name, listed.Publisher) || m.isBurrowPath(listed.Path) {
		return m.GetState(), recycle.NewUserError("Burrow can't uninstall itself.")
	}

	// Microsoft Store / MSIX: hand over to Windows' Installed apps page.
	if strings.HasPrefix(appID, "package:") || strings.EqualFold(listed.Source, "WindowsStore") {
		if m.cfg.Launcher == nil {
			return m.GetState(), recycle.NewUserError("Burrow could not open Windows' Installed apps page.")
		}
		if err := m.cfg.Launcher.OpenURL(storeSettingsURL); err != nil {
			return m.GetState(), recycle.NewUserError("Burrow could not open Windows' Installed apps page.")
		}
		now := m.clock.Now()
		m.mu.Lock()
		m.run = &runState{
			listed:    *listed,
			entry:     Entry{DisplayName: listed.Name, Exists: true},
			kind:      KindStore,
			status:    StatusOpenedStore,
			message:   "Windows' Installed apps page was opened. Remove this app there; leftovers aren't offered for Store apps.",
			startedAt: now,
			updatedAt: now,
		}
		m.scan = nil
		st := m.stateLocked()
		m.mu.Unlock()
		return st, nil
	}

	key, ok := ParseRegistryID(appID)
	if !ok {
		return m.GetState(), recycle.NewUserError("Burrow can only uninstall apps Windows lists in its uninstall registry. This app has no registry entry to check.")
	}
	if m.cfg.Registry == nil {
		return m.GetState(), recycle.NewUserError("Burrow could not read Windows' app list.")
	}
	entry, err := ReadEntry(m.cfg.Registry, key)
	if err != nil {
		return m.GetState(), recycle.NewUserError("Burrow could not read Windows' list for this app, so it won't run anything.")
	}
	if entry.Gone() {
		return m.GetState(), recycle.NewUserError("That app is no longer in Windows' list. Load the list again.")
	}
	if entryChanged(*listed, entry) {
		return m.GetState(), recycle.NewUserError("This app changed since the list was loaded. Load the list again before uninstalling.")
	}
	if isBurrowName(entry.DisplayName, entry.Publisher) || m.isBurrowPath(entry.InstallLocation) {
		return m.GetState(), recycle.NewUserError("Burrow can't uninstall itself.")
	}

	// Steam games: open Steam's own uninstall URL, never offer leftovers.
	if url, isSteam := DetectSteam(entry.KeyName, entry.UninstallString); isSteam {
		return m.startSteam(*listed, entry, url)
	}

	if strings.TrimSpace(entry.UninstallString) == "" {
		if strings.TrimSpace(entry.QuietUninstall) != "" {
			return m.GetState(), recycle.NewUserError("This app only registers a quiet uninstall command. Burrow won't run uninstallers silently.")
		}
		return m.GetState(), recycle.NewUserError("This app has no uninstall command Burrow can run.")
	}
	if m.cfg.Launcher == nil {
		return m.GetState(), recycle.NewUserError("Windows could not start this app's uninstaller.")
	}
	cmd, perr := ParseUninstallCommand(entry.UninstallString, CommandContext{
		Env:             m.cfg.Env,
		WindowsDir:      m.cfg.WindowsDir,
		InstallLocation: entry.InstallLocation,
		FileExists:      m.fileExists,
		IsFixedPath:     m.cfg.FixedDrive,
	})
	if perr != nil {
		return m.GetState(), perr
	}
	if m.isBurrowPath(cmd.Exe) {
		return m.GetState(), recycle.NewUserError("Burrow can't uninstall itself.")
	}

	now := m.clock.Now()
	r := &runState{
		listed:          *listed,
		entry:           entry,
		kind:            KindRegistry,
		status:          StatusWaiting,
		message:         "Waiting for this app's uninstaller to finish.",
		startedAt:       now,
		updatedAt:       now,
		installLocation: entry.InstallLocation,
		active:          true,
	}
	mk := markerFile{
		AppID:           listed.ID,
		Name:            entry.DisplayName,
		Key:             key,
		Kind:            KindRegistry,
		Publisher:       entry.Publisher,
		InstallLocation: entry.InstallLocation,
		StartedAt:       now.UnixMilli(),
		State:           "active",
	}
	if err := m.writeMarker(mk); err != nil {
		return m.GetState(), recycle.NewUserError("Burrow could not record the uninstall state, so nothing was started.")
	}
	proc, lerr := m.cfg.Launcher.LaunchExe(cmd.Exe, cmd.Args)
	if lerr != nil {
		mk.State = "done"
		_ = m.writeMarker(mk)
		r.updatedAt = m.clock.Now()
		r.active = false
		if errors.Is(lerr, ErrAdminDeclined) {
			r.status = StatusNeedsAdminDeclined
			r.message = "The administrator prompt was declined, so nothing was uninstalled."
			m.mu.Lock()
			m.run = r
			m.scan = nil
			st := m.stateLocked()
			m.mu.Unlock()
			return st, nil
		}
		r.status = StatusFailed
		r.message = "Windows could not start this app's uninstaller."
		m.mu.Lock()
		m.run = r
		m.scan = nil
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("Windows could not start this app's uninstaller.")
	}
	r.proc = proc
	mk.PID = proc.Pid()
	_ = m.writeMarker(mk)

	m.mu.Lock()
	m.run = r
	m.scan = nil
	st := m.stateLocked()
	m.mu.Unlock()
	go m.track(r)
	return st, nil
}

func (m *Manager) startSteam(listed ListedApp, entry Entry, url string) (StateView, error) {
	if m.cfg.Launcher == nil {
		return m.GetState(), recycle.NewUserError("Steam could not be asked to remove this game.")
	}
	if err := m.cfg.Launcher.OpenURL(url); err != nil {
		now := m.clock.Now()
		r := &runState{
			listed: listed, entry: entry, kind: KindSteam, status: StatusFailed,
			message: "Steam could not be asked to remove this game.", startedAt: now, updatedAt: now,
			installLocation: entry.InstallLocation,
		}
		m.mu.Lock()
		m.run = r
		m.scan = nil
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("Steam could not be asked to remove this game.")
	}
	now := m.clock.Now()
	r := &runState{
		listed: listed, entry: entry, kind: KindSteam, status: StatusWaiting,
		message:         "Steam was asked to remove this game. Burrow is waiting for Windows' list to drop it.",
		startedAt:       now,
		updatedAt:       now,
		installLocation: entry.InstallLocation,
		active:          true,
	}
	mk := markerFile{
		AppID: listed.ID, Name: entry.DisplayName, Key: entry.Key, Kind: KindSteam,
		Publisher: entry.Publisher, InstallLocation: entry.InstallLocation,
		StartedAt: now.UnixMilli(), State: "active",
	}
	if err := m.writeMarker(mk); err != nil {
		return m.GetState(), recycle.NewUserError("Burrow could not record the uninstall state, so nothing was started.")
	}
	m.mu.Lock()
	m.run = r
	m.scan = nil
	st := m.stateLocked()
	m.mu.Unlock()
	go m.track(r)
	return st, nil
}

type exitResult struct {
	code int
	err  error
}

func (m *Manager) track(r *runState) {
	exitCh := make(chan exitResult, 1)
	if r.proc != nil {
		go func(p Process) {
			code, err := p.Wait()
			exitCh <- exitResult{code: code, err: err}
		}(r.proc)
	}
	for {
		select {
		case <-m.stopCh:
			return
		case er := <-exitCh:
			if m.handleExit(r, er) {
				return
			}
		case <-m.clock.After(m.cfg.PollInterval):
			if m.handlePoll(r) {
				return
			}
		}
	}
}

func (m *Manager) readGone(r *runState) bool {
	if r.kind == KindSteam {
		if r.entry.Key == "" {
			return false
		}
		gone, err := EntryGone(m.cfg.Registry, r.entry.Key)
		return err == nil && gone
	}
	if r.entry.Key == "" || m.cfg.Registry == nil {
		return false
	}
	gone, err := EntryGone(m.cfg.Registry, r.entry.Key)
	return err == nil && gone
}

// finishLocked marks the run finished; callers hold m.mu. The "done" marker
// and the OnGone callback both happen before the final state becomes visible,
// so a caller that sees the final state can rely on them being settled.
// OnGone must not call back into this manager.
func (m *Manager) finishLocked(r *runState, status, msg string) {
	_ = m.writeMarker(markerFile{AppID: r.listed.ID, State: "done"})
	if r.regGone && r.kind != KindStore && !r.onGoneFired {
		r.onGoneFired = true
		if m.cfg.OnGone != nil {
			m.cfg.OnGone(r.listed.ID)
		}
	}
	r.status = status
	r.active = false
	r.message = msg
	r.updatedAt = m.clock.Now()
}

// exitHint turns an exit code into a hint only: the registry decides the
// final state. 1223 declined, 1602 cancelled, 3010/1641 restart needed, any
// other non-zero code is a hint that the uninstaller failed; 0 has no hint.
func exitHint(code int) (hint, sentence string) {
	switch code {
	case 0:
		return "", ""
	case ExitDeclined:
		return "declined", "The administrator prompt was declined."
	case ExitCancel:
		return "cancelled", "The uninstaller was closed before it finished."
	case ExitRestart, ExitRestart2:
		return "restart-needed", "The uninstaller asked for a restart."
	default:
		return "failed", fmt.Sprintf("The uninstaller stopped with code %d.", code)
	}
}

func stillPresentMessage(code int) string {
	_, sentence := exitHint(code)
	msg := "The app is still in Windows' list."
	if sentence != "" {
		msg += " " + sentence
	}
	return msg
}

func goneMessage(code int) string {
	msg := "The app is no longer in Windows' list."
	if code == ExitRestart || code == ExitRestart2 {
		msg += " A restart is needed to finish."
	}
	return msg
}

func exitCodeOf(r *runState) int {
	if r.exitCode == nil {
		return 0
	}
	return *r.exitCode
}

func (m *Manager) handlePoll(r *runState) bool {
	gone := m.readGone(r)
	now := m.clock.Now()
	m.mu.Lock()
	if m.run != r || !r.active {
		m.mu.Unlock()
		return true
	}
	r.updatedAt = now
	if gone {
		r.regGone = true
	}
	finishStatus := ""
	msg := ""
	switch {
	case gone && (r.procExited || r.kind == KindSteam):
		finishStatus = StatusGone
		if r.kind == KindSteam {
			msg = "Steam removed the game from Windows' list."
		} else {
			msg = goneMessage(exitCodeOf(r))
		}
	case r.kind == KindSteam:
		if now.Sub(r.startedAt) >= m.cfg.PollWindow {
			finishStatus = StatusStillPresent
			msg = "Windows still lists this game. Steam may need more time, or the removal was cancelled."
		}
	case r.procExited && r.status == StatusChecking:
		if !now.Before(r.checkDeadline) {
			finishStatus = StatusStillPresent
			msg = stillPresentMessage(exitCodeOf(r))
		}
	}
	if finishStatus == "" {
		if gone && r.kind == KindRegistry && !r.procExited && r.status == StatusWaiting {
			r.message = "The app left Windows' list. Waiting for its uninstaller to close."
		}
		m.mu.Unlock()
		return false
	}
	m.finishLocked(r, finishStatus, msg)
	m.mu.Unlock()
	return true
}

func (m *Manager) handleExit(r *runState, er exitResult) bool {
	gone := m.readGone(r)
	now := m.clock.Now()
	m.mu.Lock()
	if m.run != r || !r.active {
		m.mu.Unlock()
		return true
	}
	r.procExited = true
	code := er.code
	r.exitCode = &code
	r.updatedAt = now
	r.hint, _ = exitHint(code)
	if gone {
		r.regGone = true
	}
	if gone {
		// The registry decides: gone as soon as it says so, whatever the code.
		m.finishLocked(r, StatusGone, goneMessage(code))
		m.mu.Unlock()
		return true
	}
	// Every exit code keeps the 2-minute registry watch; the code only
	// supplies the hint text. Check again is offered when the window ends.
	_, sentence := exitHint(code)
	if sentence == "" {
		r.message = "The uninstaller closed. Burrow is still checking whether Windows removed the app."
	} else {
		r.message = sentence + " Burrow is still checking whether Windows removed the app."
	}
	r.status = StatusChecking
	r.checkDeadline = now.Add(m.cfg.PollWindow)
	m.mu.Unlock()
	return false
}

// CheckUninstallAgain re-reads the registry for the app Burrow last started;
// the registry decides whether it is gone.
func (m *Manager) CheckUninstallAgain(appID string) (StateView, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	appID = strings.TrimSpace(appID)
	m.mu.Lock()
	r := m.run
	if r == nil || r.listed.ID != appID {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("That app is not the one Burrow was checking.")
	}
	if r.active {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("The uninstall is still running.")
	}
	if r.kind == KindStore {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("Windows Store apps are removed on Windows' Installed apps page.")
	}
	m.mu.Unlock()

	gone := m.readGone(r)
	now := m.clock.Now()
	m.mu.Lock()
	if m.run != r {
		st := m.stateLocked()
		m.mu.Unlock()
		return st, recycle.NewUserError("That app is not the one Burrow was checking.")
	}
	_ = m.writeMarker(markerFile{AppID: r.listed.ID, State: "done"})
	r.updatedAt = now
	r.regGone = gone
	if gone {
		r.status = StatusGone
		if r.kind == KindSteam {
			r.message = "Steam removed the game from Windows' list."
		} else {
			r.message = goneMessage(exitCodeOf(r))
		}
	} else {
		r.status = StatusStillPresent
		r.message = stillPresentMessage(exitCodeOf(r))
	}
	if gone && r.kind != KindStore && !r.onGoneFired {
		r.onGoneFired = true
		if m.cfg.OnGone != nil {
			m.cfg.OnGone(r.listed.ID)
		}
	}
	st := m.stateLocked()
	m.mu.Unlock()
	return st, nil
}

// ScanLeftovers returns leftover candidates for the app whose uninstall
// finished with the registry saying gone. None is ticked by default.
func (m *Manager) ScanLeftovers(appID string) (LeftoversView, error) {
	m.flowMu.Lock()
	defer m.flowMu.Unlock()
	appID = strings.TrimSpace(appID)
	m.mu.Lock()
	if m.moving {
		m.mu.Unlock()
		return LeftoversView{Items: []LeftoverItem{}}, recycle.NewUserError("Files are being moved to the Recycle Bin. Wait for that to finish.")
	}
	r := m.run
	if r == nil || r.listed.ID != appID {
		m.mu.Unlock()
		return LeftoversView{Items: []LeftoverItem{}}, recycle.NewUserError("There is no finished uninstall to check for leftovers.")
	}
	if r.active {
		m.mu.Unlock()
		return LeftoversView{Items: []LeftoverItem{}}, recycle.NewUserError("The uninstall is still running.")
	}
	if r.kind != KindRegistry {
		m.mu.Unlock()
		return LeftoversView{Items: []LeftoverItem{}}, recycle.NewUserError("Leftovers aren't offered for Steam games, Store apps or Burrow itself.")
	}
	if !r.regGone {
		m.mu.Unlock()
		return LeftoversView{Items: []LeftoverItem{}}, recycle.NewUserError("Windows still lists this app, so Burrow won't offer leftovers.")
	}
	m.scanning = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.scanning = false
		m.mu.Unlock()
	}()

	view, scan, err := m.scanLeftovers(r)
	if err != nil {
		return LeftoversView{Items: []LeftoverItem{}}, err
	}
	m.mu.Lock()
	m.scan = scan
	m.mu.Unlock()
	return view, nil
}

// MoveLeftoversToRecycleBin moves the chosen leftover ids to the Recycle Bin.
// Every item is re-checked right before its move; anything that fails or
// changed stays where it is and is reported with a plain reason. Nothing is
// ever deleted permanently. Double clicks are safe (single-flight, and ids
// already moved in this scan return as moved without another move).
func (m *Manager) MoveLeftoversToRecycleBin(appID string, itemIDs []string) (recycle.MoveResult, error) {
	result := recycle.MoveResult{Moved: []recycle.MoveItemResult{}, Left: []recycle.MoveItemResult{}, Failed: []recycle.MoveItemResult{}, Unconfirmed: []recycle.MoveItemResult{}}
	appID = strings.TrimSpace(appID)

	m.mu.Lock()
	r := m.run
	scan := m.scan
	if m.moving {
		m.mu.Unlock()
		return result, recycle.NewUserError("Files are already being moved to the Recycle Bin.")
	}
	if m.scanning {
		m.mu.Unlock()
		return result, recycle.NewUserError("Burrow is still scanning leftovers. Wait for that to finish.")
	}
	if r == nil || scan == nil || scan.appID != appID || r.listed.ID != appID {
		m.mu.Unlock()
		return result, recycle.NewUserError("Scan leftovers first, then choose what to move.")
	}
	if len(itemIDs) == 0 {
		m.mu.Unlock()
		return result, recycle.NewUserError("Nothing was chosen to move.")
	}
	// Validate every id before moving anything: unknown/stale ids refuse all.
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
		base := recycle.MoveItemResult{ID: c.item.ID, Name: c.item.Name, Path: c.item.Path, SizeBytes: c.item.SizeBytes}
		if already {
			result.Moved = append(result.Moved, base)
			continue
		}
		if reason := m.recheckLeftover(c, r); reason != "" {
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
