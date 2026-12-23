package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"Burrow/internal/appview"
	"Burrow/internal/mole"
	"Burrow/internal/settings"
	"Burrow/internal/update"
)

// MoleInfo is where Burrow found Mole and what it is.
type MoleInfo struct {
	Path    string `json:"path"`
	Install string `json:"install"` // Scoop | WinGet | Git | Installer | Unknown
	Found   string `json:"found"`   // Found on its own | Chosen in Settings
	Version string `json:"version"`
	OK      bool   `json:"ok"`
}

// ProtectedInfo is Mole's own protected list file, shown read-only.
type ProtectedInfo struct {
	File   string   `json:"file"`
	Items  []string `json:"items"`
	Exists bool     `json:"exists"`
}

// SettingsState is everything the Settings screen draws.
type SettingsState struct {
	Settings      settings.Settings   `json:"settings"`
	Drives        []appview.DriveInfo `json:"drives"`
	BurrowVersion string              `json:"burrowVersion"`
	Mole          MoleInfo            `json:"mole"`
	Protected     ProtectedInfo       `json:"protected"`
	LogDir        string              `json:"logDir"`
	LastCheck     int64               `json:"lastCheck"` // ms since epoch, 0 never
	WindowsDrive  string              `json:"windowsDrive"`
}

// defaultProtectedPath is Mole 1.48.0's Config.WhitelistFile from its source
// (lib/core/base.ps1): %USERPROFILE%\.config\mole\whitelist.txt.
func defaultProtectedPath() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "mole", "whitelist.txt")
}

func readProtected(path string) ProtectedInfo {
	info := ProtectedInfo{File: path, Items: []string{}}
	if strings.TrimSpace(path) == "" {
		return info
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return info
	}
	info.Exists = true
	data, err := os.ReadFile(path)
	if err != nil {
		return info
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		info.Items = append(info.Items, line)
	}
	return info
}

// installLabel names how Mole was installed. Scoop, WinGet and Git are
// detected from the path and `mo --version`; the Mole installer's
// Programs\mole-cli folder becomes "Installer"; anything else is Unknown.
func installLabel(path, versionRaw string, isDir func(string) bool) string {
	switch update.DetectKind(path, versionRaw, isDir) {
	case update.KindScoop:
		return "Scoop"
	case update.KindWinGet:
		return "WinGet"
	case update.KindGit:
		return "Git"
	}
	p := strings.ToLower(filepath.ToSlash(strings.TrimSpace(path)))
	if strings.Contains(p, "/programs/mole-cli/") {
		return "Installer"
	}
	return "Unknown"
}

// validMolePath re-checks a saved mo.exe location by running only `mo --version`.
func (a *App) validMolePath(path string) bool {
	validate := a.validateMoleFn
	if validate == nil {
		validate = defaultValidateMole
	}
	parent := a.rootCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	return validate(ctx, path) == nil
}

// ensureSettingsLoaded loads settings once. A saved Mole location is checked
// again at load: if it no longer works, Burrow clears it, saves the corrected
// file, goes back to finding Mole on its own and remembers why for the Mole
// panel.
func (a *App) ensureSettingsLoaded() settings.Settings {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if !a.settingsLoaded {
		a.settingsLoaded = true
		a.appSettings = settings.Load(a.settingsPath, a.windowsDrive)
		if a.appSettings.MolePath != "" {
			if a.validMolePath(a.appSettings.MolePath) {
				a.client.SetMoPath(a.appSettings.MolePath)
			} else {
				a.molePathStale = true
				a.appSettings.MolePath = ""
				_ = a.client.SetMoPath("")
				if a.settingsPath != "" {
					_ = settings.Save(a.settingsPath, a.appSettings)
				}
			}
		}
	}
	return a.appSettings
}

// molePathWasStale reports whether the saved Mole location failed at load.
func (a *App) molePathWasStale() bool {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	return a.molePathStale
}

