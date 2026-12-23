package appview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/mole"
)

func syntheticEntries() []mole.UninstallEntry {
	str := func(s string) mole.Opt[string] { return mole.Opt[string]{Value: s, OK: true} }
	return []mole.UninstallEntry{
		{Name: str("Alpha App"), ID: str("registry:alpha"), Source: str("Registry"), SizeBytes: mole.Opt[int64]{Value: 2048, OK: true}},
		{Name: str("Beta App"), ID: str("registry:beta"), Source: str("Registry")},
	}
}

func waitAppsIdle(t *testing.T, s *AppsSession) AppsStateView {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		p := s.Payload()
		if !p.Scanning {
			return p
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("apps session did not finish")
	return AppsStateView{}
}

func TestAppsSessionSavesAndShowsCachedListWhileScanning(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "Burrow", "apps-cache.json")
	fixedNow := time.Date(2026, 12, 23, 15, 0, 0, 0, time.UTC)
	calls := 0
	s := NewAppsSession(cache, func(context.Context) ([]mole.UninstallEntry, error) {
		calls++
		return syntheticEntries(), nil
	})
	s.now = func() time.Time { return fixedNow }
	if p := s.Payload(); p.HasList || p.Apps == nil || len(p.Apps) != 0 {
		t.Fatalf("empty payload before scan = %+v", p)
	}
	s.Start(context.Background())
	p := waitAppsIdle(t, s)
	if calls != 1 || !p.HasList || p.FromCache || len(p.Apps) != 2 || p.Error != "" || p.Missing {
		t.Fatalf("after scan = %+v (calls %d)", p, calls)
	}
	if p.ScannedAt != fixedNow.UnixMilli() {
		t.Fatalf("scannedAt = %d, want %d", p.ScannedAt, fixedNow.UnixMilli())
	}
	if p.Apps[0].Name != "Alpha App" || p.Apps[1].Name != "Beta App" {
		t.Fatalf("apps = %+v", p.Apps)
	}
	data, err := os.ReadFile(cache)
	if err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	if !strings.Contains(string(data), "Alpha App") || strings.Contains(string(data), "chung") {
		t.Fatalf("unexpected cache contents: %s", data)
	}

	// New session loads the cache without running mo, then shows that list
	// while a slow scan is running. Cancel stops the scan and keeps the list.
	started := make(chan struct{})
	ctxDone := make(chan struct{})
	var gotErr error
	s2 := NewAppsSession(cache, func(ctx context.Context) ([]mole.UninstallEntry, error) {
		close(started)
		<-ctx.Done()
		gotErr = ctx.Err()
		close(ctxDone)
		return nil, ctx.Err()
	})
	before := s2.Payload()
	if !before.HasList || !before.FromCache || len(before.Apps) != 2 || before.ScannedAt != fixedNow.UnixMilli() {
		t.Fatalf("cached payload = %+v", before)
	}
	s2.Start(context.Background())
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("scan did not start")
	}
	mid := s2.Payload()
	if !mid.Scanning || !mid.HasList || !mid.FromCache || len(mid.Apps) != 2 || mid.StartedAt == 0 {
		t.Fatalf("during scan payload = %+v", mid)
	}
	// Starting again while scanning must not launch a second mo process.
	s2.Start(context.Background())
	s2.Cancel()
	select {
	case <-ctxDone:
	default:
		t.Fatal("cancel did not cancel the context passed to mo")
	}
	if !errors.Is(gotErr, context.Canceled) {
		t.Fatalf("list func err = %v, want context.Canceled", gotErr)
	}
	after := s2.Payload()
	if after.Scanning || !after.Cancelled || !after.HasList || len(after.Apps) != 2 {
		t.Fatalf("after cancel payload = %+v", after)
	}
	// Closing a session with a running scan is safe.
	s3 := NewAppsSession("", func(ctx context.Context) ([]mole.UninstallEntry, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	s3.Start(context.Background())
	s3.Close()
	if s3.Payload().Scanning {
		t.Fatal("Close left scan running")
	}
}

func TestAppsSessionMissingAndCorruptCache(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "apps-cache.json")
	if err := os.WriteFile(cache, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewAppsSession(cache, func(context.Context) ([]mole.UninstallEntry, error) {
		return nil, mole.ErrNotInstalled
	})
	if p := s.Payload(); p.HasList || p.FromCache {
		t.Fatalf("corrupt cache should be ignored: %+v", p)
	}
	s.Start(context.Background())
	p := waitAppsIdle(t, s)
	if !p.Missing || p.Error == "" || p.HasList {
		t.Fatalf("missing payload = %+v", p)
	}
}

func TestAppsSessionTimeoutCountsAsCancelled(t *testing.T) {
	s := NewAppsSession("", func(ctx context.Context) ([]mole.UninstallEntry, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("mole: uninstall: %w", ctx.Err())
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	s.Start(ctx)
	p := waitAppsIdle(t, s)
	if !p.Cancelled || p.Scanning {
		t.Fatalf("timeout payload = %+v", p)
	}
}

func TestAppsCachePathUsesAppData(t *testing.T) {
	old, had := os.LookupEnv("APPDATA")
	t.Cleanup(func() {
		if had {
			os.Setenv("APPDATA", old)
		} else {
			os.Unsetenv("APPDATA")
		}
	})
	os.Setenv("APPDATA", `C:\Users\me\AppData\Roaming`)
	got := AppsCachePath()
	want := `C:\Users\me\AppData\Roaming\Burrow\apps-cache.json`
	if got != want {
		t.Fatalf("AppsCachePath = %q, want %q", got, want)
	}
}
