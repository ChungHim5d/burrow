// Package icons supplies real application icons to Burrow's screens.
//
// Everything here is read-only: registry values, AppxManifest.xml files,
// process image paths and icon resources read with Windows shell APIs. No
// application is started and no application code is loaded for execution.
// Only plain local fixed drives are read; network shares, device paths and
// removable drives are refused. Any failure or timeout becomes a neat letter
// tile computed from the app id, never a broken image or a wrong icon.
package icons

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Result kinds and sources shared with the frontend.
const (
	KindPNG    = "png"
	KindLetter = "letter"
	KindNone   = "none"

	SourceCache    = "cache"
	SourceRegistry = "registry"
	SourceStore    = "store"
	SourceProcess  = "process"
	SourceFolder   = "folder"
)

// Pixel sizes the interface may ask for: twice the 20, 36 and 56 CSS px slots,
// so icons stay sharp at 100%, 150% and 200% Windows scaling.
const (
	SizeProcess = 40
	SizeList    = 72
	SizeDetail  = 112
)

// AllowedSize reports whether size is one of the sizes Burrow serves.
func AllowedSize(size int) bool {
	return size == SizeProcess || size == SizeList || size == SizeDetail
}

// App is the subset of an installed app the icon lookup needs. It comes from
// Go's own app list, never from the frontend.
type App struct {
	ID      string
	Name    string
	Version string
	Source  string
	Path    string
}

// Result is one icon answer for the frontend: either a PNG data URL or a
// letter tile (letter plus deterministic colour).
type Result struct {
	Kind    string `json:"kind"`
	DataURL string `json:"dataUrl,omitempty"`
	Letter  string `json:"letter,omitempty"`
	Color   string `json:"color,omitempty"`
	Source  string `json:"source,omitempty"`
}

// RegistryProvider reads the DisplayIcon value for a registry app id.
type RegistryProvider interface {
	DisplayIcon(appID string) (string, bool)
}

// StoreProvider finds the best logo file for a packaged (Store/MSIX) app id
// for the requested pixel size.
type StoreProvider interface {
	StoreLogo(appID string, size int) (string, bool)
}

// ProcessProvider maps a PID or process name to the running executable path.
type ProcessProvider interface {
	ExePath(pid int, name string) (string, bool)
	FindByName(name string) (string, bool)
}

// Extractor turns an icon resource (index into .exe/.dll or an .ico file)
// into PNG bytes at size by size pixels.
type Extractor interface {
	Extract(path string, index int, size int) ([]byte, error)
}

// Defaults for the manager.
const (
	DefaultTimeout     = 3 * time.Second
	DefaultWorkers     = 4
	DefaultMaxImage    = 8 << 20   // PNG/ICO/manifest files we read directly
	DefaultMaxResource = 512 << 20 // largest .exe/.dll handed to the shell icon API
)

// Manager resolves, extracts and caches icons. It is safe for concurrent use.
type Manager struct {
	CacheDir    string
	Registry    RegistryProvider
	Store       StoreProvider
	Procs       ProcessProvider
	Extract     Extractor
	DriveOK     func(path string) bool
	Timeout     time.Duration
	Workers     int
	MaxImage    int64
	MaxResource int64

	once sync.Once
	sem  chan struct{}
	mu   sync.Mutex
	memo map[string]Result
}

// NewManager builds a manager with sane defaults. driveOK may be nil in tests
// that never reach the extractor; production callers pass a fixed-drive check.
func NewManager(cacheDir string, reg RegistryProvider, store StoreProvider, procs ProcessProvider, extract Extractor, driveOK func(string) bool) *Manager {
	return &Manager{
		CacheDir:    cacheDir,
		Registry:    reg,
		Store:       store,
		Procs:       procs,
		Extract:     extract,
		DriveOK:     driveOK,
		Timeout:     DefaultTimeout,
		Workers:     DefaultWorkers,
		MaxImage:    DefaultMaxImage,
		MaxResource: DefaultMaxResource,
	}
}

func (m *Manager) ensure() {
	m.once.Do(func() {
		w := m.Workers
		if w <= 0 {
			w = DefaultWorkers
		}
		m.sem = make(chan struct{}, w)
		m.memo = map[string]Result{}
		if m.Timeout <= 0 {
			m.Timeout = DefaultTimeout
		}
		if m.MaxImage <= 0 {
			m.MaxImage = DefaultMaxImage
		}
		if m.MaxResource <= 0 {
			m.MaxResource = DefaultMaxResource
		}
	})
}

// ClearMemo forgets in-memory results (used when settings are reset; the
// cache folder on disk is removed by settings.Reset).
func (m *Manager) ClearMemo() {
	if m == nil {
		return
	}
	m.ensure()
	m.mu.Lock()
	m.memo = map[string]Result{}
	m.mu.Unlock()
}

func (m *Manager) memoGet(key string) (Result, bool) {
	m.ensure()
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.memo[key]
	return r, ok
}

