package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"Burrow/internal/appview"
	"Burrow/internal/clean"
	"Burrow/internal/icons"
	"Burrow/internal/mole"
	"Burrow/internal/settings"
	"Burrow/internal/setupfiles"
	"Burrow/internal/uninstall"
	"Burrow/internal/update"
)

const driveRoot = `C:\`

// BurrowVersion is Burrow's own version, shown small in the sidebar. It must
// match info.productVersion in wails.json (enforced by a test) so the
// installer, exe and interface report the same number.
const BurrowVersion = "0.2.0"

// Actions reports which destructive screens are available (0.2.0: both).
type Actions struct {
	Clean     bool `json:"clean"`
	Uninstall bool `json:"uninstall"`
}

// InitPayload is sent once at launch.
type InitPayload struct {
	Now              string                 `json:"now"`
	Actions          Actions                `json:"actions"`
	Update           *update.Notice         `json:"update"` // cached notice from the last real check, or null
	Disabled         map[string]string      `json:"disabled"`
	BurrowVersion    string                 `json:"burrowVersion"`
	Settings         settings.Settings      `json:"settings"`
	Drive            appview.DriveView      `json:"drive"`
	Debug            bool                   `json:"debug"` // true when BURROW_LOG_FILE is set
	CleanInterrupted *clean.InterruptedView `json:"cleanInterrupted"`
}

// CleanResponse is the preview returned by LoadClean.
type CleanResponse struct {
	State         string              `json:"state"`
	Error         string              `json:"error"`
	Items         []appview.CleanItem `json:"items"`
	HeadlineBytes *int64              `json:"headlineBytes"`
	ItemCount     *int                `json:"itemCount"`
	Places        int                 `json:"places"`
}

// HistoryResponse is the cleanup history returned by LoadHistory.
type HistoryResponse struct {
	State    string                   `json:"state"`
	Error    string                   `json:"error"`
	Sessions []appview.HistorySession `json:"sessions"`
}

// App struct
type App struct {
	ctx    context.Context
	client *mole.Client
	status *appview.StatusState
	disk   *appview.DiskHub
	icons  *icons.Manager

	// Settings and drive providers (injectable in tests).
	windowsDrive   string
	drivesFn       func() ([]appview.DriveInfo, error)
	settingsPath   string
	iconsDir       string
	logsDir        string
	protectedPath  string
	settingsMu     sync.Mutex
	settingsLoaded bool
	appSettings    settings.Settings
	molePathStale  bool
	chooseFolderFn func(context.Context) (string, error)
	chooseFileFn   func(context.Context) (string, error)
	openPathFn     func(string) error
	validateMoleFn func(context.Context, string) error

	rootCtx    context.Context
	rootCancel context.CancelFunc

	watchOnce sync.Once

	cleanMu     sync.Mutex
	cleanOnce   sync.Once
	cleanMgr    *clean.Manager
	cleanGuard  func(op, path string) error
	appsSession *appview.AppsSession
	historyMu   sync.Mutex

	// Stage B: uninstall flow, setup files and largest files (ids only).
	uninstallOnce sync.Once
	uninstallMgr  *uninstall.Manager
	setupOnce     sync.Once
	setupMgr      *setupfiles.Manager
	largestMu     sync.Mutex
	largestSeq    int
	largestPaths  map[string]string
	selectFileFn  func(path string) error

	// openFolder opens a checked folder; replaceable in tests.
	openFolder func(path string) error

	// Update machinery: the check is injectable (no real GitHub in tests) and
	// commands only run from RunUpdate, called by the dialog's Update click.
	updateMu       sync.Mutex
	checkMu        sync.Mutex
	updateChecker  *update.Checker
	updateRunner   update.Runner
	updateNotice   *update.Notice
	updateChecked  bool
	updateBusy     bool
	updating       bool
	updateProgress string
	updateMessage  string
	updateError    string
	updateCheckMsg string
	moPathFn       func() (string, error)
	moVersionFn    func(context.Context) (mole.VersionInfo, error)
	updateChecksFn func(context.Context) map[string]error
	updateStopFn   func()

	disabledMu sync.Mutex
	disabled   map[string]string

	logMu sync.Mutex
}

// NewApp creates a new App application struct
func NewApp() *App {
	client := &mole.Client{}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	windows := appview.WindowsDriveLetter()
	a := &App{
		client:         client,
		status:         appview.NewStatusState(),
		icons:          icons.NewPlatformManager(settings.IconsDir()),
		rootCtx:        rootCtx,
		rootCancel:     rootCancel,
		openFolder:     launchExplorer,
		windowsDrive:   windows,
		drivesFn:       appview.ListDrives,
		settingsPath:   settings.DefaultPath(),
		iconsDir:       settings.IconsDir(),
		logsDir:        settings.LogDir(),
		protectedPath:  defaultProtectedPath(),
		openPathFn:     launchExplorer,
		validateMoleFn: defaultValidateMole,
		updateChecker:  &update.Checker{StatePath: update.DefaultStatePath()},
		updateRunner:   update.ExecRunner{},
		disabled:       map[string]string{},
		largestPaths:   map[string]string{},
	}
	a.chooseFolderFn = func(ctx context.Context) (string, error) {
		if a.ctx == nil {
			return "", errors.New("The window is not ready yet.")
		}
		return wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{Title: "Choose a folder"})
	}
	a.chooseFileFn = func(ctx context.Context) (string, error) {
		if a.ctx == nil {
			return "", errors.New("The window is not ready yet.")
		}
		return wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
			Title:   "Choose Mole's mo.exe",
			Filters: []wailsruntime.FileFilter{{DisplayName: "Mole executable (mo.exe)", Pattern: "mo.exe;*.exe"}},
		})
	}
	a.moPathFn = func() (string, error) { return client.Path() }
	a.moVersionFn = client.Version
	a.updateChecksFn = a.validateAfterUpdate
	a.updateStopFn = a.stopForUpdate
	a.appsSession = appview.NewAppsSession(appview.AppsCachePath(),
		func(ctx context.Context) ([]mole.UninstallEntry, error) {
			return client.UninstallList(ctx)
		},
	)
	a.appsSession.SetRescanFunc(func(ctx context.Context) ([]mole.UninstallEntry, error) {
		return client.UninstallListRescan(ctx)
	})
	a.disk = appview.NewDiskHub(
		func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
			return client.Analyze(ctx, path)
		},
		func() ([]appview.DriveInfo, error) {
			return a.drivesFn()
		},
		windows,
		filepath.Join(settings.DataDir(), "disk-cache.json"),
	)
	return a
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.applyTestHarness()
	a.startTestHook()
	s := a.ensureSettingsLoaded()
	a.disk.SetDefaultDrive(s.DefaultDrive)
	a.startWatch()
}

// singleInstanceID names Burrow's Wails single-instance lock. A second launch
// hands over to the running window and exits, so two windows never share the
// Clean data folder (the clean run lock still guards that independently).
const singleInstanceID = "burrow-desktop-5f0c2a7e-9d41-4b8e-a3c6-1e7d2b9f4a10"

// onSecondInstanceLaunch brings the existing window to the front when Burrow
// is launched again.
func (a *App) onSecondInstanceLaunch(options.SecondInstanceData) {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowUnminimise(a.ctx)
	wailsruntime.WindowShow(a.ctx)
}

// beforeClose and shutdown make sure no mo process outlives the window,
// including a disk scan that is still running. While a real clean is running
// closing is blocked (return true) and the UI is told why.
func (a *App) beforeClose(ctx context.Context) bool {
	if a.cleanIsRunning() {
		msg := a.cleanManager().NoteCloseBlocked()
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "clean-close-blocked", msg)
		}
		return true
	}
	if msg, busy := a.recycleBusyMessage(); busy {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "recycle-close-blocked", msg)
		}
		return true
	}
	a.stopAll()
	return false
}

func (a *App) shutdown(ctx context.Context) {
	a.stopAll()
}

func (a *App) stopAll() {
	// Never cancel or kill anything while a real clean is running: the clean
	// must run to the end (Mole deletes permanently with no resume).
	if a.cleanIsRunning() {
		return
	}
	if a.rootCancel != nil {
		a.rootCancel()
	}
	if a.disk != nil {
		a.disk.Close()
	}
	if a.appsSession != nil {
		a.appsSession.Close()
	}
	if a.uninstallMgr != nil {
		// Stops background polling only; a vendor uninstaller is never killed.
		a.uninstallMgr.Shutdown()
	}
	if a.client != nil {
		_ = a.client.KillAll()
	}
}

// Init returns the launch-time values: date, disabled actions, the cached
// update notice from the last real check, any disabled screens, Burrow's own
// version and Windows' drive space.
func (a *App) Init() InitPayload {
	s := a.ensureSettingsLoaded()
	a.disk.SetDefaultDrive(s.DefaultDrive)
	return InitPayload{
		Now:              time.Now().Format("2006-01-02"),
		Actions:          Actions{Clean: true, Uninstall: true},
		Update:           a.cachedNotice(),
		Disabled:         a.disabledScreens(),
		BurrowVersion:    BurrowVersion,
		Settings:         s,
		Drive:            a.driveView(),
		Debug:            os.Getenv("BURROW_LOG_FILE") != "",
		CleanInterrupted: a.cleanManager().Interrupted(),
	}
}

// Version returns Burrow's own version.
func (a *App) Version() string { return BurrowVersion }

// LogFrontend appends one line from the frontend (console errors, test
// snapshots) to the file named by BURROW_LOG_FILE. Without that variable it
// does nothing, so normal runs write no files.
func (a *App) LogFrontend(line string) error {
	path := os.Getenv("BURROW_LOG_FILE")
	if path == "" {
		return nil
	}
	a.logMu.Lock()
	defer a.logMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	defer f.Close()
	_, err = fmt.Fprintln(f, line)
	return err
}

func (a *App) driveView() appview.DriveView {
	root := appview.DriveRoot(a.windowsDrive)
	if root == "" {
		root = driveRoot
	}
	dv := appview.DriveView{Path: root}
	total, free, err := appview.WindowsDriveSpace(root)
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

// GetStatus returns the latest live status sample, short graphs and the drive
// list for the "Other drives" strip.
func (a *App) GetStatus() appview.StatusPayload {
	a.startWatch()
	p := a.status.Payload()
	if a.drivesFn != nil {
		if ds, err := a.drivesFn(); err == nil {
			p.Drives = ds
		}
	}
	if p.Drives == nil {
		p.Drives = []appview.DriveInfo{}
	}
	return p
}

func (a *App) startWatch() {
	a.watchOnce.Do(func() { go a.watchStatus(a.rootCtx) })
}

func (a *App) isMinimised() bool {
	if a.ctx == nil {
		return false
	}
	return wailsruntime.WindowIsMinimised(a.ctx)
}

// watchStatus keeps mo status --watch running and restarts it if it stops.
// While the window is minimised it stops the watch so nothing is polled.
func (a *App) watchStatus(root context.Context) {
	for root.Err() == nil {
		if a.isMinimised() || a.updateRunning() {
			a.status.SetPaused(true)
			if !sleepCtx(root, 400*time.Millisecond) {
				return
			}
			continue
		}
		a.status.SetPaused(false)
		streamCtx, cancel := context.WithCancel(root)
		ch := a.client.Status(streamCtx, mole.DefaultStatusInterval)
		ticker := time.NewTicker(400 * time.Millisecond)
		hadError := false
		firstSample := true
	loop:
		for {
			select {
			case <-root.Done():
				cancel()
				ticker.Stop()
				drainStatus(ch, 5*time.Second)
				return
			case <-ticker.C:
				if a.isMinimised() || a.updateRunning() {
					a.status.SetPaused(true)
					cancel()
					ticker.Stop()
					drainStatus(ch, 5*time.Second)
					break loop
				}
			case ev, ok := <-ch:
				if !ok {
					ticker.Stop()
					break loop
				}
				if ev.Err != nil {
					a.status.SetError(ev.Err)
					hadError = true
				} else {
					a.status.Apply(ev.Status)
					hadError = false
					// Mole sends the first two samples about 100ms apart and the
					// first has top_processes null. Hold briefly so the screen can
					// show its loading line instead of skipping straight past it.
					if firstSample {
						firstSample = false
						if !ev.Status.TopProcesses.OK {
							if !sleepCtx(root, 500*time.Millisecond) {
								cancel()
								ticker.Stop()
								drainStatus(ch, 5*time.Second)
								return
							}
						}
					}
				}
			}
		}
		cancel()
		if a.isMinimised() || a.updateRunning() {
			continue
		}
		delay := 300 * time.Millisecond
		if hadError {
			delay = 2 * time.Second
		}
		if !sleepCtx(root, delay) {
			return
		}
	}
}

func drainStatus(ch <-chan mole.StatusEvent, limit time.Duration) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-timer.C:
			return
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func stateFor(err error) string {
	if err == nil {
		return "ready"
	}
	if errorsIsNotInstalled(err) {
		return "missing"
	}
	return "error"
}

func errorsIsNotInstalled(err error) bool {
	return errors.Is(err, mole.ErrNotInstalled)
}

// launchExplorer opens a folder in Explorer. The argument is passed as a
// separate list item, never through a shell.
func launchExplorer(path string) error {
	cmd := exec.Command("explorer.exe", path)
	return cmd.Start()
}
