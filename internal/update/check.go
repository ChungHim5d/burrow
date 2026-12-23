package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ReleasesURL is the GitHub releases endpoint for Mole. Releases are listed
// newest first; Mac, Linux and Windows builds share the same list.
const ReleasesURL = "https://api.github.com/repos/tw93/Mole/releases?per_page=100"

// CheckInterval is how long a successful check is trusted before another
// automatic check may call GitHub.
const CheckInterval = 24 * time.Hour

// ErrOffline and ErrRateLimited describe a check that should be retried later.
var (
	ErrOffline     = errors.New("update: cannot reach GitHub")
	ErrRateLimited = errors.New("update: GitHub rate limit reached")
)

// Release is the part of a GitHub release Burrow uses.
type Release struct {
	TagName    string `json:"tag_name"`
	Body       string `json:"body"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// Notice is shown by the frontend when a newer Windows build exists.
type Notice struct {
	Available string `json:"available"`
	Installed string `json:"installed"`
	Notes     string `json:"notes"`
}

// storedState is written to disk so automatic checks run at most once a day.
type storedState struct {
	LastChecked time.Time `json:"lastChecked"`
	Available   string    `json:"available"`
	Installed   string    `json:"installed"`
	Notes       string    `json:"notes"`
}

// Checker checks GitHub releases, caches the result on disk and never talks
// to the network more than once a day unless forced ("Check now").
type Checker struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Fetch downloads the releases JSON; nil means FetchGitHub.
	Fetch func(ctx context.Context) ([]byte, error)
	// StatePath is where the last check is saved; empty keeps it in memory.
	StatePath string

	mu          sync.Mutex
	lastChecked time.Time
	available   string
	installed   string
	notes       string
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// ParseReleases decodes the GitHub releases array.
func ParseReleases(data []byte) ([]Release, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed[0] != '[' {
		return nil, errors.New("update: GitHub releases response is not a JSON array")
	}
	var list []Release
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("update: invalid releases JSON: %w", err)
	}
	return list, nil
}

// LatestWindows returns the newest non-draft, non-prerelease release whose
// tag is a Windows build. Mac and Linux releases are ignored.
func LatestWindows(releases []Release) (Release, Version, bool) {
	var best Release
	var bestV Version
	found := false
	for _, r := range releases {
		if r.Draft || r.Prerelease {
			continue
		}
		v, ok := ParseTag(r.TagName)
		if !ok {
			continue
		}
		if !found || v.Compare(bestV) > 0 {
			best, bestV, found = r, v, true
		}
	}
	return best, bestV, found
}

func noticeFor(installedText, available, notes string) *Notice {
	want, ok := ParseTag("v" + available + "-windows")
	if !ok {
		return nil
	}
	have, ok := ParseInstalled(installedText)
	if !ok {
		return nil
	}
	if want.Compare(have) <= 0 {
		return nil
	}
	return &Notice{Available: want.String(), Installed: have.String(), Notes: notes}
}

func (c *Checker) loadState() storedState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := storedState{LastChecked: c.lastChecked, Available: c.available, Installed: c.installed, Notes: c.notes}
	if c.StatePath == "" {
		return st
	}
	data, err := os.ReadFile(c.StatePath)
	if err != nil {
		return st
	}
	var disk storedState
	if err := json.Unmarshal(data, &disk); err != nil {
		return st
	}
	if disk.LastChecked.After(st.LastChecked) {
		return disk
	}
	return st
}

func (c *Checker) saveState(st storedState) {
	c.mu.Lock()
	c.lastChecked, c.available, c.installed, c.notes = st.LastChecked, st.Available, st.Installed, st.Notes
	c.mu.Unlock()
	if c.StatePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.StatePath), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(st)
	if err != nil {
		return
	}
	tmp := c.StatePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, c.StatePath)
}

// Check returns an update notice, or nil when Mole is up to date or no
// version can be read. Unless force is true, GitHub is called at most once
// per day; a cached result is reused otherwise. On offline or rate-limited
// errors it returns nil and the error, writes nothing, and tries again later.
func (c *Checker) Check(ctx context.Context, installedText string, force bool) (*Notice, error) {
	now := c.now()
	st := c.loadState()
	if !force && !st.LastChecked.IsZero() && now.Sub(st.LastChecked) < CheckInterval {
		if st.Available == "" {
			return nil, nil
		}
		return noticeFor(installedText, st.Available, st.Notes), nil
	}

	fetch := c.Fetch
	if fetch == nil {
		fetch = FetchGitHub
	}
	data, err := fetch(ctx)
	if err != nil {
		return nil, err
	}
	releases, err := ParseReleases(data)
	if err != nil {
		return nil, err
	}
	rel, v, ok := LatestWindows(releases)
	if !ok {
		c.saveState(storedState{LastChecked: now})
		return nil, nil
	}
	installed := ""
	if have, ok := ParseInstalled(installedText); ok {
		installed = have.String()
	}
	st = storedState{LastChecked: now, Available: v.String(), Installed: installed, Notes: SanitizeNotes(rel.Body)}
	c.saveState(st)
	return noticeFor(installedText, st.Available, st.Notes), nil
}

// LastChecked returns when the last successful check ran (zero if never).
func (c *Checker) LastChecked() time.Time {
	return c.loadState().LastChecked
}

// Cached returns the notice saved by the last successful check without any
// network call. It compares the cached available version with the installed
// version recorded at that check.
func (c *Checker) Cached() *Notice {
	st := c.loadState()
	if st.Available == "" || st.Installed == "" {
		return nil
	}
	return noticeFor("Mole version "+st.Installed, st.Available, st.Notes)
}

// DefaultStatePath is %LOCALAPPDATA%\Burrow\update-check.json on Windows.
func DefaultStatePath() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "Burrow", "update-check.json")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "Burrow", "update-check.json")
	}
	return ""
}

// FetchGitHub downloads the releases list. It sends no personal data and
// treats non-200 replies (including rate limits) as errors.
func FetchGitHub(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ReleasesURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Burrow")
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0") {
		return nil, fmt.Errorf("%w: HTTP %d", ErrRateLimited, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update: GitHub returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, err)
	}
	return data, nil
}
