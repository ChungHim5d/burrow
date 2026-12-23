package main

import (
	"context"
	"errors"
	"os"
	"time"

	"Burrow/internal/mole"
	"Burrow/internal/update"
)

// UpdateState is returned by CheckUpdate and GetUpdateState. The frontend
// shows the notice, progress text and disabled screens from it.
type UpdateState struct {
	Notice        *update.Notice    `json:"notice"`
	Busy          bool              `json:"busy"`
	Progress      string            `json:"progress"`
	Message       string            `json:"message"`
	Error         string            `json:"error"`
	CheckMessage  string            `json:"checkMessage"`
	Disabled      map[string]string `json:"disabled"`
	BurrowVersion string            `json:"burrowVersion"`
}

// cachedNotice returns the notice from the last real check without touching
// the network or running mo.
func (a *App) cachedNotice() *update.Notice {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	if a.updateChecked {
		return a.updateNotice
	}
	if a.updateChecker == nil {
		return nil
	}
	return a.updateChecker.Cached()
}

func (a *App) updateRunning() bool {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	return a.updating || a.updateBusy
}

func (a *App) disabledScreens() map[string]string {
	a.disabledMu.Lock()
	defer a.disabledMu.Unlock()
	out := make(map[string]string, len(a.disabled))
	for k, v := range a.disabled {
		out[k] = v
	}
	return out
}

func (a *App) setDisabled(m map[string]string) {
	a.disabledMu.Lock()
	defer a.disabledMu.Unlock()
	a.disabled = make(map[string]string, len(m))
	for k, v := range m {
		a.disabled[k] = v
	}
}

// GetUpdateState returns the current update progress and disabled screens.
func (a *App) GetUpdateState() UpdateState {
	a.updateMu.Lock()
	st := UpdateState{
		Notice:        a.updateNotice,
		Busy:          a.updateBusy,
		Progress:      a.updateProgress,
		Message:       a.updateMessage,
		Error:         a.updateError,
		CheckMessage:  a.updateCheckMsg,
		BurrowVersion: BurrowVersion,
	}
	a.updateMu.Unlock()
	st.Disabled = a.disabledScreens()
	return st
}

// CheckUpdate asks GitHub for Mole releases. Automatic calls (force false)
// reach GitHub at most once a day; the "Check now" button passes true. This
// only checks: it never updates Mole.
func (a *App) CheckUpdate(force bool) UpdateState {
	a.checkMu.Lock()
	defer a.checkMu.Unlock()

	// Automatic daily checks respect the Settings switch; "Check now" always works.
	if !force && !a.ensureSettingsLoaded().DailyCheck {
		return a.GetUpdateState()
	}
	version, err := a.moVersionFn(a.rootCtx)
	if err != nil {
		a.updateMu.Lock()
		a.updateCheckMsg = "Could not read the installed Mole version."
		a.updateMu.Unlock()
		return a.GetUpdateState()
	}
	notice, err := a.updateChecker.Check(a.rootCtx, version.Raw, force)
	a.updateMu.Lock()
	if err != nil {
		// Offline or rate-limited: automatic checks do nothing and try later.
		// Only a manual "Check now" explains what happened.
		if force {
			a.updateCheckMsg = "Could not check for updates. Burrow will try again later."
			a.updateError = ""
		}
	} else {
		a.updateChecked = true
		a.updateNotice = notice
		if notice != nil {
			a.updateCheckMsg = ""
		} else if force {
			if _, ok := update.ParseInstalled(version.Raw); ok {
				a.updateCheckMsg = "Mole is up to date."
			} else {
				a.updateCheckMsg = "Could not read the installed Mole version."
			}
		} else {
			a.updateCheckMsg = ""
		}
	}
	a.updateMu.Unlock()
	return a.GetUpdateState()
}

// RunUpdate starts updating Mole. It is only called when the user clicks
// Update in the dialog; nothing runs automatically.
func (a *App) RunUpdate() error {
	if a.cleanIsRunning() {
		return errors.New("Clean is running. Mole can't be updated until it finishes.")
	}
	if a.uninstallActive() {
		return errors.New("An uninstall is in progress. Mole can't be updated until it finishes.")
	}
	if a.recycleBatchMoving() {
		return errors.New("Files are being moved to the Recycle Bin. Mole can't be updated until they finish.")
	}
	a.updateMu.Lock()
	if a.updateBusy {
		a.updateMu.Unlock()
		return errors.New("An update is already running.")
	}
	if a.updateNotice == nil {
		a.updateMu.Unlock()
		return errors.New("No Mole update is ready.")
	}
	notice := *a.updateNotice
	a.updateBusy = true
	a.updateProgress = "Preparing to update Mole…"
	a.updateMessage = ""
	a.updateError = ""
	a.updateMu.Unlock()

	go a.runUpdate(notice)
	return nil
}

