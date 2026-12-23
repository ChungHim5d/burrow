//go:build burrowtest

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"Burrow/internal/recycle"
	"Burrow/internal/settings"
	"Burrow/internal/testsandbox"
	"Burrow/internal/uninstall"
)

// TEST BUILD ONLY (build tag burrowtest). Never compiled into the release exe.
// It lets the screenshot driver run JavaScript in the page via a command file
// and wires sandbox fakes for the uninstall/leftovers flow.

func setupDownloadsDir() (string, error) {
	if p := os.Getenv("BURROW_TEST_DOWNLOADS"); p != "" {
		return p, nil
	}
	return setupDownloadsDirReal()
}

func (a *App) applyTestHarness() {
	if os.Getenv("BURROW_TEST_UNINSTALL") == "" {
		return
	}
	root := os.Getenv("BURROW_SANDBOX_ROOT")
	home := os.Getenv("USERPROFILE")
	appdata := os.Getenv("APPDATA")
	local := os.Getenv("LOCALAPPDATA")
	guard := func(op, p string) error {
		if root == "" {
			return errors.New("no sandbox root")
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, abs)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("test harness refused %s %s outside sandbox", op, p)
		}
		return nil
	}
	key := `HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\DemoStudio`
	install := filepath.Join(local, "Programs", "Demo Studio")
	_ = os.MkdirAll(filepath.Join(install, "cache"), 0o755)
	_ = os.WriteFile(filepath.Join(install, "DemoStudio.exe"), []byte("MZ"), 0o755)
	_ = os.WriteFile(filepath.Join(install, "cache", "shader.bin"), make([]byte, 40000), 0o644)
	_ = os.WriteFile(filepath.Join(install, "cache", "thumb.bin"), make([]byte, 20000), 0o644)
	_ = os.MkdirAll(filepath.Join(appdata, "Demo Studio"), 0o755)
	_ = os.WriteFile(filepath.Join(appdata, "Demo Studio", "settings.json"), []byte(`{"layouts":1}`), 0o644)
	reg := testsandbox.NewFakeRegistry()
	reg.Set(key, "DisplayName", "Demo Studio")
	reg.Set(key, "DisplayVersion", "4.2.0")
	reg.Set(key, "Publisher", "Lumen Labs")
	reg.Set(key, "InstallLocation", install)
	reg.Set(key, "UninstallString", `"`+filepath.Join(install, "DemoStudio.exe")+`" /x`)
	launcher := &testsandbox.FakeLauncher{OnLaunch: func(exe string, args []string, p *testsandbox.FakeProcess) {
		_ = reg.DeleteKey(key)
		p.Exit(0)
	}}
	a.uninstallMgr = uninstall.New(uninstall.Config{
		Registry:     reg,
		Launcher:     launcher,
		Bin:          testBin{},
		FS:           &recycle.LocalFS{Guard: guard},
		Clock:        realClock{},
		DataDir:      settings.DataDir(),
		AppData:      appdata,
		LocalAppData: local,
		UserProfile:  home,
		Env:          os.Getenv,
		PollInterval: 250 * time.Millisecond,
		ListApps:     a.listedApps,
		OnGone:       a.onAppGone,
		Guard:        guard,
		Self:         uninstall.SelfInfo{ExePath: filepath.Join(local, "Programs", "Burrow", "BurrowTest.exe"), OwnFolders: []string{settings.DataDir()}},
	})
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

type testBin struct{}

func (testBin) Move(path string) error { return errors.New("test harness: Recycle Bin move disabled") }

type hookCmd struct {
	JS string `json:"js"`
}

// startTestHook polls BURROW_TEST_CMD for JSON-lines {"js":"..."} and runs
// each script in the window. The page reports results through LogFrontend.
func (a *App) startTestHook() {
	path := os.Getenv("BURROW_TEST_CMD")
	if path == "" {
		return
	}
	go func() {
		var offset int64
		for {
			data, err := os.ReadFile(path)
			if err == nil && int64(len(data)) > offset {
				chunk := string(data[offset:])
				if idx := strings.LastIndex(chunk, "\n"); idx >= 0 {
					complete := chunk[:idx+1]
					offset += int64(len(complete))
					for _, line := range strings.Split(strings.TrimSpace(complete), "\n") {
						var c hookCmd
						if json.Unmarshal([]byte(line), &c) == nil && c.JS != "" && a.ctx != nil {
							wailsruntime.WindowExecJS(a.ctx, c.JS)
						}
					}
				}
			}
			time.Sleep(80 * time.Millisecond)
		}
	}()
}
