package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"Burrow/internal/appview"
	"Burrow/internal/icons"
	"Burrow/internal/mole"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 72, 72))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 10, 20, 30, 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type testRegProvider struct {
	mu    sync.Mutex
	icons map[string]string
	calls int
}

func (p *testRegProvider) DisplayIcon(id string) (string, bool) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	v, ok := p.icons[id]
	return v, ok
}

type testStoreProvider struct{}

func (testStoreProvider) StoreLogo(string, int) (string, bool) { return "", false }

type testProcProvider struct {
	byPID  map[int]string
	byName map[string]string
}

func (p *testProcProvider) ExePath(pid int, name string) (string, bool) {
	v, ok := p.byPID[pid]
	return v, ok
}

func (p *testProcProvider) FindByName(name string) (string, bool) {
	v, ok := p.byName[strings.ToLower(name)]
	return v, ok
}

type testExtractor struct {
	mu    sync.Mutex
	paths map[string][]byte
	calls []string
}

func (e *testExtractor) Extract(path string, index, size int) ([]byte, error) {
	e.mu.Lock()
	e.calls = append(e.calls, path)
	b, ok := e.paths[path]
	e.mu.Unlock()
	if !ok {
		return nil, os.ErrNotExist
	}
	return b, nil
}

func (e *testExtractor) callPaths() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.calls...)
}

func optStr(s string) mole.Opt[string] { return mole.Opt[string]{Value: s, OK: true} }