func (a *App) moleInfo(ctx context.Context) MoleInfo {
	info := MoleInfo{Version: "Unknown"}
	cur := a.ensureSettingsLoaded()
	stale := a.molePathWasStale()
	path, err := a.client.Path()
	if err != nil || path == "" {
		info.Found = "Not found"
		if stale {
			info.Found = "Saved location no longer works"
		}
		info.Install = "Unknown"
		return info
	}
	info.Path = path
	raw := ""
	vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	ver, verr := a.moVersionFn(vctx)
	cancel()
	if verr == nil {
		raw = ver.Raw
		if v, ok := update.ParseInstalled(raw); ok {
			info.Version = v.String()
			info.OK = true
		}
	}
	isDir := func(p string) bool {
		st, statErr := os.Stat(p)
		return statErr == nil && st.IsDir()
	}
	info.Install = installLabel(path, raw, isDir)
	if cur.MolePath != "" {
		info.Found = "Chosen manually in Settings"
	} else if stale {
		info.Found = "Saved location no longer works, found on its own"
	} else {
		info.Found = "Found on its own"
	}
	return info
}

// GetSettings returns the saved settings, drives, Mole details, Mole's
// protected list and Burrow's log folder. It only reads and runs `mo --version`.
func (a *App) GetSettings() SettingsState {
	current := a.ensureSettingsLoaded()
	drives, err := a.drivesFn()
	if err != nil || drives == nil {
		drives = []appview.DriveInfo{}
	}
	var lastCheck int64
	if a.updateChecker != nil {
		if t := a.updateChecker.LastChecked(); !t.IsZero() {
			lastCheck = t.UnixMilli()
		}
	}
	ctx, cancel := context.WithTimeout(a.rootCtx, 20*time.Second)
	defer cancel()
	return SettingsState{
		Settings:      current,
		Drives:        drives,
		BurrowVersion: BurrowVersion,
		Mole:          a.moleInfo(ctx),
		Protected:     readProtected(a.protectedPath),
		LogDir:        a.logsDir,
		LastCheck:     lastCheck,
		WindowsDrive:  a.windowsDrive,
	}
}

// SaveSettings validates and atomically saves settings from the Settings
// screen. Invalid fields keep their previous values; MolePath can only be
// changed through ChooseMoleLocation (which validates mo.exe).
func (a *App) SaveSettings(in settings.Settings) (SettingsState, error) {
	a.ensureSettingsLoaded()
	a.settingsMu.Lock()
	out := settings.Validate(in, a.appSettings, a.windowsDrive)
	a.appSettings = out
	a.settingsLoaded = true
	path := a.settingsPath
	a.settingsMu.Unlock()
	err := settings.Save(path, out)
	a.disk.SetDefaultDrive(out.DefaultDrive)
	if err != nil {
		return a.GetSettings(), err
	}
	return a.GetSettings(), nil
}

// SetLastPage remembers the page just opened so "Last page used" can start
// there next time. Settings and unknown values are ignored and never saved.
func (a *App) SetLastPage(page string) error {
	if !settings.ValidPage(page) {
		return nil
	}
	a.ensureSettingsLoaded()
	a.settingsMu.Lock()
	if a.appSettings.LastPage == page {
		a.settingsMu.Unlock()
		return nil
	}
	a.appSettings.LastPage = page
	out := a.appSettings
	path := a.settingsPath
	a.settingsMu.Unlock()
	return settings.Save(path, out)
}

// ResetSettings saves the defaults and removes %LOCALAPPDATA%\Burrow\icons
// when it exists. Logs are kept.
func (a *App) ResetSettings() (SettingsState, error) {
	if a.cleanIsRunning() {
		return a.GetSettings(), errors.New("Clean is running. Settings can't be reset until it finishes.")
	}
	if a.uninstallActive() {
		return a.GetSettings(), errors.New("An uninstall is in progress. Settings can't be reset until it finishes.")
	}
	if a.recycleBatchMoving() {
		return a.GetSettings(), errors.New("Files are being moved to the Recycle Bin. Settings can't be reset until they finish.")
	}
	a.ensureSettingsLoaded()
	a.settingsMu.Lock()
	path, icons, win := a.settingsPath, a.iconsDir, a.windowsDrive
	a.settingsMu.Unlock()
	def, err := settings.Reset(path, win, icons)
	a.settingsMu.Lock()
	a.appSettings = def
	a.settingsLoaded = true
	a.molePathStale = false
	a.settingsMu.Unlock()
	_ = a.client.SetMoPath("")
	a.disk.SetDefaultDrive(def.DefaultDrive)
	if a.icons != nil {
		a.icons.ClearMemo()
	}
	if err != nil {
		return a.GetSettings(), err
	}
	return a.GetSettings(), nil
}

