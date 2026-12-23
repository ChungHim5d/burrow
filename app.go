package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"Burrow/internal/appview"
	"Burrow/internal/mole"
	"Burrow/internal/update"
)

const driveRoot = `C:\`

// BurrowVersion is Burrow's own version, shown small in the sidebar. It must
// match info.productVersion in wails.json (enforced by a test) so the
// installer, exe and interface report the same number.
const BurrowVersion = "0.1.0"

// Actions keeps both destructive actions off in version 1.
type Actions struct {
	Clean     bool `json:"clean"`
	Uninstall bool `json:"uninstall"`
}

// InitPayload is sent once at launch.
type InitPayload struct {
	Now           string            `json:"now"`
	Actions       Actions           `json:"actions"`
	Update        *update.Notice    `json:"update"` // cached notice from the last real check, or null
	Disabled      map[string]string `json:"disabled"`
	BurrowVersion string            `json:"burrowVersion"`
	Drive         appview.DriveView `json:"drive"`
	Debug         bool              `json:"debug"` // true when BURROW_LOG_FILE is set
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

// AppsResponse is the installed app list returned by LoadApps.
type AppsResponse struct {
	State string            `json:"state"`
	Error string            `json:"error"`
	Apps  []appview.AppView `json:"apps"`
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
	disk   *appview.DiskSession

	rootCtx    context.Context
	rootCancel context.CancelFunc

	watchOnce sync.Once

	cleanMu   sync.Mutex
	appsMu    sync.Mutex
	apps      []appview.AppView
	historyMu sync.Mutex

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
	a := &App{
		client:        client,
		status:        appview.NewStatusState(),
		rootCtx:       rootCtx,
		rootCancel:    rootCancel,
		openFolder:    launchExplorer,
		updateChecker: &update.Checker{StatePath: update.DefaultStatePath()},
		updateRunner:  update.ExecRunner{},
		disabled:      map[string]string{},
	}
	a.moPathFn = func() (string, error) { return client.Path() }
	a.moVersionFn = client.Version
	a.updateChecksFn = a.validateAfterUpdate
	a.updateStopFn = a.stopForUpdate
	a.disk = appview.NewDiskSession(driveRoot,
		func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
			return client.Analyze(ctx, path)
		},
		func() (int64, int64, error) {
			return appview.WindowsDriveSpace(driveRoot)
		},
	)
	return a
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.startWatch()
}

// beforeClose and shutdown make sure no mo process outlives the window,
// including a disk scan that is still running.
func (a *App) beforeClose(ctx context.Context) bool {
	a.stopAll()
	return false
}

func (a *App) shutdown(ctx context.Context) {
	a.stopAll()
}

func (a *App) stopAll() {
	if a.rootCancel != nil {
		a.rootCancel()
	}
	if a.disk != nil {
		a.disk.Close()
	}
	if a.client != nil {
		a.client.KillAll()
	}
}

// Init returns the launch-time values: date, disabled actions, the cached
// update notice from the last real check, any disabled screens, Burrow's own
// version and Windows' drive space.
func (a *App) Init() InitPayload {
	return InitPayload{
		Now:           time.Now().Format("2006-01-02"),
		Actions:       Actions{Clean: false, Uninstall: false},
		Update:        a.cachedNotice(),
		Disabled:      a.disabledScreens(),
		BurrowVersion: BurrowVersion,
		Drive:         a.driveView(),
		Debug:         os.Getenv("BURROW_LOG_FILE") != "",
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
	dv := appview.DriveView{Path: driveRoot}
	total, free, err := appview.WindowsDriveSpace(driveRoot)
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

// GetStatus returns the latest live status sample and short graphs.
func (a *App) GetStatus() appview.StatusPayload {
	a.startWatch()
	return a.status.Payload()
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
