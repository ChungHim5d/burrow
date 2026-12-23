package icons

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 40, 120, 200, 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTemp(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func decodeDataURL(t *testing.T, r Result) []byte {
	t.Helper()
	const pre = "data:image/png;base64,"
	if !strings.HasPrefix(r.DataURL, pre) {
		t.Fatalf("not a PNG data URL: %q", r.DataURL[:min(30, len(r.DataURL))])
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(r.DataURL, pre))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestParseRegistryID(t *testing.T) {
	good := map[string]RegID{
		`registry:HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Steam App 1`: {Hive: "HKLM", Subkey: `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Steam App 1`},
		`registry:HKEY_CURRENT_USER\Software\Test`:                                                    {Hive: "HKCU", Subkey: `Software\Test`},
		`REGISTRY:hklm\SOFTWARE\WOW6432Node\Uninstall\X`:                                              {Hive: "HKLM", Subkey: `SOFTWARE\WOW6432Node\Uninstall\X`},
	}
	for id, want := range good {
		got, ok := ParseRegistryID(id)
		if !ok || got != want {
			t.Errorf("ParseRegistryID(%q) = %+v, %v; want %+v", id, got, ok, want)
		}
	}
	bad := []string{
		"", "registry:", `registry:HKEY_CLASSES_ROOT\Foo`, `registry:HKEY_LOCAL_MACHINE`, `registry:HKEY_LOCAL_MACHINE\`,
		`package:Foo_1.0_x64__abc`, `registry:HKLM\`, `registry:\SOFTWARE\X`, `registry:HKLM\\SOFTWARE`, "registry:HKLM\\S\x00x",
		"registry:HKLM\\" + strings.Repeat("A", 600),
	}
	for _, id := range bad {
		if got, ok := ParseRegistryID(id); ok {
			t.Errorf("ParseRegistryID(%q) accepted as %+v", id, got)
		}
	}
}

func TestParseDisplayIcon(t *testing.T) {
	env := func(k string) string {
		if k == "ProgramFiles" {
			return `C:\Program Files`
		}
		return ""
	}
	cases := []struct {
		spec  string
		path  string
		index int
		ok    bool
	}{
		{`C:\Program Files\App\app.exe`, `C:\Program Files\App\app.exe`, 0, true},
		{`"C:\Program Files\App\app.exe",0`, `C:\Program Files\App\app.exe`, 0, true},
		{`"C:\Program Files\App\app.exe"`, `C:\Program Files\App\app.exe`, 0, true},
		{`C:\Windows\System32\shell32.dll,-123`, `C:\Windows\System32\shell32.dll`, -123, true},
		{`C:\App\app.ico,0`, `C:\App\app.ico`, 0, true},
		{`"%ProgramFiles%\App\app.exe", 12`, `C:\Program Files\App\app.exe`, 12, true},
		{`C:\App, Inc\app.exe`, `C:\App, Inc\app.exe`, 0, true},
		{`  "D:\X\a.exe" , -5  `, `D:\X\a.exe`, -5, true},
		{``, "", 0, false},
		{`   `, "", 0, false},
		{`"C:\Unclosed\app.exe`, "", 0, false},
		{`"C:\App\a.exe" /quiet`, "", 0, false},
		{`"C:\App\a.exe",abc`, "", 0, false},
		{`C:\App\a.exe,999999`, "", 0, false},
		{`C:\App\"quoted".exe`, "", 0, false},
	}
	for _, c := range cases {
		p, idx, ok := parseDisplayIcon(c.spec, env)
		if ok != c.ok || (ok && (p != c.path || idx != c.index)) {
			t.Errorf("parseDisplayIcon(%q) = %q,%d,%v; want %q,%d,%v", c.spec, p, idx, ok, c.path, c.index, c.ok)
		}
	}
}

const sampleManifest = `<?xml version="1.0" encoding="utf-8"?>
<Package xmlns="http://schemas.microsoft.com/appx/manifest/foundation/windows10" xmlns:uap="http://schemas.microsoft.com/appx/manifest/uap/windows10">
  <Properties><Logo>Assets\StoreLogo.png</Logo></Properties>
  <Applications>
    <Application Id="App">
      <uap:VisualElements DisplayName="Demo" Square150x150Logo="Assets\Square150x150Logo.png" Square44x44Logo="Assets\Square44x44Logo.png" Logo="Assets\Logo.png"/>
    </Application>
  </Applications>
</Package>`

func TestStoreManifestParsing(t *testing.T) {
	logos, err := ManifestLogos([]byte(sampleManifest))
	if err != nil {
		t.Fatalf("ManifestLogos: %v", err)
	}
	if len(logos) != 3 {
		t.Fatalf("logos = %+v", logos)
	}
	wantOrder := []string{"square44x44logo", "square150x150logo", "logo"}
	for i, w := range wantOrder {
		if logos[i].Base != w {
			t.Errorf("logo %d base = %q, want %q", i, logos[i].Base, w)
		}
	}
	if logos[0].Nominal != 44 || logos[0].RelPath != "Assets/Square44x44Logo.png" {
		t.Errorf("first logo = %+v", logos[0])
	}
	// Store logo from Properties is kept last when no Logo attribute exists.
	onlyProps := `<Package><Properties><Logo>Assets\Only.png</Logo></Properties></Package>`
	logos, err = ManifestLogos([]byte(onlyProps))
	if err != nil || len(logos) != 1 || logos[0].RelPath != "Assets/Only.png" {
		t.Fatalf("properties logo = %+v, %v", logos, err)
	}
	// Unsafe logo paths (traversal, absolute, drive, UNC) are ignored.
	unsafe := `<Package><Properties><Logo>..\evil.png</Logo></Properties><Applications><Application><VisualElements Square44x44Logo="C:\abs.png" Square150x150Logo="\\server\share\x.png" Logo="Assets\ok.png"/></Application></Applications></Package>`
	logos, err = ManifestLogos([]byte(unsafe))
	if err != nil || len(logos) != 1 || logos[0].RelPath != "Assets/ok.png" {
		t.Fatalf("unsafe logos not filtered: %+v, %v", logos, err)
	}
	if _, err := ManifestLogos([]byte("<Package><broken")); err == nil {
		t.Error("broken XML should fail")
	}
	if _, err := ManifestLogos([]byte("<NotPackage/>")); err == nil {
		t.Error("non-Package XML should fail")
	}
}

func TestResolveLogoPathVariants(t *testing.T) {
	dir := t.TempDir()
	assets := filepath.Join(dir, "Assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{
		"Square44x44Logo.png",
		"Square44x44Logo.scale-100.png",
		"Square44x44Logo.scale-150.png",
		"Square44x44Logo.scale-200.png",
		"Square44x44Logo.targetsize-48.png",
		"Square44x44Logo.targetsize-48_altform-unplated.png",
		"Square44x44Logo.scale-100_contrast-black.png",
		"Other.png",
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(assets, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	logo := LogoRef{RelPath: "Assets/Square44x44Logo.png", Nominal: 44, Base: "square44x44logo"}
	cases := map[int]string{
		72:  "Square44x44Logo.scale-200.png",
		48:  "Square44x44Logo.targetsize-48_altform-unplated.png",
		100: "Square44x44Logo.scale-200.png",
		24:  "Square44x44Logo.png", // natural 44 closest without going below? 44>=24 => 20
	}
	for want, file := range cases {
		got, ok := ResolveLogoPath(dir, logo, want, osListDir)
		if !ok {
			t.Errorf("want %d: no logo found", want)
			continue
		}
		if filepath.Base(got) != file {
			t.Errorf("want %d: got %s, want %s", want, filepath.Base(got), file)
		}
	}
	// A bigger logo attribute is preferred for the detail size when the small
	// logo has no variant large enough.
	bigDir := t.TempDir()
	writeTemp(t, bigDir, "Assets/Square44x44Logo.scale-100.png", []byte("x"))
	writeTemp(t, bigDir, "Assets/Square150x150Logo.png", []byte("x"))
	best, ok := ResolveLogoBest(bigDir, []LogoRef{
		{RelPath: "Assets/Square44x44Logo.png", Nominal: 44, Base: "square44x44logo"},
		{RelPath: "Assets/Square150x150Logo.png", Nominal: 150, Base: "square150x150logo"},
	}, 112, osListDir)
	if !ok || filepath.Base(best) != "Square150x150Logo.png" {
		t.Fatalf("ResolveLogoBest for 112 = %q, %v", best, ok)
	}
	// Nothing matching: false.
	missing := LogoRef{RelPath: "Assets\\Missing.png", Nominal: 44}
	if _, ok := ResolveLogoPath(dir, missing, 72, osListDir); ok {
		t.Error("missing logo should not resolve")
	}
	// Traversal logo is refused.
	if _, ok := ResolveLogoPath(dir, LogoRef{RelPath: `..\secret.png`, Nominal: 44}, 72, osListDir); ok {
		t.Error("traversal logo accepted")
	}
	// listDir failure: false.
	if _, ok := ResolveLogoPath(dir, logo, 72, func(string) ([]string, error) { return nil, os.ErrPermission }); ok {
		t.Error("unreadable folder should not resolve")
	}
}

// ---- fakes for the Manager ----

type fakeRegistry struct {
	mu    sync.Mutex
	icons map[string]string
	calls int
	block chan struct{}
}

func (f *fakeRegistry) DisplayIcon(id string) (string, bool) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.block != nil {
		<-f.block
	}
	v, ok := f.icons[id]
	return v, ok
}

type fakeStore struct {
	mu    sync.Mutex
	icons map[string]string
	calls int
}

func (f *fakeStore) StoreLogo(id string, size int) (string, bool) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	v, ok := f.icons[id]
	return v, ok
}

type fakeProcs struct {
	mu      sync.Mutex
	byPID   map[int]string
	byName  map[string]string
	pidCall int
}

func (f *fakeProcs) ExePath(pid int, name string) (string, bool) {
	f.mu.Lock()
	f.pidCall++
	f.mu.Unlock()
	v, ok := f.byPID[pid]
	return v, ok
}

func (f *fakeProcs) FindByName(name string) (string, bool) {
	v, ok := f.byName[strings.ToLower(name)]
	return v, ok
}

type fakeExtractor struct {
	mu        sync.Mutex
	results   map[string][]byte // "path|index"
	errs      map[string]bool
	panics    map[string]bool
	block     map[string]chan struct{}
	calls     []string
	delay     time.Duration
	cur, peak int
	png       []byte
}

func keyOf(path string, index int) string {
	return path + "|" + itoa(index)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func (f *fakeExtractor) Extract(path string, index, size int) ([]byte, error) {
	k := keyOf(path, index)
	f.mu.Lock()
	f.calls = append(f.calls, k)
	f.cur++
	if f.cur > f.peak {
		f.peak = f.cur
	}
	blockCh := f.block[k]
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.cur--
		f.mu.Unlock()
	}()
	if blockCh != nil {
		<-blockCh
	}
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.panics[k] {
		panic("extractor exploded")
	}
	if f.errs[k] {
		return nil, os.ErrInvalid
	}
	if b, ok := f.results[k]; ok {
		return b, nil
	}
	// Default: return a distinct PNG for any other path.
	return f.png, nil
}

func (f *fakeExtractor) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func newTestManager(t *testing.T, reg RegistryProvider, store StoreProvider, procs ProcessProvider, ex Extractor, cacheDir string) *Manager {
	t.Helper()
	m := NewManager(cacheDir, reg, store, procs, ex, func(string) bool { return true })
	m.Timeout = 2 * time.Second
	m.Workers = 4
	return m
}

func TestManagerRegistryStoreFolderAndFallbacks(t *testing.T) {
	base := t.TempDir()
	png1 := makePNG(t, 72, 72)
	goodExe := writeTemp(t, base, "good.exe", []byte("exe"))
	goodDLL := `C:\Windows\System32\shell32.dll`
	badExe := writeTemp(t, base, "bad.exe", []byte("exe"))
	storeDir := filepath.Join(base, "store")
	storePNG := writeTemp(t, storeDir, "logo.png", makePNG(t, 44, 44))
	damagedPNG := writeTemp(t, storeDir, "damaged.png", []byte("not a png"))
	appDir := filepath.Join(base, "apps", "My App")
	writeTemp(t, appDir, "MyApp.exe", []byte("exe"))
	writeTemp(t, appDir, "readme.txt", []byte("x"))
	wrongDir := filepath.Join(base, "apps", "Right App")
	writeTemp(t, wrongDir, "Wrong.exe", []byte("exe"))

	reg := &fakeRegistry{icons: map[string]string{
		"registry:HKLM\\GOOD":      `"` + goodExe + `",-123`,
		"registry:HKLM\\DLL":       goodDLL + `,-101`,
		"registry:HKLM\\DAMAGED":   badExe,
		"registry:HKLM\\NETWORK":   `\\server\share\app.exe`,
		"registry:HKLM\\UNCPATH":   `"\\server\share\app.ico",0`,
		"registry:HKLM\\DEVICE":    `\\.\C:\app.exe`,
		"registry:HKLM\\REMOVABLE": `E:\data\app.exe`,
	}}
	store := &fakeStore{icons: map[string]string{
		"package:Good_1.0_x64__abc":      storePNG,
		"package:Damaged_1.0_x64__abc":   damagedPNG,
		"package:Network_1.0_x64__abc":   `\\server\share\logo.png`,
		"package:Traversal_1.0_x64__abc": `C:\Apps\..\..\secret.png`,
	}}
	ex := &fakeExtractor{
		results: map[string][]byte{keyOf(goodExe, -123): png1, keyOf(goodDLL, -101): png1},
		errs:    map[string]bool{keyOf(badExe, 0): true},
		panics:  map[string]bool{},
		block:   map[string]chan struct{}{},
		png:     png1,
	}
	m := newTestManager(t, reg, store, nil, ex, "")
	driveOK := func(path string) bool {
		if strings.HasPrefix(path, `E:\`) {
			return false
		}
		return true
	}
	m.DriveOK = driveOK

	// 1. Registry exe with negative index.
	r := m.AppIcon(App{ID: "registry:HKLM\\GOOD", Name: "Good"}, 72)
	if r.Kind != KindPNG || r.Source != SourceRegistry {
		t.Fatalf("registry good = %+v", r)
	}
	decodeDataURL(t, r)
	// 2. Registry DLL with resource id.
	r = m.AppIcon(App{ID: "registry:HKLM\\DLL", Name: "Shell"}, 72)
	if r.Kind != KindPNG || r.Source != SourceRegistry {
		t.Fatalf("registry dll = %+v", r)
	}
	// 3. Missing DisplayIcon value -> folder fallback (name matches ignoring punctuation/case).
	r = m.AppIcon(App{ID: "registry:HKLM\\MISSING", Name: "my app", Path: appDir}, 72)
	if r.Kind != KindPNG || r.Source != SourceFolder {
		t.Fatalf("folder fallback = %+v", r)
	}
	if ex.calls[len(ex.calls)-1] != keyOf(filepath.Join(appDir, "MyApp.exe"), 0) {
		t.Fatalf("folder exe extract call = %v", ex.calls)
	}
	// 4. Damaged DisplayIcon -> folder fallback.
	r = m.AppIcon(App{ID: "registry:HKLM\\DAMAGED", Name: "My App", Path: appDir}, 72)
	if r.Kind != KindPNG || r.Source != SourceFolder {
		t.Fatalf("damaged fallback = %+v", r)
	}
	// 5. Wrong folder exe is never used.
	before := ex.callCount()
	r = m.AppIcon(App{ID: "registry:HKLM\\NOPE", Name: "Right App", Path: wrongDir}, 72)
	if r.Kind != KindLetter || r.Letter != "R" {
		t.Fatalf("wrong exe fallback = %+v", r)
	}
	if r.Color != TileColor("registry:HKLM\\NOPE") || r.Color == "" {
		t.Fatalf("tile colour = %q", r.Color)
	}
	if ex.callCount() != before {
		t.Fatalf("extractor called for non-matching exe: %v", ex.calls[before:])
	}
	// 6. Network and device paths never reach the extractor.
	before = ex.callCount()
	for _, id := range []string{"registry:HKLM\\NETWORK", "registry:HKLM\\UNCPATH", "registry:HKLM\\DEVICE", "registry:HKLM\\REMOVABLE"} {
		r = m.AppIcon(App{ID: id, Name: "Net App"}, 72)
		if r.Kind != KindLetter {
			t.Fatalf("%s = %+v, want letter tile", id, r)
		}
	}
	if ex.callCount() != before {
		t.Fatalf("extractor called for unsafe paths: %v", ex.calls[before:])
	}
	// 7. Store apps: real PNG logo, damaged logo, network logo, traversal logo.
	r = m.AppIcon(App{ID: "package:Good_1.0_x64__abc", Name: "Good Store"}, 40)
	if r.Kind != KindPNG || r.Source != SourceStore {
		t.Fatalf("store good = %+v", r)
	}
	for _, id := range []string{"package:Damaged_1.0_x64__abc", "package:Network_1.0_x64__abc", "package:Traversal_1.0_x64__abc", "package:Missing_1.0_x64__abc"} {
		r = m.AppIcon(App{ID: id, Name: "Missing App"}, 72)
		if r.Kind != KindLetter || r.Letter != "M" || r.Color != TileColor(id) {
			t.Fatalf("%s = %+v, want letter tile", id, r)
		}
	}
	// 8. Everything missing -> deterministic letter tile.
	r = m.AppIcon(App{ID: "registry:HKLM\\NOTHING", Name: "  zoom  "}, 72)
	if r.Kind != KindLetter || r.Letter != "Z" || r.Color != TileColor("registry:HKLM\\NOTHING") {
		t.Fatalf("missing = %+v", r)
	}
	// Invalid sizes fall back to the tile without calling providers.
	before = reg.calls
	if r = m.AppIcon(App{ID: "registry:HKLM\\GOOD", Name: "Good"}, 100); r.Kind != KindLetter {
		t.Fatalf("bad size = %+v", r)
	}
	if reg.calls != before {
		t.Fatal("bad size still called the provider")
	}
}

func TestSanitizeAndCacheKey(t *testing.T) {
	ids := []string{
		`../../etc/passwd`, `..\..\Windows\System32\evil`, `C:\Windows\notepad.exe`, `\\server\share\app`,
		`registry:HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{12345-ABCDE}`,
		`package:Some.App_1.2.3.4_x64__abcdef123456`, "名前 with spaces", strings.Repeat("x", 300), "", "///", "...",
	}
	seen := map[string]bool{}
	for _, id := range ids {
		s := SanitizeID(id)
		if s == "" || len(s) > 32 {
			t.Errorf("SanitizeID(%q) = %q (length)", id, s)
		}
		for _, r := range s {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				t.Errorf("SanitizeID(%q) = %q has unsafe rune %q", id, s, r)
			}
		}
		if strings.Contains(s, "..") || strings.HasPrefix(s, "-") || strings.HasSuffix(s, "-") {
			t.Errorf("SanitizeID(%q) = %q not clean", id, s)
		}
		k := CacheKey(id, "1.0", 72)
		if filepath.Base(k) != k || strings.ContainsAny(k, `/\:`) || !strings.HasSuffix(k, "-72.png") {
			t.Errorf("CacheKey(%q) = %q is not a bare file name", id, k)
		}
		if filepath.Base(k) != k {
			t.Errorf("key escapes cache dir: %q", k)
		}
		if len(k) > 80 {
			t.Errorf("cache key too long: %d", len(k))
		}
	}
	if CacheKey("a", "1", 72) != CacheKey("a", "1", 72) {
		t.Error("cache key is not deterministic")
	}
	if CacheKey("a", "1", 72) == CacheKey("a", "2", 72) || CacheKey("a", "1", 72) == CacheKey("a", "1", 112) || CacheKey("a", "1", 72) == CacheKey("b", "1", 72) {
		t.Error("cache key does not depend on id, version and size")
	}
	_ = seen
}

func TestManagerCacheByIDVersionAndDamagedCache(t *testing.T) {
	base := t.TempDir()
	cacheDir := filepath.Join(base, "icons")
	png1 := makePNG(t, 72, 72)
	png2 := makePNG(t, 112, 112)
	exe := writeTemp(t, base, "app.exe", []byte("exe"))
	mk := func() (*Manager, *fakeRegistry, *fakeExtractor) {
		reg := &fakeRegistry{icons: map[string]string{"registry:HKLM\\APP": exe}}
		ex := &fakeExtractor{results: map[string][]byte{keyOf(exe, 0): png1}, errs: map[string]bool{}, panics: map[string]bool{}, block: map[string]chan struct{}{}, png: png1}
		return newTestManager(t, reg, nil, nil, ex, cacheDir), reg, ex
	}
	m, reg, ex := mk()
	app := App{ID: "registry:HKLM\\APP", Name: "App", Version: "1.0"}
	r1 := m.AppIcon(app, 72)
	if r1.Kind != KindPNG || r1.Source != SourceRegistry {
		t.Fatalf("first = %+v", r1)
	}
	cacheFile := filepath.Join(cacheDir, CacheKey(app.ID, app.Version, 72))
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("cache file not written: %v", err)
	}
	// A new manager (new session) gets the same icon from disk without touching providers.
	m2, reg2, ex2 := mk()
	r2 := m2.AppIcon(app, 72)
	if r2.Kind != KindPNG || r2.Source != SourceCache || r2.DataURL != r1.DataURL {
		t.Fatalf("cached = %+v", r2)
	}
	if reg2.calls != 0 || ex2.callCount() != 0 {
		t.Fatalf("cache hit still called providers: reg=%d ex=%d", reg2.calls, ex2.callCount())
	}
	// Another version is a different cache entry and resolves again.
	app2 := app
	app2.Version = "2.0"
	r3 := m2.AppIcon(app2, 72)
	if r3.Kind != KindPNG || r3.Source != SourceRegistry || reg2.calls != 1 {
		t.Fatalf("new version = %+v regCalls=%d", r3, reg2.calls)
	}
	// Another pixel size resolves again and gets its own file.
	r4 := m2.AppIcon(app, 112)
	if r4.Kind != KindPNG || r4.Source != SourceRegistry {
		t.Fatalf("new size = %+v", r4)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, CacheKey(app.ID, app.Version, 112))); err != nil {
		t.Fatalf("112 cache missing: %v", err)
	}
	_ = png2
	// A damaged cache file is ignored and regenerated.
	if err := os.WriteFile(cacheFile, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	m3, reg3, ex3 := mk()
	r5 := m3.AppIcon(app, 72)
	if r5.Kind != KindPNG || r5.Source != SourceRegistry || reg3.calls != 1 || ex3.callCount() != 1 {
		t.Fatalf("damaged cache = %+v reg=%d ex=%d", r5, reg3.calls, ex3.callCount())
	}
	data, err := os.ReadFile(cacheFile)
	if err != nil || !validPNG(data, DefaultMaxImage) {
		t.Fatalf("cache not repaired: %v", err)
	}
	// ClearMemo forgets memory but keeps the cache folder.
	m3.ClearMemo()
	r6 := m3.AppIcon(app, 72)
	if r6.Kind != KindPNG || r6.Source != SourceCache {
		t.Fatalf("after ClearMemo = %+v", r6)
	}
	// Empty cache dir disables disk caching but still works in memory.
	m4, reg4, _ := mk()
	m4.CacheDir = ""
	_ = reg4
	if r := m4.AppIcon(App{ID: "registry:HKLM\\APP", Name: "App", Version: "3"}, 72); r.Kind != KindPNG {
		t.Fatalf("no cache dir = %+v", r)
	}
	// Cache path guard refuses keys that would escape the folder.
	if p := m.cachePath(`..\evil.png`); p != "" {
		t.Fatalf("cachePath accepted traversal: %q", p)
	}
	_ = reg
	_ = ex
}

func TestProcessIcon(t *testing.T) {
	base := t.TempDir()
	png1 := makePNG(t, 40, 40)
	okExe := writeTemp(t, base, "MyProc.exe", []byte("exe"))
	otherExe := writeTemp(t, base, "Other.exe", []byte("exe"))
	procs := &fakeProcs{
		byPID:  map[int]string{100: okExe, 200: otherExe, 300: `\\server\share\proc.exe`},
		byName: map[string]string{"myproc": okExe, "otherproc": otherExe},
	}
	ex := &fakeExtractor{results: map[string][]byte{keyOf(okExe, 0): png1}, errs: map[string]bool{}, panics: map[string]bool{}, block: map[string]chan struct{}{}, png: png1}
	m := newTestManager(t, nil, nil, procs, ex, "")

	// By PID with matching executable name.
	if r := m.ProcessIcon(100, "MyProc"); r.Kind != KindPNG || r.Source != SourceProcess {
		t.Fatalf("pid match = %+v", r)
	}
	// PID points at a different executable (reused PID): refused, name lookup used.
	ex.mu.Lock()
	ex.calls = nil
	ex.mu.Unlock()
	m.ClearMemo()
	if r := m.ProcessIcon(200, "MyProc"); r.Kind != KindPNG || r.Source != SourceProcess {
		t.Fatalf("stale pid = %+v", r)
	}
	ex.mu.Lock()
	for _, c := range ex.calls {
		if strings.Contains(c, "Other.exe") {
			t.Fatalf("extractor used wrong process exe: %v", ex.calls)
		}
	}
	ex.mu.Unlock()
	// Network process path is refused.
	m.ClearMemo()
	before := ex.callCount()
	if r := m.ProcessIcon(300, "NetProc"); r.Kind != KindLetter || r.Letter != "N" {
		t.Fatalf("network proc = %+v", r)
	}
	if ex.callCount() != before {
		t.Fatal("extractor called for network process path")
	}
	// Name-only lookup (PID unknown, Mole sent null pid).
	m.ClearMemo()
	if r := m.ProcessIcon(0, "OtherProc"); r.Kind != KindLetter && r.Kind != KindPNG {
		t.Fatalf("name lookup = %+v", r)
	}
	// Missing process -> letter tile.
	m.ClearMemo()
	m.Procs = &fakeProcs{byPID: map[int]string{}, byName: map[string]string{}}
	if r := m.ProcessIcon(999, "chrome"); r.Kind != KindLetter || r.Letter != "C" || r.Color != TileColor("chrome") {
		t.Fatalf("missing proc = %+v", r)
	}
	if r := m.ProcessIcon(1, "   "); r.Kind != KindNone {
		t.Fatalf("empty name = %+v", r)
	}
}

func TestTimeoutsPanicRecoveryAndWorkerPool(t *testing.T) {
	base := t.TempDir()
	png1 := makePNG(t, 72, 72)
	blockExe := writeTemp(t, base, "block.exe", []byte("exe"))
	panicExe := writeTemp(t, base, "panic.exe", []byte("exe"))
	goodExe := writeTemp(t, base, "good.exe", []byte("exe"))
	release := make(chan struct{})
	ex := &fakeExtractor{
		results: map[string][]byte{keyOf(goodExe, 0): png1},
		errs:    map[string]bool{},
		panics:  map[string]bool{keyOf(panicExe, 0): true},
		block:   map[string]chan struct{}{keyOf(blockExe, 0): release},
		png:     png1,
		delay:   25 * time.Millisecond,
	}
	reg := &fakeRegistry{icons: map[string]string{
		"registry:HKLM\\BLOCK": blockExe,
		"registry:HKLM\\PANIC": panicExe,
		"registry:HKLM\\GOOD":  goodExe,
	}}
	m := newTestManager(t, reg, nil, nil, ex, "")
	m.Timeout = 120 * time.Millisecond
	m.Workers = 2

	// Hanging extractor: returns a letter tile within the timeout.
	start := time.Now()
	r := m.AppIcon(App{ID: "registry:HKLM\\BLOCK", Name: "Hang"}, 72)
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Fatalf("timeout took %v", d)
	}
	if r.Kind != KindLetter || r.Letter != "H" {
		t.Fatalf("timeout result = %+v", r)
	}
	close(release) // let the hung worker finish

	// Panicking extractor is recovered.
	if r := m.AppIcon(App{ID: "registry:HKLM\\PANIC", Name: "Boom"}, 72); r.Kind != KindLetter || r.Letter != "B" {
		t.Fatalf("panic result = %+v", r)
	}
	// Panicking provider is recovered too.
	panicReg := &panickingRegistry{}
	m2 := newTestManager(t, panicReg, nil, nil, ex, "")
	m2.Timeout = 300 * time.Millisecond
	if r := m2.AppIcon(App{ID: "registry:HKLM\\X", Name: "Provider"}, 72); r.Kind != KindLetter {
		t.Fatalf("provider panic result = %+v", r)
	}
	// Hanging provider times out.
	blockReg := &fakeRegistry{icons: map[string]string{}, block: make(chan struct{})}
	m3 := newTestManager(t, blockReg, nil, nil, ex, "")
	m3.Timeout = 100 * time.Millisecond
	start = time.Now()
	if r := m3.AppIcon(App{ID: "registry:HKLM\\HANG", Name: "Hang"}, 72); r.Kind != KindLetter {
		t.Fatalf("provider timeout result = %+v", r)
	}
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Fatalf("provider timeout took %v", d)
	}
	close(blockReg.block)

	// Worker pool: never more than Workers extractions at once.
	ex2 := &fakeExtractor{results: map[string][]byte{}, errs: map[string]bool{}, panics: map[string]bool{}, block: map[string]chan struct{}{}, png: png1, delay: 15 * time.Millisecond}
	for i := 0; i < 12; i++ {
		ex2.results[keyOf(goodExe, 0)] = png1
	}
	reg2 := &fakeRegistry{icons: map[string]string{}}
	for i := 0; i < 12; i++ {
		id := "registry:HKLM\\P" + itoa(i)
		reg2.icons[id] = goodExe
	}
	m4 := newTestManager(t, reg2, nil, nil, ex2, "")
	m4.Workers = 2
	m4.Timeout = 3 * time.Second
	var wg sync.WaitGroup
	var pngCount int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		id := "registry:HKLM\\P" + itoa(i)
		go func() {
			defer wg.Done()
			if r := m4.AppIcon(App{ID: id, Name: "P"}, 72); r.Kind == KindPNG {
				atomic.AddInt32(&pngCount, 1)
			}
		}()
	}
	wg.Wait()
	if pngCount != 12 {
		t.Fatalf("png count = %d", pngCount)
	}
	ex2.mu.Lock()
	peak := ex2.peak
	ex2.mu.Unlock()
	if peak > 2 {
		t.Fatalf("worker pool exceeded: peak %d", peak)
	}
}

type panickingRegistry struct{}

func (panickingRegistry) DisplayIcon(string) (string, bool) { panic("registry exploded") }

func TestTwoHundredSyntheticApps(t *testing.T) {
	base := t.TempDir()
	cacheDir := filepath.Join(base, "icons")
	png72 := makePNG(t, 72, 72)
	png112 := makePNG(t, 112, 112)
	reg := &fakeRegistry{icons: map[string]string{}}
	store := &fakeStore{icons: map[string]string{}}
	ex := &fakeExtractor{results: map[string][]byte{}, errs: map[string]bool{}, panics: map[string]bool{}, block: map[string]chan struct{}{}, png: png72}
	var apps []App
	add := func(a App) { apps = append(apps, a) }

	// 60 registry apps: 40 with a working DisplayIcon, 20 missing.
	for i := 0; i < 60; i++ {
		id := "registry:HKLM\\SOFTWARE\\Test\\App" + itoa(i)
		apps = append(apps, App{ID: id, Name: "Reg App " + itoa(i), Version: "1.0"})
		if i < 40 {
			exe := writeTemp(t, base, filepath.Join("reg", "app"+itoa(i)+".exe"), []byte("exe"))
			reg.icons[id] = exe
			ex.results[keyOf(exe, 0)] = png72
		}
	}
	// 50 Store apps: 30 with a PNG logo, 20 without.
	for i := 0; i < 50; i++ {
		id := "package:Test.Store" + itoa(i) + "_1.0_x64__abc"
		apps = append(apps, App{ID: id, Name: "Store App " + itoa(i), Version: "2.0"})
		if i < 30 {
			logo := writeTemp(t, base, filepath.Join("store", "logo"+itoa(i)+".png"), makePNG(t, 44, 44))
			store.icons[id] = logo
		}
	}
	// 40 registry apps with no DisplayIcon: 20 have a clearly matching exe in the folder, 20 have a wrong exe.
	for i := 0; i < 40; i++ {
		name := "Folder App " + itoa(i)
		dir := filepath.Join(base, "folder", itoa(i))
		if i < 20 {
			writeTemp(t, dir, "Folder App "+itoa(i)+".exe", []byte("exe"))
		} else {
			writeTemp(t, dir, "TotallyDifferent.exe", []byte("exe"))
		}
		apps = append(apps, App{ID: "registry:HKLM\\Folder\\" + itoa(i), Name: name, Version: "1", Path: dir})
	}
	// 50 apps with no source at all.
	for i := 0; i < 50; i++ {
		add(App{ID: "registry:HKLM\\Nothing\\" + itoa(i), Name: "Bare App " + itoa(i)})
	}
	if len(apps) != 200 {
		t.Fatalf("synthetic apps = %d", len(apps))
	}
	m := NewManager(cacheDir, reg, store, nil, ex, func(string) bool { return true })
	m.Timeout = 5 * time.Second
	m.Workers = 4

	var mu sync.Mutex
	counts := map[string]int{}
	tiles := 0
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, app := range apps {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, app App) {
			defer wg.Done()
			defer func() { <-sem }()
			size := SizeList
			if i%5 == 0 {
				size = SizeDetail
			}
			_ = png112
			r := m.AppIcon(app, size)
			mu.Lock()
			defer mu.Unlock()
			switch r.Kind {
			case KindPNG:
				counts[r.Source]++
			case KindLetter:
				tiles++
				if r.Letter == "" || r.Color == "" {
					t.Errorf("letter tile incomplete for %s: %+v", app.ID, r)
				}
			default:
				t.Errorf("unexpected kind for %s: %+v", app.ID, r)
			}
		}(i, app)
	}
	wg.Wait()
	if counts[SourceRegistry] != 40 || counts[SourceStore] != 30 || counts[SourceFolder] != 20 || tiles != 110 {
		t.Fatalf("counts = %v, tiles = %d, want registry 40, store 30, folder 20, tiles 110", counts, tiles)
	}
	// A second pass is served from memory and does not call providers again.
	regCalls := reg.calls
	storeCalls := store.calls
	exCalls := ex.callCount()
	for i, app := range apps {
		size := SizeList
		if i%5 == 0 {
			size = SizeDetail
		}
		r := m.AppIcon(app, size)
		if r.Kind == "" {
			t.Fatalf("second pass empty for %s", app.ID)
		}
	}
	if reg.calls != regCalls || store.calls != storeCalls || ex.callCount() != exCalls {
		t.Fatalf("second pass called providers: reg %d->%d store %d->%d ex %d->%d", regCalls, reg.calls, storeCalls, store.calls, exCalls, ex.callCount())
	}
}