func defaultValidateMole(ctx context.Context, path string) error {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return errors.New("that file could not be found")
	}
	c := &mole.Client{Timeout: 15 * time.Second}
	_ = c.SetMoPath(path)
	info, err := c.Version(ctx)
	if err != nil {
		return errors.New("it did not answer")
	}
	if !info.Version.OK {
		return errors.New("it did not report a Mole version")
	}
	return nil
}

// ChooseMoleLocation asks for a mo.exe with the native file dialog, checks it
// by running only `mo --version`, and saves it when valid.
func (a *App) ChooseMoleLocation() (SettingsState, error) {
	if a.cleanIsRunning() {
		return a.GetSettings(), errors.New("Clean is running. Mole's location can't be changed until it finishes.")
	}
	if a.uninstallActive() {
		return a.GetSettings(), errors.New("An uninstall is in progress. Mole's location can't be changed until it finishes.")
	}
	if a.recycleBatchMoving() {
		return a.GetSettings(), errors.New("Files are being moved to the Recycle Bin. Mole's location can't be changed until they finish.")
	}
	path, err := a.chooseFileFn(a.rootCtx)
	if err != nil {
		return a.GetSettings(), err
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return a.GetSettings(), nil
	}
	path = filepath.Clean(path)
	vctx, cancel := context.WithTimeout(a.rootCtx, 20*time.Second)
	err = a.validateMoleFn(vctx, path)
	cancel()
	if err != nil {
		return a.GetSettings(), errors.New("That file did not answer as Mole. Pick the mo.exe file from the folder where Mole is installed.")
	}
	// Re-check right before saving: a clean may have started while the file
	// dialog or validation was in progress, and the mo path must not change
	// underneath a running clean.
	if a.cleanIsRunning() {
		return a.GetSettings(), errors.New("Clean is running. Mole's location can't be changed until it finishes.")
	}
	if a.uninstallActive() {
		return a.GetSettings(), errors.New("An uninstall is in progress. Mole's location can't be changed until it finishes.")
	}
	if a.recycleBatchMoving() {
		return a.GetSettings(), errors.New("Files are being moved to the Recycle Bin. Mole's location can't be changed until they finish.")
	}
	cur := a.ensureSettingsLoaded()
	cur.MolePath = path
	a.settingsMu.Lock()
	savePath := a.settingsPath
	err = settings.Save(savePath, cur)
	if err != nil {
		a.settingsMu.Unlock()
		return a.GetSettings(), err
	}
	a.appSettings = cur
	a.settingsLoaded = true
	a.molePathStale = false
	a.settingsMu.Unlock()
	if err := a.client.SetMoPath(path); err != nil {
		return a.GetSettings(), errors.New("Clean is running. Mole's location can't be changed until it finishes.")
	}
	// The status watch restarts with the new mo.exe path.
	if err := a.client.KillAll(); err != nil {
		return a.GetSettings(), errors.New("Clean is running. Mole's location can't be changed until it finishes.")
	}
	return a.GetSettings(), nil
}

// OpenProtectedFile opens Mole's whitelist.txt with explorer.exe. The path is
// fixed in Go; the frontend sends no path, only the action.
func (a *App) OpenProtectedFile() error {
	path := strings.TrimSpace(a.protectedPath)
	if path == "" {
		return errors.New("Mole's protected list file location is unknown.")
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return errors.New("Mole has not created its protected list file yet.")
	}
	return a.openPathFn(path)
}

// OpenLogFolder creates %APPDATA%\Burrow\logs if needed and opens it.
func (a *App) OpenLogFolder() error {
	dir := strings.TrimSpace(a.logsDir)
	if dir == "" {
		return errors.New("The log folder location is unknown.")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return a.openPathFn(dir)
}