func (m *Manager) memoPut(key string, r Result) {
	m.ensure()
	m.mu.Lock()
	m.memo[key] = r
	m.mu.Unlock()
}

// SanitizeID turns an app id into a short, safe file-name prefix: only
// lowercase letters, digits and single dashes, never dots or separators, so
// it can never leave the cache folder or form "..".
func SanitizeID(id string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(id) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 32 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "app"
	}
	return s
}

// CacheKey is the PNG file name for one app id, version and pixel size. The
// readable prefix is sanitised; the hash keeps different ids/versions apart.
func CacheKey(id, version string, size int) string {
	h := sha256.Sum256([]byte(id + "\x00" + version + "\x00" + strconv.Itoa(size)))
	return SanitizeID(id) + "-" + hex.EncodeToString(h[:12]) + "-" + strconv.Itoa(size) + ".png"
}

// FirstLetter returns the first letter or digit of name, upper-cased.
func FirstLetter(name string) string {
	for _, r := range strings.TrimSpace(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "?"
}

// TileColor is a deterministic, readable tile colour for a seed string.
// The frontend hashes the same way for its placeholder tile.
func TileColor(seed string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(seed))
	hue := int(h.Sum32() % 360)
	return fmt.Sprintf("hsl(%d 42%% 42%%)", hue)
}

// LetterResult is the fallback tile for an app or process.
func LetterResult(name, seed string) Result {
	if strings.TrimSpace(name) == "" {
		return Result{Kind: KindLetter, Letter: "?", Color: TileColor(seed)}
	}
	return Result{Kind: KindLetter, Letter: FirstLetter(name), Color: TileColor(seed)}
}

func pngResult(data []byte, source string) Result {
	return Result{
		Kind:    KindPNG,
		DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(data),
		Source:  source,
	}
}

// validPNG checks the PNG signature, decodes its header and bounds its size.
func validPNG(data []byte, max int64) bool {
	if len(data) < 24 || int64(len(data)) > max {
		return false
	}
	sig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for i := range sig {
		if data[i] != sig[i] {
			return false
		}
	}
	cfg, err := png.DecodeConfig(strings.NewReader(string(data)))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 2048 || cfg.Height > 2048 {
		return false
	}
	return true
}

// validLocalPath accepts only a plain absolute path on a drive letter:
// no UNC or device paths, no alternate data streams and no trailing dots or
// spaces in a component.
func validLocalPath(path string) bool {
	if len(path) < 3 || path[1] != ':' || (path[2] != '\\' && path[2] != '/') {
		return false
	}
	c := path[0]
	if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
		return false
	}
	if strings.ContainsRune(path, 0) {
		return false
	}
	rest := path[3:]
	for _, part := range strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' }) {
		if part == "." || part == ".." || strings.Contains(part, ":") {
			return false
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

// localAllowed checks the path shape and the drive type.
func (m *Manager) localAllowed(path string) bool {
	if !validLocalPath(path) {
		return false
	}
	if m.DriveOK != nil && !m.DriveOK(path) {
		return false
	}
	return true
}

func (m *Manager) regularFile(path string, limit int64) (int64, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	if info.Size() <= 0 || info.Size() > limit {
		return 0, false
	}
	return info.Size(), true
}

// readLimited reads at most limit bytes from path, refusing larger files.
func readLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("file is missing or too large")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("file is too large")
	}
	return data, nil
}

// guarded runs fn with panic recovery, the worker limit and a timeout. Any
// panic, timeout or error becomes fallback; a hung worker can never take more
// than Workers slots or block the caller.
func (m *Manager) guarded(fallback Result, fn func() Result) Result {
	m.ensure()
	ctx, cancel := context.WithTimeout(context.Background(), m.Timeout)
	defer cancel()
	ch := make(chan Result, 1)
	go func() {
		defer func() {
			if recover() != nil {
				ch <- fallback
			}
		}()
		select {
		case m.sem <- struct{}{}:
		case <-ctx.Done():
			ch <- fallback
			return
		}
		defer func() { <-m.sem }()
		ch <- fn()
	}()
	select {
	case r := <-ch:
		if r.Kind == "" {
			return fallback
		}
		return r
	case <-ctx.Done():
		return fallback
	}
}

// AppIcon resolves the icon for one app from Go's own list.
func (m *Manager) AppIcon(app App, size int) Result {
	fallback := LetterResult(app.Name, app.ID)
	if !AllowedSize(size) {
		return fallback
	}
	key := CacheKey(app.ID, app.Version, size)
	if r, ok := m.memoGet("app:" + key); ok {
		return r
	}
	if data, ok := m.readCache(key); ok {
		r := pngResult(data, SourceCache)
		m.memoPut("app:"+key, r)
		return r
	}
	res := m.guarded(fallback, func() Result {
		return m.resolveApp(app, size, fallback)
	})
	// Only real icons are remembered as PNGs on disk; letter tiles are remembered
	// in memory for this session so scrolling does not retry a missing icon.
	if res.Kind == KindPNG {
		if data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(res.DataURL, "data:image/png;base64,")); err == nil {
			m.writeCache(key, data)
		}
	}
	m.memoPut("app:"+key, res)
	return res
}