func setupIconTest(t *testing.T) (*settingsHarness, *testRegProvider, *testExtractor, string, string) {
	t.Helper()
	h := newSettingsHarness(t)
	base := t.TempDir()
	goodExe := filepath.Join(base, "GoodApp.exe")
	if err := os.WriteFile(goodExe, []byte("exe"), 0o600); err != nil {
		t.Fatal(err)
	}
	pngData := tinyPNG(t)
	reg := &testRegProvider{icons: map[string]string{
		"registry:HKEY_LOCAL_MACHINE\\SOFTWARE\\Test\\Good": `"` + goodExe + `",0`,
		"registry:HKEY_LOCAL_MACHINE\\SOFTWARE\\Test\\Net":  `\\server\share\app.exe`,
	}}
	ex := &testExtractor{paths: map[string][]byte{goodExe: pngData}}
	h.app.icons = icons.NewManager(filepath.Join(base, "icons"), reg, testStoreProvider{}, &testProcProvider{}, ex, func(string) bool { return true })
	h.app.icons.Timeout = 2 * time.Second
	goodID := "registry:HKEY_LOCAL_MACHINE\\SOFTWARE\\Test\\Good"
	netID := "registry:HKEY_LOCAL_MACHINE\\SOFTWARE\\Test\\Net"
	h.app.appsSession = appview.NewAppsSession("", func(ctx context.Context) ([]mole.UninstallEntry, error) {
		return []mole.UninstallEntry{
			{Name: optStr("Good App"), ID: optStr(goodID), Source: optStr("Registry"), Version: optStr("1.0"), Path: optStr(base)},
			{Name: optStr("Net App"), ID: optStr(netID), Source: optStr("Registry")},
		}, nil
	})
	h.app.appsSession.Start(context.Background())
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p := h.app.appsSession.Payload()
		if p.HasList && !p.Scanning {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	return h, reg, ex, goodID, netID
}

func TestGetAppIconOnlyAcceptsIDsFromGoList(t *testing.T) {
	h, reg, ex, goodID, netID := setupIconTest(t)
	a := h.app

	// A real app id from Go's list gets its registry icon.
	r := a.GetAppIcon(goodID, icons.SizeList)
	if r.Kind != icons.KindPNG || r.Source != icons.SourceRegistry {
		t.Fatalf("good app icon = %+v", r)
	}
	if got := ex.callPaths(); len(got) != 1 || got[0] != filepath.Join(filepath.Dir(got[0]), "GoodApp.exe") {
		t.Fatalf("extractor paths = %v", got)
	}
	// A valid id whose registry value points at a network path is refused in Go
	// before extraction and becomes a letter tile.
	if r := a.GetAppIcon(netID, 72); r.Kind != icons.KindLetter {
		t.Fatalf("network DisplayIcon for %s = %+v, want letter tile", netID, r)
	}
	if got := ex.callPaths(); len(got) != 1 {
		t.Fatalf("network DisplayIcon reached extractor: %v", got)
	}
	calls, exCalls := reg.calls, len(ex.callPaths())

	// Paths, traversal strings, network paths, unknown ids and bad sizes sent
	// by a compromised frontend are refused without touching providers/disk.
	rejected := []struct {
		id   string
		size int
	}{
		{`C:\Windows\notepad.exe`, 72},
		{`..\..\Windows\System32\cmd.exe`, 72},
		{`\\server\share\app.exe`, 72},
		{`/etc/passwd`, 72},
		{"registry:HKEY_LOCAL_MACHINE\\SOFTWARE\\Test\\Nonexistent", 72},
		{"", 72},
		{goodID, 70}, {goodID, 0}, {goodID, 256}, {goodID, -72},
	}
	for _, c := range rejected {
		if r := a.GetAppIcon(c.id, c.size); r.Kind != icons.KindNone {
			t.Errorf("GetAppIcon(%q, %d) = %+v, want none", c.id, c.size, r)
		}
	}
	if reg.calls != calls {
		t.Fatalf("rejected calls still queried registry: %d -> %d", calls, reg.calls)
	}
	if got := ex.callPaths(); len(got) != exCalls {
		t.Fatalf("rejected calls reached extractor: %v", got)
	}
	// The network DisplayIcon was fetched by Go and refused before extraction.
	for _, p := range ex.callPaths() {
		if strings.Contains(p, "server") {
			t.Fatalf("network path reached extractor: %v", ex.callPaths())
		}
	}
	// Detail size works and resolves independently.
	if r := a.GetAppIcon(goodID, icons.SizeDetail); r.Kind != icons.KindPNG {
		t.Fatalf("detail icon = %+v", r)
	}
}

func TestGetProcessIconOnlyAcceptsProcessesFromStatus(t *testing.T) {
	h := newSettingsHarness(t)
	a := h.app
	base := t.TempDir()
	demoExe := filepath.Join(base, "DemoProc.exe")
	nopidExe := filepath.Join(base, "NoPidProc.exe")
	for _, p := range []string{demoExe, nopidExe} {
		if err := os.WriteFile(p, []byte("exe"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pngData := tinyPNG(t)
	ex := &testExtractor{paths: map[string][]byte{demoExe: pngData, nopidExe: pngData}}
	a.icons = icons.NewManager(filepath.Join(base, "icons"), nil, nil, &testProcProvider{
		byPID:  map[int]string{4242: demoExe},
		byName: map[string]string{"demoproc": demoExe, "nopidproc": nopidExe},
	}, ex, func(string) bool { return true })
	a.icons.Timeout = 2 * time.Second
	a.status.Apply(mole.Status{
		HealthScore: mole.Opt[float64]{Value: 90, OK: true},
		TopProcesses: mole.Opt[[]mole.TopProcess]{OK: true, Value: []mole.TopProcess{
			{Name: optStr("DemoProc"), PID: mole.Opt[int]{Value: 4242, OK: true}, CPU: mole.Opt[float64]{Value: 1, OK: true}},
			{Name: optStr("NoPidProc")},
		}},
	})

	if r := a.GetProcessIcon(4242, "DemoProc"); r.Kind != icons.KindPNG || r.Source != icons.SourceProcess {
		t.Fatalf("pid process icon = %+v", r)
	}
	// PID absent from Mole's data: name from status is enough.
	if r := a.GetProcessIcon(0, "NoPidProc"); r.Kind != icons.KindPNG {
		t.Fatalf("name-only process icon = %+v", r)
	}
	calls := len(ex.callPaths())
	for _, c := range []struct {
		pid  int
		name string
	}{
		{4242, "Other"}, {1111, "DemoProc"}, {0, `C:\Windows\notepad.exe`},
		{0, `\\server\share\evil.exe`}, {4242, "NoPidProc"}, {0, ""},
	} {
		if r := a.GetProcessIcon(c.pid, c.name); r.Kind != icons.KindNone {
			t.Errorf("GetProcessIcon(%d, %q) = %+v, want none", c.pid, c.name, r)
		}
	}
	if len(ex.callPaths()) != calls {
		t.Fatalf("rejected process requests reached extractor: %v", ex.callPaths())
	}
}
