package appview

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"Burrow/internal/mole"
)

// AppsListFunc runs mo uninstall --list and returns parsed entries.
type AppsListFunc func(ctx context.Context) ([]mole.UninstallEntry, error)

// AppsStateView is everything the Apps screen needs: the current list, or the
// last saved list while a new scan is running or after one was cancelled.
type AppsStateView struct {
	Scanning  bool      `json:"scanning"`
	StartedAt int64     `json:"startedAt"` // ms since epoch, 0 when not scanning
	Error     string    `json:"error"`
	Missing   bool      `json:"missing"`
	Cancelled bool      `json:"cancelled"`
	Apps      []AppView `json:"apps"`
	HasList   bool      `json:"hasList"`
	ScannedAt int64     `json:"scannedAt"` // ms since epoch of the list shown
	FromCache bool      `json:"fromCache"` // true when Apps came from the saved file
}

type appsCacheFile struct {
	ScannedAt time.Time `json:"scannedAt"`
	Apps      []AppView `json:"apps"`
}

// AppsCachePath is %APPDATA%\Burrow\apps-cache.json (or the platform config
// folder when APPDATA is not set). Only Mole's app list is stored; no paths
// beyond those Mole reports are added.
func AppsCachePath() string {
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		return filepath.Join(appdata, "Burrow", "apps-cache.json")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "Burrow", "apps-cache.json")
	}
	return ""
}

// AppsSession runs mo uninstall --list in the background so the window stays
// responsive, supports cancellation, and remembers the last good list under
// %APPDATA%\Burrow so it can be shown while a new scan runs.
type AppsSession struct {
	mu          sync.Mutex
	list        AppsListFunc
	cachePath   string
	now         func() time.Time
	cacheLoaded bool

	scanning  bool
	startedAt time.Time
	cancelled bool
	errText   string
	missing   bool
	apps      []AppView
	hasList   bool
	scannedAt time.Time
	fromCache bool

	cancel context.CancelFunc
	done   chan struct{}
}

// NewAppsSession creates a session. cachePath may be empty to disable the
// saved list (tests use a temp path or empty).
func NewAppsSession(cachePath string, list AppsListFunc) *AppsSession {
	return &AppsSession{cachePath: cachePath, list: list, now: time.Now}
}

func (s *AppsSession) loadCacheLocked() {
	if s.cacheLoaded {
		return
	}
	s.cacheLoaded = true
	if s.cachePath == "" {
		return
	}
	data, err := os.ReadFile(s.cachePath)
	if err != nil {
		return
	}
	var c appsCacheFile
	if err := json.Unmarshal(data, &c); err != nil {
		return
	}
	if c.ScannedAt.IsZero() || c.Apps == nil {
		return
	}
	s.apps = c.Apps
	s.hasList = true
	s.scannedAt = c.ScannedAt
	s.fromCache = true
}

func (s *AppsSession) saveCache(apps []AppView, at time.Time) {
	if s.cachePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.cachePath), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(appsCacheFile{ScannedAt: at, Apps: apps})
	if err != nil {
		return
	}
	tmp := s.cachePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.cachePath)
}

// Payload returns the current state without starting a scan.
func (s *AppsSession) Payload() AppsStateView {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadCacheLocked()
	apps := make([]AppView, len(s.apps))
	copy(apps, s.apps)
	v := AppsStateView{
		Scanning:  s.scanning,
		Error:     s.errText,
		Missing:   s.missing,
		Cancelled: s.cancelled,
		Apps:      apps,
		HasList:   s.hasList,
		FromCache: s.fromCache,
	}
	if !s.startedAt.IsZero() {
		v.StartedAt = s.startedAt.UnixMilli()
	}
	if !s.scannedAt.IsZero() {
		v.ScannedAt = s.scannedAt.UnixMilli()
	}
	return v
}

// Apps returns a copy of the list currently held (latest good or cached).
func (s *AppsSession) Apps() []AppView {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadCacheLocked()
	out := make([]AppView, len(s.apps))
	copy(out, s.apps)
	return out
}

// Start begins a background list scan. Calling Start while a scan is already
// running does nothing. The previous/cached list stays available meanwhile.
func (s *AppsSession) Start(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	s.mu.Lock()
	s.loadCacheLocked()
	if s.scanning {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	s.scanning = true
	s.startedAt = s.now()
	s.cancelled = false
	s.errText = ""
	s.missing = false
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()
	go s.run(ctx, cancel, done)
}

func (s *AppsSession) run(ctx context.Context, cancel context.CancelFunc, done chan struct{}) {
	defer close(done)
	defer cancel()
	var entries []mole.UninstallEntry
	var err error
	if s.list == nil {
		err = errors.New("apps: no list function")
	} else {
		entries, err = s.list(ctx)
	}

	s.mu.Lock()
	s.scanning = false
	s.cancel = nil
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		s.cancelled = true
		s.mu.Unlock()
		return
	}
	if err != nil {
		if errors.Is(err, mole.ErrNotInstalled) {
			s.missing = true
		}
		s.errText = err.Error()
		s.mu.Unlock()
		return
	}
	apps := ConvertApps(entries).Apps
	at := s.now()
	s.apps = apps
	s.hasList = true
	s.scannedAt = at
	s.fromCache = false
	s.mu.Unlock()
	s.saveCache(apps, at)
}

// Cancel stops the running mo uninstall --list process and keeps any list
// already shown. It waits briefly for the background call to finish.
func (s *AppsSession) Cancel() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	s.mu.Lock()
	if s.scanning {
		s.scanning = false
		s.cancelled = true
		s.cancel = nil
	}
	s.mu.Unlock()
}

// Close cancels any running scan; used when the app is closing.
func (s *AppsSession) Close() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}