func (a *App) runUpdate(notice update.Notice) {
	finish := func(res *update.Result, err error) {
		a.updateMu.Lock()
		a.updateBusy = false
		a.updating = false
		a.updateProgress = ""
		if err != nil {
			a.updateError = err.Error()
			a.updateMessage = err.Error()
		} else {
			a.updateMessage = res.Message
			if res.Err != nil {
				a.updateError = res.Err.Error()
			}
			if res.Kind != update.KindOther {
				a.setDisabledLocked(res.Disabled)
			}
			if res.UpToDate {
				a.updateNotice = nil
			}
		}
		a.updateMu.Unlock()
	}

	ctx, cancel := context.WithTimeout(a.rootCtx, 15*time.Minute)
	defer cancel()

	moPath, err := a.moPathFn()
	if err != nil {
		finish(nil, err)
		return
	}
	ver, err := a.moVersionFn(ctx)
	if err != nil {
		finish(nil, err)
		return
	}
	isDir := func(p string) bool {
		info, statErr := os.Stat(p)
		return statErr == nil && info.IsDir()
	}
	kind := update.DetectKind(moPath, ver.Raw, isDir)

	versionFn := func(ctx context.Context) (string, error) {
		v, err := a.moVersionFn(ctx)
		return v.Raw, err
	}
	res := update.Run(ctx, update.Deps{
		Runner:      a.updateRunner,
		Stop:        a.updateStopFn,
		Kind:        kind,
		MoPath:      moPath,
		VersionText: ver.Raw,
		Target:      notice.Available,
		Version:     versionFn,
		Checks:      a.updateChecksFn,
		OnProgress: func(msg string) {
			a.updateMu.Lock()
			a.updateProgress = msg
			a.updateMu.Unlock()
		},
	})
	finish(&res, nil)
}

// setDisabledLocked replaces the disabled screens. Caller holds updateMu.
func (a *App) setDisabledLocked(m map[string]string) {
	a.disabledMu.Lock()
	defer a.disabledMu.Unlock()
	a.disabled = make(map[string]string, len(m))
	for k, v := range m {
		a.disabled[k] = v
	}
}

// stopForUpdate stops every mo process this app started and pauses the
// status watcher until the update finishes.
func (a *App) stopForUpdate() {
	// Refuse to stop any mo process while a real clean is running.
	if a.cleanIsRunning() {
		return
	}
	a.updateMu.Lock()
	a.updating = true
	a.updateMu.Unlock()

	deadline := time.Now().Add(4 * time.Second)
	for {
		if a.cleanIsRunning() {
			return
		}
		_ = a.client.KillAll()
		if a.client.Active() == 0 {
			// Watch briefly for a watcher restart racing with KillAll.
			if !sleepCtx(a.rootCtx, 120*time.Millisecond) {
				return
			}
			if a.client.Active() == 0 {
				return
			}
		}
		if time.Now().After(deadline) {
			return
		}
		if !sleepCtx(a.rootCtx, 80*time.Millisecond) {
			return
		}
	}
}

// validateAfterUpdate runs mo --version's JSON commands after an update:
// status, analyze (on an empty temp folder), uninstall --list and history.
// Each screen maps to one command; a parse error disables only that screen.
func (a *App) validateAfterUpdate(ctx context.Context) map[string]error {
	out := map[string]error{
		"status":  nil,
		"disk":    nil,
		"apps":    nil,
		"history": nil,
	}

	// status is a stream; take the first parsed sample, then stop it.
	stCtx, stCancel := context.WithTimeout(ctx, 25*time.Second)
	ch := a.client.Status(stCtx, mole.DefaultStatusInterval)
	var stErr error = errors.New("mo status returned no sample")
	for ev := range ch {
		if ev.Err != nil {
			stErr = ev.Err
		} else {
			stErr = nil
		}
		break
	}
	stCancel()
	out["status"] = stErr

	// analyze is checked on an empty folder Burrow creates and removes.
	tmp, err := os.MkdirTemp("", "burrow-update-check-")
	if err != nil {
		out["disk"] = err
	} else {
		anCtx, anCancel := context.WithTimeout(ctx, 90*time.Second)
		_, err = a.client.Analyze(anCtx, tmp)
		anCancel()
		_ = os.Remove(tmp)
		out["disk"] = err
	}

	unCtx, unCancel := context.WithTimeout(ctx, 90*time.Second)
	_, err = a.client.UninstallList(unCtx)
	unCancel()
	out["apps"] = err

	hCtx, hCancel := context.WithTimeout(ctx, 45*time.Second)
	_, err = a.client.History(hCtx)
	hCancel()
	out["history"] = err

	return out
}