func (m *Manager) resolveApp(app App, size int, fallback Result) Result {
	lowerID := strings.ToLower(app.ID)
	if strings.HasPrefix(lowerID, "registry:") && m.Registry != nil {
		if spec, ok := m.Registry.DisplayIcon(app.ID); ok {
			if p, idx, ok := parseDisplayIcon(spec, os.Getenv); ok {
				if r := m.extractFromFile(p, idx, size, SourceRegistry); r.Kind != "" {
					return r
				}
			}
		}
	}
	if strings.HasPrefix(lowerID, "package:") && m.Store != nil {
		if logo, ok := m.Store.StoreLogo(app.ID, size); ok {
			if r := m.loadImageFile(logo, size, SourceStore); r.Kind != "" {
				return r
			}
		}
	}
	if app.Path != "" && m.localAllowed(app.Path) {
		if p, ok := findFolderExe(app.Path, app.Name); ok {
			if r := m.extractFromFile(p, 0, size, SourceFolder); r.Kind != "" {
				return r
			}
		}
	}
	return fallback
}

// extractFromFile extracts an icon resource from an .ico, .exe or .dll on a
// local fixed drive. An empty Result means "no usable icon" and lets the
// caller try the next source.
func (m *Manager) extractFromFile(path string, index, size int, source string) Result {
	m.ensure()
	if !m.localAllowed(path) || m.Extract == nil {
		return Result{}
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".ico":
		index = 0
	case ".exe", ".dll", ".mun", ".icl":
	default:
		return Result{}
	}
	if _, ok := m.regularFile(path, m.MaxResource); !ok {
		return Result{}
	}
	data, err := m.Extract.Extract(path, index, size)
	if err != nil || !validPNG(data, m.MaxImage) {
		return Result{}
	}
	r := pngResult(data, source)
	return r
}

// loadImageFile returns an already-rasterised image file (Store logos). ICO
// files go through the extractor; PNG files are checked and passed through.
func (m *Manager) loadImageFile(path string, size int, source string) Result {
	m.ensure()
	if !m.localAllowed(path) {
		return Result{}
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		if _, ok := m.regularFile(path, m.MaxImage); !ok {
			return Result{}
		}
		data, err := readLimited(path, m.MaxImage)
		if err != nil || !validPNG(data, m.MaxImage) {
			return Result{}
		}
		return pngResult(data, source)
	case ".ico":
		return m.extractFromFile(path, 0, size, source)
	}
	return Result{}
}

// ProcessIcon resolves the running executable's icon by PID (checked first)
// or by process name from Go's own status data.
func (m *Manager) ProcessIcon(pid int, name string) Result {
	fallback := LetterResult(name, name)
	name = strings.TrimSpace(name)
	if name == "" {
		return Result{Kind: KindNone}
	}
	fallback = LetterResult(name, name)
	key := "proc:" + strings.ToLower(name) + "@" + strconv.Itoa(SizeProcess)
	if r, ok := m.memoGet(key); ok {
		return r
	}
	res := m.guarded(fallback, func() Result {
		path := ""
		if m.Procs != nil {
			if pid > 0 {
				if p, ok := m.Procs.ExePath(pid, name); ok && exeMatchesName(p, name) {
					path = p
				}
			}
			if path == "" {
				if p, ok := m.Procs.FindByName(name); ok && exeMatchesName(p, name) {
					path = p
				}
			}
		}
		if path != "" {
			if r := m.extractFromFile(path, 0, SizeProcess, SourceProcess); r.Kind != "" {
				return r
			}
		}
		return fallback
	})
	m.memoPut(key, res)
	return res
}

// exeMatchesName refuses a process path whose executable name does not match
// the process name Mole reported (guards against a reused PID).
func exeMatchesName(path, name string) bool {
	base := strings.ToLower(filepath.Base(path))
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" || base == "" {
		return false
	}
	if !strings.HasSuffix(n, ".exe") {
		n += ".exe"
	}
	return base == n
}

// cachePath returns the cache file path for key, inside CacheDir only.
func (m *Manager) cachePath(key string) string {
	if m.CacheDir == "" || key == "" || filepath.Base(key) != key || strings.ContainsAny(key, `/\:`) {
		return ""
	}
	return filepath.Join(m.CacheDir, key)
}

func (m *Manager) readCache(key string) ([]byte, bool) {
	p := m.cachePath(key)
	if p == "" {
		return nil, false
	}
	if _, ok := m.regularFile(p, m.MaxImage); !ok {
		return nil, false
	}
	data, err := readLimited(p, m.MaxImage)
	if err != nil || !validPNG(data, m.MaxImage) {
		return nil, false
	}
	return data, true
}

func (m *Manager) writeCache(key string, data []byte) {
	p := m.cachePath(key)
	if p == "" || !validPNG(data, m.MaxImage) {
		return
	}
	if err := os.MkdirAll(m.CacheDir, 0o700); err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
	}
}
