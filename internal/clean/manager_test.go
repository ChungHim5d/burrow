package clean

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/mole"
	"Burrow/internal/testsandbox"
	"Burrow/internal/whitelist"
)

type harness struct {
	sb         *testsandbox.Sandbox
	client     *mole.Client
	mgr        *Manager
	now        time.Time
	dataDir    string
	listPath   string
	whitePath  string
	freeBefore int64
	freeAfter  int64
	freeCalls  int
	freeErr    bool
	busy       bool
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	sb := testsandbox.New(t)
	h := &harness{
		sb:         sb,
		now:        time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
		dataDir:    filepath.Join(sb.AppData, "Burrow"),
		listPath:   filepath.Join(sb.Home, ".config", "mole", "clean-list.txt"),
		whitePath:  filepath.Join(sb.Home, ".config", "mole", "whitelist.txt"),
		freeBefore: 1000,
		freeAfter:  1000,
	}
	h.client = &mole.Client{MoPath: sb.MoPath, ExtraEnv: sb.MoEnv(), CleanListPath: h.listPath}
	cfg := Config{
		Client:        h.client,
		WhitelistPath: h.whitePath,
		DataDir:       h.dataDir,
		WindowsDrive:  "C",
		Now:           func() time.Time { return h.now },
		FreeSpace: func(string) (int64, error) {
			h.freeCalls++
			if h.freeErr {
				return 0, errors.New("not measurable")
			}
			if h.freeCalls == 1 {
				return h.freeBefore, nil
			}
			return h.freeAfter, nil
		},
		FixedDrive: func(letter string) bool { return letter == "C" },
		MoBusy: func() (string, bool) {
			if h.busy {
				return "Mole is being updated. Wait for it to finish before running Clean.", true
			}
			return "", false
		},
		MoPath: func() (string, error) { return sb.MoPath, nil },
		Guard:  sb.Guard,
	}
	h.mgr = New(cfg)
	return h
}

func (h *harness) setMo(t *testing.T, cfg testsandbox.MoConfig) {
	t.Helper()
	_ = h.sb.Remove(h.sb.ConfigPath + ".count")
	if err := h.sb.SetMoConfig(cfg); err != nil {
		t.Fatalf("SetMoConfig: %v", err)
	}
}

func (h *harness) waitPhase(t *testing.T, want string) StateView {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		st := h.mgr.GetState()
		if st.Phase == want && (want == PhaseDone || st.Run == nil || st.Run.Status != "running") {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for phase %q; state = %+v", want, st)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (h *harness) waitRunDone(t *testing.T) StateView {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := h.mgr.GetState()
		if st.Run != nil && st.Run.Status != "running" && st.Phase == PhaseDone {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for run; state = %+v", st)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (h *harness) assertOnlyAllowedMoCalls(t *testing.T) {
	t.Helper()
	for _, c := range h.sb.Calls() {
		ok := (len(c.Args) == 1 && c.Args[0] == "clean") ||
			(len(c.Args) == 2 && c.Args[0] == "clean" && c.Args[1] == "--dry-run")
		if !ok {
			t.Fatalf("unexpected mo arguments recorded: %q", c.Args)
		}
		if c.Env["USERPROFILE"] != h.sb.Home {
			t.Fatalf("mo ran with USERPROFILE %q, want sandbox %q", c.Env["USERPROFILE"], h.sb.Home)
		}
	}
}

var defaultDryRunText = "\x1b[1;35m➤ User essentials\x1b[0m\n" +
	"  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(2 items, 7.4MB dry)\x1b[0m\n" +
	"\x1b[1;35m➤ Browser caches\x1b[0m\n" +
	"  \x1b[0;33m○ \x1b[0mBrowser cache \x1b[0;33m(1 item, 55.3MB dry)\x1b[0m\n" +
	strings.Repeat("=", 70) + "\n" +
	"\x1b[0;34mDry run complete - no changes made\x1b[0m\n" +
	"Potential space: \x1b[0;32m62.7MB\x1b[0m | Items: 3\n" +
	"Free space: 100.00GB\n"

func listText(title string, paths ...string) string {
	// Mole writes a comment header, then a blank line, before categories.
	return "# Mole Cleanup Preview - test\n#\n# header\n\n# " + title + "\n" + strings.Join(paths, "\n") + "\n\n"
}

func TestPreviewFreshAndConfirmationRules(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatalf("PrepareClean: %v", err)
	}
	if st.Phase != PhaseReady || st.Preview == nil || st.Preview.ID == "" {
		t.Fatalf("preview state = %+v", st)
	}
	p := st.Preview
	if p.TotalBytes == nil || p.TotalAtLeast || p.TotalText != "60MiB" && p.TotalText != "62.7MB" {
		// Mole's Potential space is 62.7MB (binary -> 65745715 bytes -> 62.7MB).
		if p.TotalBytes == nil || p.TotalText != "62.7MB" {
			t.Fatalf("total = %v atLeast=%v text=%q", p.TotalBytes, p.TotalAtLeast, p.TotalText)
		}
	}
	if p.Potential != "62.7MB" || p.ItemCount == nil || *p.ItemCount != 4 {
		ic := -1
		if p.ItemCount != nil {
			ic = *p.ItemCount
		}
		t.Fatalf("preview totals: potential=%q items=%d total=%q atLeast=%v", p.Potential, ic, p.TotalText, p.TotalAtLeast)
	}
	if len(p.Sections) != 2 || p.Sections[0].Name != "User essentials" || p.Sections[1].Name != "Browser caches" {
		t.Fatalf("sections = %+v", p.Sections)
	}
	if p.Sections[0].PathCount != 2 || !p.Sections[0].CanKeepSection {
		t.Fatalf("section 0 paths = %+v", p.Sections[0])
	}
	if len(p.Sections[0].Items) != 1 || p.Sections[0].Items[0].PathCount != 2 || !p.Sections[0].Items[0].CanKeep {
		t.Fatalf("item 0 = %+v", p.Sections[0].Items)
	}

	// Wrong, empty and older preview ids are refused; no real clean starts.
	for _, id := range []string{"", "p-madeup"} {
		if _, err := h.mgr.ConfirmClean(id); err == nil || !strings.Contains(err.Error(), "preview again") {
			t.Fatalf("ConfirmClean(%q) err = %v", id, err)
		}
	}
	if len(h.sb.RealCalls()) != 0 {
		t.Fatalf("real clean ran without a valid preview: %+v", h.sb.RealCalls())
	}

	// Newer preview invalidates the older id.
	firstID := p.ID
	h.now = h.now.Add(time.Minute)
	st2, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st2.Preview.ID == firstID {
		t.Fatal("each preview must get a new id")
	}
	if _, err := h.mgr.ConfirmClean(firstID); err == nil || !strings.Contains(err.Error(), "preview again") {
		t.Fatalf("older preview id accepted: %v", err)
	}
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("older preview started a real clean")
	}

	// Expired preview is refused.
	h.now = h.now.Add(6 * time.Minute)
	if _, err := h.mgr.ConfirmClean(st2.Preview.ID); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("stale preview err = %v", err)
	}
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("expired preview started a real clean")
	}

	// Dry-run calls were exactly `clean --dry-run`, with MOLE_DRY_RUN=1.
	calls := h.sb.DryRunCalls()
	if len(calls) != 2 {
		t.Fatalf("dry-run calls = %d, want 2: %+v", len(calls), h.sb.Calls())
	}
	for _, c := range calls {
		if c.Env["MOLE_DRY_RUN"] != "1" {
			t.Fatalf("dry-run env MOLE_DRY_RUN = %q", c.Env["MOLE_DRY_RUN"])
		}
	}
	h.assertOnlyAllowedMoCalls(t)
}

func TestPreviewAtLeastWhenSizesUnknown(t *testing.T) {
	h := newHarness(t)
	out := "\x1b[1;35m➤ User essentials\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mKnown cache \x1b[0;33m(1 item, 5.0MB dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mUnknown cache \x1b[0;33m(1 item, 0B dry)\x1b[0m\n" +
		strings.Repeat("=", 70) + "\n" +
		"Dry run complete - no changes made\n" +
		"Potential space: 5.0MB | Items: 2\n"
	h.setMo(t, testsandbox.MoConfig{DryRunOutput: out, CleanList: listText("Known cache", `C:\Known`)})
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Preview.TotalAtLeast || !strings.HasPrefix(st.Preview.TotalText, "At least ") {
		t.Fatalf("total = %q atLeast=%v", st.Preview.TotalText, st.Preview.TotalAtLeast)
	}
}

func TestConfirmRunsCleanOnlyOnceAndDoubleClickSafe(t *testing.T) {
	h := newHarness(t)
	pidFile := filepath.Join(h.sb.Root, "real.pid")
	h.setMo(t, testsandbox.MoConfig{HangRealMs: 900, PidFile: pidFile})
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id := st.Preview.ID
	if _, err := h.mgr.ConfirmClean(id); err != nil {
		t.Fatalf("ConfirmClean: %v", err)
	}
	// Second click while running is refused and starts nothing.
	if _, err := h.mgr.ConfirmClean(id); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("second ConfirmClean err = %v", err)
	}
	// Preparing again while running is refused.
	if _, err := h.mgr.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("PrepareClean while running err = %v", err)
	}
	done := h.waitRunDone(t)
	if done.Run.Status != "ok" {
		t.Fatalf("run = %+v", done.Run)
	}
	real := h.sb.RealCalls()
	if len(real) != 1 {
		t.Fatalf("real clean calls = %d, want 1: %+v", len(real), real)
	}
	if len(real[0].Args) != 1 || real[0].Args[0] != "clean" {
		t.Fatalf("real clean args = %q, want exactly [clean]", real[0].Args)
	}
	if real[0].Env["MOLE_DRY_RUN"] != "0" {
		t.Fatalf("real clean env MOLE_DRY_RUN = %q, want 0", real[0].Env["MOLE_DRY_RUN"])
	}
	h.assertOnlyAllowedMoCalls(t)
}

func TestDoublePrepareWhilePreparingIsRefused(t *testing.T) {
	h := newHarness(t)
	pidFile := filepath.Join(h.sb.Root, "dry.pid")
	h.setMo(t, testsandbox.MoConfig{HangDryRunMs: 600, PidFile: pidFile})
	done := make(chan error, 1)
	go func() {
		_, err := h.mgr.PrepareClean(context.Background())
		done <- err
	}()
	// Wait until the preview dry-run is really running.
	deadline := time.Now().Add(5 * time.Second)
	for len(h.sb.Calls()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := h.mgr.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "already being prepared") {
		t.Fatalf("second PrepareClean err = %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("first PrepareClean: %v", err)
	}
	if len(h.sb.DryRunCalls()) != 1 {
		t.Fatalf("dry-run calls = %d, want 1", len(h.sb.DryRunCalls()))
	}
}

func TestRealRunResultAndNoTimeout(t *testing.T) {
	h := newHarness(t)
	h.freeBefore, h.freeAfter = 100, 200
	h.setMo(t, testsandbox.MoConfig{HangRealMs: 900})
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.client.Timeout = 50 * time.Millisecond // must not affect the real run
	start := time.Now()
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatal(err)
	}
	done := h.waitRunDone(t)
	if elapsed := time.Since(start); elapsed < 800*time.Millisecond {
		t.Fatalf("real clean returned too fast (%s): something killed the hang", elapsed)
	}
	r := done.Run
	if r.Status != "ok" {
		t.Fatalf("run = %+v", r)
	}
	if r.FreedSource != "mole" || r.FreedBytes == nil || *r.FreedBytes != 7759462 {
		t.Fatalf("freed = %+v source=%s", r.FreedBytes, r.FreedSource)
	}
	if !strings.Contains(r.FreedText, "Removed:") || r.ItemsCleaned == nil || *r.ItemsCleaned != 3 {
		t.Fatalf("summary = %+v", r)
	}
	if len(r.Places) != 1 || r.Places[0] != "Temporary files (3 items, 7.4MB)" {
		t.Fatalf("places = %v", r.Places)
	}
	if r.ElapsedMs < 700 {
		t.Fatalf("elapsed = %dms", r.ElapsedMs)
	}
}

func TestFreeSpaceFallbackAndUnknownAndGarbage(t *testing.T) {
	// No Mole summary: Windows free space before/after, labelled clearly.
	h := newHarness(t)
	h.freeBefore, h.freeAfter = 1000, 2500
	h.setMo(t, testsandbox.MoConfig{
		RealRunOutput: strings.Repeat("=", 70) + "\nCleanup complete\nTool cache cleanup completed.\nFree space: 100.00GB\n",
	})
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatal(err)
	}
	done := h.waitRunDone(t)
	if done.Run.Status != "ok" || done.Run.FreedSource != "windows" || done.Run.FreedBytes == nil || *done.Run.FreedBytes != 1500 {
		t.Fatalf("windows fallback = %+v", done.Run)
	}
	if done.Run.FreedText != "Windows reports about 1.46KB more free space" {
		t.Fatalf("fallback label = %q", done.Run.FreedText)
	}
	if len(done.Run.Places) != 0 {
		t.Fatalf("places invented: %v", done.Run.Places)
	}

	// Garbage output and free space not measurable: Unknown, never invented.
	h2 := newHarness(t)
	h2.freeErr = true
	h2.setMo(t, testsandbox.MoConfig{Garbage: true})
	st2, err := h2.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h2.mgr.ConfirmClean(st2.Preview.ID); err != nil {
		t.Fatal(err)
	}
	d2 := h2.waitRunDone(t)
	if d2.Run.Status != "ok" || d2.Run.FreedBytes != nil || d2.Run.FreedText != "Unknown" || d2.Run.FreedSource != "" {
		t.Fatalf("garbage run = %+v", d2.Run)
	}
	if len(d2.Run.Places) != 0 {
		t.Fatalf("garbage places = %v", d2.Run.Places)
	}
}

func TestExitNonZeroIsFailedWithErrorLines(t *testing.T) {
	h := newHarness(t)
	h.setMo(t, testsandbox.MoConfig{
		RealExit:      1,
		RealRunOutput: "➤ User essentials\n  ✗ Cleanup error: simulated failure\n  ✗ Cleanup error: another\n",
	})
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatal(err)
	}
	done := h.waitRunDone(t)
	r := done.Run
	if r.Status != "failed" || r.ErrorLines != 2 || !strings.Contains(r.Error, "2 error lines") || !strings.Contains(r.Error, "did not finish") {
		t.Fatalf("failed run = %+v", r)
	}
	if r.ExitCode == nil || *r.ExitCode != 1 {
		t.Fatalf("exit code = %v", r.ExitCode)
	}
}

func TestMarkerWrittenDuringRunAndDoneAfter(t *testing.T) {
	h := newHarness(t)
	pidFile := filepath.Join(h.sb.Root, "pid")
	h.setMo(t, testsandbox.MoConfig{HangRealMs: 900, PidFile: pidFile})
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatal(err)
	}
	pid, err := h.sb.WaitForPID(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(h.dataDir, "clean-run.json")
	deadline := time.Now().Add(5 * time.Second)
	var mk markerFile
	for time.Now().Before(deadline) {
		data, rerr := h.sb.ReadFile(markerPath)
		if rerr == nil && json.Unmarshal(data, &mk) == nil && mk.PID == pid && mk.State == "running" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if mk.State != "running" || mk.PID != pid || mk.StartTime == "" {
		t.Fatalf("marker during run = %+v (want pid %d)", mk, pid)
	}
	h.waitRunDone(t)
	data, err := h.sb.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &mk); err != nil || mk.State != "done" || mk.PID != pid {
		t.Fatalf("marker after run = %+v (%s)", mk, data)
	}
}

func TestStaleRunningMarkerShowsInterruptedOnce(t *testing.T) {
	h := newHarness(t)
	if err := h.sb.MkdirAll(h.dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(h.dataDir, "clean-run.json")
	mk := markerFile{State: "running", StartTime: "2026-12-23T09:00:00Z", PID: 2147483646}
	data, _ := json.Marshal(mk)
	if err := h.sb.WriteFile(markerPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	m2 := New(h.mgr.cfg)
	inter := m2.Interrupted()
	if inter == nil || !strings.Contains(inter.Message, "interrupted") || inter.StartTime != mk.StartTime {
		t.Fatalf("interrupted = %+v", inter)
	}
	if st := m2.GetState(); st.Interrupted == nil {
		t.Fatalf("GetState interrupted = %+v", st)
	}
	if err := m2.AckInterrupted(); err != nil {
		t.Fatalf("AckInterrupted: %v", err)
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("marker should be cleared after acknowledge: %v", err)
	}
	if m2.Interrupted() != nil {
		t.Fatal("interrupted should clear after acknowledge")
	}
	m3 := New(h.mgr.cfg)
	if m3.Interrupted() != nil {
		t.Fatal("next launch must not show interrupted again")
	}
	// A marker PID that is alive but is a different program (a reused PID) is
	// stale: it must not hide the interruption notice.
	alivePID := os.Getpid()
	aliveData, _ := json.Marshal(markerFile{State: "running", StartTime: "2026-12-23T09:00:00Z", PID: alivePID})
	if err := h.sb.WriteFile(markerPath, aliveData, 0o644); err != nil {
		t.Fatal(err)
	}
	m4 := New(h.mgr.cfg)
	if m4.Interrupted() == nil || !strings.Contains(m4.Interrupted().Message, "interrupted") {
		t.Fatalf("reused pid should show Interrupted, got %+v", m4.Interrupted())
	}
	if _, err := m4.PrepareClean(context.Background()); err != nil {
		t.Fatalf("reused pid (different program) must not block a new preview: %v", err)
	}
	_ = os.Remove(markerPath)
}

func TestCloseBlockedNotice(t *testing.T) {
	h := newHarness(t)
	h.setMo(t, testsandbox.MoConfig{HangRealMs: 800})
	st, _ := h.mgr.PrepareClean(context.Background())
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatal(err)
	}
	msg := h.mgr.NoteCloseBlocked()
	if !strings.Contains(msg, "Clean is still running") {
		t.Fatalf("close message = %q", msg)
	}
	if got := h.mgr.GetState().Message; got != msg {
		t.Fatalf("state message = %q, want %q", got, msg)
	}
	h.waitRunDone(t)
}

func fixturePaths(h *harness) (p1, p2, p3 string) {
	base := filepath.Join(h.sb.Home, "AppData", "Local")
	return filepath.Join(base, "Temp", "a.tmp"),
		filepath.Join(base, "Temp", "b.tmp"),
		filepath.Join(base, "SampleBrowser", "Cache")
}

func TestKeepItemSectionListUndo(t *testing.T) {
	h := newHarness(t)
	p1, p2, p3 := fixturePaths(h)
	listAll := listText("Temporary files", p1, p2) + listText("Browser cache", p3)
	listKeptTemps := listText("Browser cache", p3)
	// User's own lines exist before Burrow writes.
	userContent := "\xEF\xBB\xBF# my list\r\nC:\\Users\\demo\\Documents\r\n"
	if err := h.sb.WriteFile(h.whitePath, []byte(userContent), 0o644); err != nil {
		t.Fatal(err)
	}
	outAfter := strings.Replace(defaultDryRunText, "  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(2 items, 7.4MB dry)\x1b[0m\n", "", 1)
	h.setMo(t, testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
		{DryRunOutput: outAfter, CleanList: listKeptTemps},
		// Next preview (after keep) lists only Browser cache.
		{DryRunOutput: outAfter, CleanList: listKeptTemps},
	}})
	ctx := context.Background()
	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := st.Preview.ID
	itemID := st.Preview.Sections[0].Items[0].ID

	// Wrong preview id: refused.
	if _, err := h.mgr.KeepItem(ctx, "p-nope", itemID); err == nil || !strings.Contains(err.Error(), "preview again") {
		t.Fatalf("keep with bad preview err = %v", err)
	}

	out, err := h.mgr.KeepItem(ctx, id, itemID)
	if err != nil {
		t.Fatalf("KeepItem: %v", err)
	}
	if len(out.Added) != 2 || out.Added[0] != p1 || out.Added[1] != p2 || out.Backup == "" {
		t.Fatalf("keep outcome = %+v", out)
	}
	if !strings.Contains(out.Message, "Kept") {
		t.Fatalf("message = %q", out.Message)
	}
	// File keeps the user's line and adds exactly the two full paths.
	data, err := h.sb.ReadFile(h.whitePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "\xEF\xBB\xBF") {
		t.Fatal("existing UTF-8 BOM was lost")
	}
	text := string(data[3:])
	if !strings.Contains(text, "C:\\Users\\demo\\Documents") || !strings.Contains(text, "\r\n"+p1+"\r\n") || !strings.Contains(text, "\r\n"+p2+"\r\n") {
		t.Fatalf("whitelist after keep = %q", text)
	}
	// Dry-run calls: original preview + verification.
	if len(h.sb.DryRunCalls()) != 2 || len(h.sb.RealCalls()) != 0 {
		t.Fatalf("calls = %+v", h.sb.Calls())
	}
	// kept.json records exact lines, time and backup name.
	keptData, err := h.sb.ReadFile(filepath.Join(h.dataDir, "kept.json"))
	if err != nil {
		t.Fatal(err)
	}
	var kf struct {
		Entries []whitelist.KeptEntry `json:"entries"`
	}
	if err := json.Unmarshal(keptData, &kf); err != nil || len(kf.Entries) != 2 {
		t.Fatalf("kept.json = %s (%v)", keptData, err)
	}
	if kf.Entries[0].Line != p1 || kf.Entries[0].Backup != out.Backup || kf.Entries[0].PreviewID != id {
		t.Fatalf("kept entry = %+v", kf.Entries[0])
	}
	// Preview is invalidated after a whitelist edit.
	if st := h.mgr.GetState(); st.Phase != PhaseIdle || st.Preview != nil {
		t.Fatalf("state after keep = %+v", st)
	}
	if _, err := h.mgr.ConfirmClean(id); err == nil || !strings.Contains(err.Error(), "preview again") {
		t.Fatalf("old preview still confirmable: %v", err)
	}
	// ListKept: two Burrow entries undoable, user's line read-only In the file.
	list, err := h.mgr.ListKept()
	if err != nil {
		t.Fatal(err)
	}
	var userRows, addedRows int
	for _, e := range list.Entries {
		if e.Line == "C:\\Users\\demo\\Documents" {
			userRows++
			if e.Source != "In the file" || e.CanUndo {
				t.Fatalf("user row = %+v", e)
			}
		}
		if e.Source == "Added by Burrow" {
			addedRows++
			if !e.CanUndo {
				t.Fatalf("added row not undoable: %+v", e)
			}
		}
	}
	if userRows != 1 || addedRows != 2 || !strings.Contains(list.Note, "built into Mole") {
		t.Fatalf("list = %+v", list)
	}

	// User edits the file after the add, then undo removes only our line.
	edited := string(data) + "C:\\Users\\demo\\Later Edit\r\n"
	if err := h.sb.WriteFile(h.whitePath, []byte(edited), 0o700-0o100); err != nil {
		t.Fatal(err)
	}
	entryID := kf.Entries[0].ID
	undo, err := h.mgr.UndoKeep(entryID)
	if err != nil {
		t.Fatalf("UndoKeep: %v", err)
	}
	if !strings.Contains(undo.Message, "Removed") {
		t.Fatalf("undo message = %q", undo.Message)
	}
	after, _ := h.sb.ReadFile(h.whitePath)
	if strings.Contains(string(after), p1) {
		t.Fatal("our line still present after undo")
	}
	if !strings.Contains(string(after), p2) || !strings.Contains(string(after), "C:\\Users\\demo\\Later Edit") || !strings.Contains(string(after), "C:\\Users\\demo\\Documents") {
		t.Fatalf("undo touched other lines: %q", after)
	}
	// Undoing the same entry again says it is gone from Burrow's list.
	if _, err := h.mgr.UndoKeep(entryID); err == nil || !strings.Contains(err.Error(), "no longer in Burrow") {
		t.Fatalf("second undo err = %v", err)
	}

	// Keep a whole section (Browser cache section has 1 path).
	h.setMo(t, testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: outAfter, CleanList: listKeptTemps},
		{DryRunOutput: strings.Join([]string{
			"\x1b[1;35m➤ Browser caches\x1b[0m\n",
			"  \x1b[0;33m○ \x1b[0mBrowser cache \x1b[0;33m(1 item, 55.3MB dry)\x1b[0m\n",
			strings.Repeat("=", 70) + "\n",
			"Dry run complete - no changes made\n",
			"Potential space: 55.3MB | Items: 1\n",
		}, ""), CleanList: listText("Other", filepath.Join(h.sb.Home, "keep"))},
	}})
	st2, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sec := st2.Preview.Sections[0]
	if !sec.CanKeepSection || sec.PathCount != 1 {
		t.Fatalf("section 0 = %+v", sec)
	}
	out2, err := h.mgr.KeepSection(ctx, st2.Preview.ID, sec.ID)
	if err != nil {
		t.Fatalf("KeepSection: %v", err)
	}
	if len(out2.Added) != 1 || out2.Added[0] != p3 {
		t.Fatalf("section keep = %+v", out2)
	}
	h.assertOnlyAllowedMoCalls(t)
}

func TestKeepStillListedRestoresBackup(t *testing.T) {
	h := newHarness(t)
	p1, p2, p3 := fixturePaths(h)
	listAll := listText("Temporary files", p1, p2) + listText("Browser cache", p3)
	orig := []byte("# keep me\nC:\\Users\\demo\\Mine\n")
	if err := h.sb.WriteFile(h.whitePath, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	// Verification dry-run still lists the kept paths.
	h.setMo(t, testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
	}})
	ctx := context.Background()
	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	itemID := st.Preview.Sections[0].Items[0].ID
	_, err = h.mgr.KeepItem(ctx, st.Preview.ID, itemID)
	if err == nil || !strings.Contains(err.Error(), "still lists") {
		t.Fatalf("keep err = %v, want still lists", err)
	}
	after, _ := h.sb.ReadFile(h.whitePath)
	if string(after) != string(orig) {
		t.Fatalf("file not restored: %q, want %q", after, orig)
	}
	list, _ := h.mgr.ListKept()
	if len(list.Entries) != 1 || list.Entries[0].Source != "In the file" {
		t.Fatalf("kept entries after restore = %+v", list.Entries)
	}
	if st := h.mgr.GetState(); st.Phase != PhaseReady {
		t.Fatalf("preview should stay valid after failed keep: %+v", st)
	}
	// Backup exists.
	bnames, err := os.ReadDir(filepath.Join(h.dataDir, "backups"))
	if err != nil || len(bnames) == 0 {
		t.Fatalf("backups = %v %v", bnames, err)
	}

	// New file created by Burrow is removed on restore.
	h2 := newHarness(t)
	p1, p2, p3 = fixturePaths(h2)
	listAll = listText("Temporary files", p1, p2) + listText("Browser cache", p3)
	h2.setMo(t, testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
	}})
	st2, err := h2.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h2.mgr.KeepItem(ctx, st2.Preview.ID, st2.Preview.Sections[0].Items[0].ID); err == nil {
		t.Fatal("keep should fail when still listed")
	}
	if _, err := os.Stat(h2.whitePath); !os.IsNotExist(err) {
		t.Fatalf("newly created whitelist should be removed on restore: %v", err)
	}
}

func TestKeepSectionLimitAndNoPathAndWildcard(t *testing.T) {
	h := newHarness(t)
	base := filepath.Join(h.sb.Home, "AppData", "Local", "Many")
	var paths []string
	for i := 0; i < 21; i++ {
		paths = append(paths, filepath.Join(base, "cache-"+string(rune('a'+i))))
	}
	out := "➤ User essentials\n" +
		"  ○ Many files (21 items, 5.0MB dry)\n" +
		"  ○ npm cache (1 item, 3.0MB dry)\n" +
		"➤ Browser caches\n" +
		"  ○ Wild cache (1 item, 1.0KB dry)\n" +
		strings.Repeat("=", 70) + "\n" +
		"Dry run complete - no changes made\n" +
		"Potential space: 8.0MB | Items: 23\n"
	list := listText("Many files", paths...) + listText("Wild cache", `C:\wild\*`)
	h.setMo(t, testsandbox.MoConfig{DryRunOutput: out, CleanList: list})
	ctx := context.Background()
	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := st.Preview
	if len(p.Sections) != 2 {
		t.Fatalf("sections = %+v", p.Sections)
	}
	if p.Sections[0].CanKeepSection || !strings.Contains(p.Sections[0].KeepReason, "more than 20") || p.Sections[0].PathCount != 21 {
		t.Fatalf("many section = %+v", p.Sections[0])
	}
	if _, err := h.mgr.KeepSection(ctx, p.ID, p.Sections[0].ID); err == nil || !strings.Contains(err.Error(), "more than 20") {
		t.Fatalf("section keep over limit err = %v", err)
	}
	var npm ItemView
	for _, it := range p.Sections[0].Items {
		if it.Name == "npm cache" {
			npm = it
		}
	}
	if npm.ID == "" || npm.CanKeep || npm.KeepReason != "Can't be kept here" || npm.PathCount != 0 {
		t.Fatalf("npm item = %+v", npm)
	}
	if _, err := h.mgr.KeepItem(ctx, p.ID, npm.ID); err == nil || err.Error() != "Can't be kept here" {
		t.Fatalf("keep npm err = %v", err)
	}
	wild := p.Sections[1].Items[0]
	if _, err := h.mgr.KeepItem(ctx, p.ID, wild.ID); err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("keep wildcard err = %v", err)
	}
	if _, err := os.Stat(h.whitePath); !os.IsNotExist(err) {
		t.Fatalf("rejected keeps must not create the whitelist: %v", err)
	}
	if len(h.sb.DryRunCalls()) != 1 {
		t.Fatalf("rejected keeps must not run extra dry-runs: %d", len(h.sb.DryRunCalls()))
	}
}

func TestUndoWhenLineGoneAndKeepDuringRunRefused(t *testing.T) {
	h := newHarness(t)
	p1, p2, p3 := fixturePaths(h)
	listAll := listText("Temporary files", p1, p2) + listText("Browser cache", p3)
	outAfter := strings.Replace(defaultDryRunText, "  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(2 items, 7.4MB dry)\x1b[0m\n", "", 1)
	h.setMo(t, testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
		{DryRunOutput: outAfter, CleanList: listText("Browser cache", p3)},
	}, HangRealMs: 800})
	ctx := context.Background()
	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.KeepItem(ctx, st.Preview.ID, st.Preview.Sections[0].Items[0].ID); err != nil {
		t.Fatal(err)
	}
	klist, _ := h.mgr.ListKept()
	var entryID string
	for _, e := range klist.Entries {
		if e.Source == "Added by Burrow" {
			entryID = e.ID
		}
	}
	if entryID == "" {
		t.Fatalf("no kept entry: %+v", klist.Entries)
	}
	// User removes our line by hand: undo says so and does not rewrite.
	if err := h.sb.WriteFile(h.whitePath, []byte("# now empty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := h.mgr.UndoKeep(entryID)
	if err != nil {
		t.Fatalf("UndoKeep gone: %v", err)
	}
	if !strings.Contains(out.Message, "no longer in Mole's protected list file") {
		t.Fatalf("gone message = %q", out.Message)
	}
	data, _ := h.sb.ReadFile(h.whitePath)
	if string(data) != "# now empty\n" {
		t.Fatalf("file changed by undo of gone line: %q", data)
	}

	// While a real clean runs, Keep is refused.
	st2, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	previewID := st2.Preview.ID
	itemID := st2.Preview.Sections[0].Items[0].ID
	if _, err := h.mgr.ConfirmClean(previewID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.KeepItem(ctx, previewID, itemID); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("keep during run err = %v", err)
	}
	if _, err := h.mgr.UndoKeep(entryID); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("undo during run err = %v", err)
	}
	h.waitRunDone(t)
}

func TestConfirmRefusesWhilePreviewBeingPrepared(t *testing.T) {
	h := newHarness(t)
	pidFile := filepath.Join(h.sb.Root, "dry2.pid")
	h.setMo(t, testsandbox.MoConfig{HangDryRunMs: 600, PidFile: pidFile})
	done := make(chan struct{})
	go func() {
		_, _ = h.mgr.PrepareClean(context.Background())
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for len(h.sb.Calls()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := h.mgr.ConfirmClean("anything"); err == nil || !strings.Contains(err.Error(), "still being prepared") {
		t.Fatalf("confirm while preparing err = %v", err)
	}
	<-done
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("real clean started while preparing")
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[int64]string{
		0:                  "0B",
		999:                "999B",
		1024:               "1KB",
		1500:               "1.46KB",
		7759462:            "7.4MB",
		1024 * 1024:        "1MB",
		1024 * 1024 * 1024: "1GB",
	}
	for in, want := range cases {
		if got := formatBytes(in); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestConfirmRefusesWhenWhitelistChangedOutside(t *testing.T) {
	h := newHarness(t)
	open := []string{"os", "os/exec"}
	_ = open
	// Case 1: content changed after the preview.
	if err := h.sb.WriteFile(h.whitePath, []byte("# mine\nC:\\keep\\a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.sb.WriteFile(h.whitePath, []byte("# mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err == nil || !strings.Contains(err.Error(), "protected list changed") {
		t.Fatalf("external edit confirm err = %v", err)
	}
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("real clean ran with a changed protected list")
	}
	if gs := h.mgr.GetState(); gs.Phase != PhaseIdle || gs.Preview != nil {
		t.Fatalf("preview should be invalidated: %+v", gs)
	}
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err == nil || !strings.Contains(err.Error(), "preview again") {
		t.Fatalf("second confirm after external edit err = %v", err)
	}
	// A fresh preview then sees the new content and can be confirmed.
	st2, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.mgr.ConfirmClean(st2.Preview.ID); err != nil {
		t.Fatalf("fresh preview confirm: %v", err)
	}
	h.waitRunDone(t)

	// Case 2: whitelist absent at preview, created before confirm.
	h2 := newHarness(t)
	st3, err := h2.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := h2.sb.WriteFile(h2.whitePath, []byte("C:\\keep\\new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h2.mgr.ConfirmClean(st3.Preview.ID); err == nil || !strings.Contains(err.Error(), "protected list changed") {
		t.Fatalf("created whitelist confirm err = %v", err)
	}
	if len(h2.sb.RealCalls()) != 0 {
		t.Fatal("real clean ran after whitelist was created")
	}

	// Case 3: whitelist existed at preview, removed before confirm.
	h3 := newHarness(t)
	if err := h3.sb.WriteFile(h3.whitePath, []byte("C:\\keep\\a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st4, err := h3.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := h3.sb.Remove(h3.whitePath); err != nil {
		t.Fatal(err)
	}
	if _, err := h3.mgr.ConfirmClean(st4.Preview.ID); err == nil || !strings.Contains(err.Error(), "protected list changed") {
		t.Fatalf("removed whitelist confirm err = %v", err)
	}
}

func writeMarkerFile(t *testing.T, h *harness, mk markerFile) string {
	t.Helper()
	if err := h.sb.MkdirAll(h.dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(h.dataDir, "clean-run.json")
	data, err := json.Marshal(mk)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.sb.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEarlierLiveMoBlocksNewClean(t *testing.T) {
	h := newHarness(t)
	pidFile := filepath.Join(h.sb.Root, "earlier.pid")
	h.setMo(t, testsandbox.MoConfig{HangRealMs: 30000, PidFile: pidFile})
	cmd := exec.Command(h.sb.MoPath, "clean")
	cmd.Env = append(os.Environ(), h.sb.MoEnv()...)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start earlier fake mo: %v", err)
	}
	pid, err := h.sb.WaitForPID(pidFile)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		testsandbox.KillPID(pid)
		_ = cmd.Wait()
	})
	info, err := DefaultProcessInfo(pid)
	if err != nil {
		t.Fatalf("ProcessInfo: %v", err)
	}
	markerPath := writeMarkerFile(t, h, markerFile{
		State: "running", StartTime: "2026-12-23T09:00:00Z", PID: pid,
		ImagePath: info.ImagePath, ProcessStart: info.StartTime.UTC().Format(time.RFC3339Nano),
	})
	beforeCalls := len(h.sb.Calls())
	m2 := New(h.mgr.cfg)
	if m2.Interrupted() != nil {
		t.Fatalf("live earlier mo must block, not show interrupted: %+v", m2.Interrupted())
	}
	if st := m2.GetState(); !strings.Contains(st.Message, "A clean may still be running") {
		t.Fatalf("state message = %q", st.Message)
	}
	if _, err := m2.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("PrepareClean with live earlier mo err = %v", err)
	}
	if _, err := m2.ConfirmClean("p-any"); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("ConfirmClean with live earlier mo err = %v", err)
	}
	if len(h.sb.Calls()) != beforeCalls {
		t.Fatalf("no mo command may run while an earlier clean is alive: %+v", h.sb.Calls()[beforeCalls:])
	}
	// Once the earlier process ends, the marker becomes an interruption notice
	// and a fresh preview is allowed again.
	testsandbox.KillPID(pid)
	deadline := time.Now().Add(5 * time.Second)
	for mole.ProcessAlive(pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := m2.PrepareClean(context.Background()); err != nil {
		t.Fatalf("PrepareClean after earlier mo ended: %v", err)
	}
	if m2.Interrupted() == nil {
		t.Fatal("ended earlier mo should now show Interrupted")
	}
	_ = markerPath
}

func TestReusedPidDifferentProgramOrStartIsStale(t *testing.T) {
	h := newHarness(t)
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Skipf("ping unavailable: %v", err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	info, err := DefaultProcessInfo(pid)
	if err != nil {
		t.Skipf("ProcessInfo on ping: %v", err)
	}
	markerPath := writeMarkerFile(t, h, markerFile{
		State: "running", StartTime: "2026-12-23T09:00:00Z", PID: pid,
		ImagePath:    h.sb.MoPath, // not ping.exe: a different program
		ProcessStart: info.StartTime.UTC().Format(time.RFC3339Nano),
	})
	m := New(h.mgr.cfg)
	if m.Interrupted() == nil || !strings.Contains(m.Interrupted().Message, "interrupted") {
		t.Fatalf("different program with live pid should be stale interrupted: %+v", m.Interrupted())
	}
	if _, err := m.PrepareClean(context.Background()); err != nil {
		t.Fatalf("stale different-program marker must not block: %v", err)
	}
	// Same image path but different start time: still stale.
	markerPath = writeMarkerFile(t, h, markerFile{
		State: "running", StartTime: "2026-12-23T09:00:00Z", PID: pid,
		ImagePath: info.ImagePath, ProcessStart: "2000-01-01T00:00:00Z",
	})
	m2 := New(h.mgr.cfg)
	if m2.Interrupted() == nil {
		t.Fatal("start-time mismatch should be stale interrupted")
	}
	if _, err := m2.PrepareClean(context.Background()); err != nil {
		t.Fatalf("start-time mismatch must not block: %v", err)
	}
	_ = markerPath
}

func TestClientLiveCleanProcessBlocksNewManager(t *testing.T) {
	h := newHarness(t)
	pidFile := filepath.Join(h.sb.Root, "pid")
	release := filepath.Join(h.sb.Root, "release")
	h.setMo(t, testsandbox.MoConfig{WaitReleaseFile: release, PidFile: pidFile})
	done := make(chan mole.CleanRealResult, 1)
	go func() { done <- h.client.CleanReal(nil, nil) }()
	if _, err := h.sb.WaitForPID(pidFile); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o644) })
	m2 := New(h.mgr.cfg)
	// The earlier clean process was started by this app's client, not by a marker.
	if _, err := m2.PrepareClean(context.Background()); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("PrepareClean with live client clean err = %v", err)
	}
	if _, err := m2.ConfirmClean("p-any"); err == nil || !strings.Contains(err.Error(), "A clean may still be running") {
		t.Fatalf("ConfirmClean with live client clean err = %v", err)
	}
	if err := os.WriteFile(release, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("fake mo did not finish after release")
	}
	if _, err := m2.PrepareClean(context.Background()); err != nil {
		t.Fatalf("PrepareClean after client clean ended: %v", err)
	}
}

func TestCorruptOrUnreadableMarkerShowsUnknownInterrupted(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"not json", []byte("{not json")},
		{"empty", []byte{}},
		{"nul", []byte{0, 0, 0}},
		{"uppercase state", []byte(`{"state":"RUNNING","startTime":"x","pid":0}`)},
		{"unknown state", []byte(`{"state":"weird","startTime":"x","pid":0}`)},
		{"json null", []byte(`null`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			if err := h.sb.MkdirAll(h.dataDir, 0o755); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(h.dataDir, "clean-run.json")
			if err := h.sb.WriteFile(p, tc.data, 0o644); err != nil {
				t.Fatal(err)
			}
			m := New(h.mgr.cfg)
			inter := m.Interrupted()
			if inter == nil || !strings.Contains(inter.Message, "Interrupted or unknown") {
				t.Fatalf("corrupt marker notice = %+v", inter)
			}
			if st := m.GetState(); st.Interrupted == nil {
				t.Fatal("GetState must include Interrupted or unknown notice")
			}
			if err := m.AckInterrupted(); err != nil {
				t.Fatalf("AckInterrupted: %v", err)
			}
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("corrupt marker should be cleared after ack: %v", err)
			}
			m2 := New(h.mgr.cfg)
			if m2.Interrupted() != nil {
				t.Fatal("notice should show once until acknowledged")
			}
		})
	}
}

func TestConfirmBlockedWhileMoBusy(t *testing.T) {
	h := newHarness(t)
	st, err := h.mgr.PrepareClean(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h.busy = true
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err == nil || !strings.Contains(err.Error(), "being updated") {
		t.Fatalf("ConfirmClean while update busy err = %v", err)
	}
	if len(h.sb.RealCalls()) != 0 {
		t.Fatal("real clean started while a Mole update was running")
	}
	if gs := h.mgr.GetState(); gs.Phase != PhaseReady || gs.Preview == nil {
		t.Fatalf("preview should stay valid when blocked by busy: %+v", gs)
	}
	h.busy = false
	if _, err := h.mgr.ConfirmClean(st.Preview.ID); err != nil {
		t.Fatalf("ConfirmClean after busy cleared: %v", err)
	}
	h.waitRunDone(t)
}

func TestKeepDuplicatesAlreadyPresentNoUndo(t *testing.T) {
	h := newHarness(t)
	p1, p2, p3 := fixturePaths(h)
	orig := []byte("\xEF\xBB\xBF# mine\r\n" + p1 + "\r\n" + p2 + "\r\n")
	if err := h.sb.WriteFile(h.whitePath, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	listAll := listText("Temporary files", p1, p2) + listText("Browser cache", p3)
	outAfter := strings.Replace(defaultDryRunText, "  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(2 items, 7.4MB dry)\x1b[0m\n", "", 1)
	h.setMo(t, testsandbox.MoConfig{DryRunSteps: []testsandbox.DryRunStep{
		{DryRunOutput: defaultDryRunText, CleanList: listAll},
		{DryRunOutput: outAfter, CleanList: listText("Browser cache", p3)},
	}})
	ctx := context.Background()
	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	itemID := st.Preview.Sections[0].Items[0].ID
	out, err := h.mgr.KeepItem(ctx, st.Preview.ID, itemID)
	if err != nil {
		t.Fatalf("KeepItem duplicate: %v", err)
	}
	if len(out.Added) != 0 || len(out.AlreadyInList) != 2 {
		t.Fatalf("duplicate keep outcome = %+v", out)
	}
	data, _ := h.sb.ReadFile(h.whitePath)
	if string(data) != string(orig) {
		t.Fatalf("duplicate keep changed the file: %q", data)
	}
	if _, err := os.Stat(filepath.Join(h.dataDir, "kept.json")); !os.IsNotExist(err) {
		t.Fatalf("duplicate keep must not record an undoable entry: %v", err)
	}
	list, err := h.mgr.ListKept()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Entries) != 2 {
		t.Fatalf("kept list = %+v", list.Entries)
	}
	for _, e := range list.Entries {
		if e.Source != "In the file" || e.CanUndo {
			t.Fatalf("user duplicate must be read-only In the file: %+v", e)
		}
		if _, err := h.mgr.UndoKeep(e.ID); err == nil || !strings.Contains(err.Error(), "no longer in Burrow") {
			t.Fatalf("UndoKeep on user line err = %v", err)
		}
	}
	if data2, _ := h.sb.ReadFile(h.whitePath); string(data2) != string(orig) {
		t.Fatalf("undo attempt on user line changed the file: %q", data2)
	}
}

func TestKeepRefusesJunctionAndBroadPaths(t *testing.T) {
	h := newHarness(t)
	target := filepath.Join(h.sb.Root, "real-target")
	link := filepath.Join(h.sb.Home, "AppData", "Local", "LinkedCache")
	if err := h.sb.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.sb.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
	linkedPath := filepath.Join(link, "cache")
	out := "➤ Applications\n" +
		"  ○ Linked cache (1 item, 1.0KB dry)\n" +
		"  ○ Windows (1 item, 1.0KB dry)\n" +
		strings.Repeat("=", 70) + "\n" +
		"Dry run complete - no changes made\n" +
		"Potential space: 2.0KB | Items: 2\n"
	list := listText("Linked cache", linkedPath) + listText("Windows", `C:\Windows`)
	h.setMo(t, testsandbox.MoConfig{DryRunOutput: out, CleanList: list})
	ctx := context.Background()
	st, err := h.mgr.PrepareClean(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var linkedID, winID string
	for _, it := range st.Preview.Sections[0].Items {
		switch it.Name {
		case "Linked cache":
			linkedID = it.ID
		case "Windows":
			winID = it.ID
		}
	}
	if _, err := h.mgr.KeepItem(ctx, st.Preview.ID, linkedID); err == nil || !strings.Contains(err.Error(), "link or junction") {
		t.Fatalf("junction keep err = %v", err)
	}
	if _, err := h.mgr.KeepItem(ctx, st.Preview.ID, winID); err == nil || !strings.Contains(err.Error(), "too broad") {
		t.Fatalf("broad path keep err = %v", err)
	}
	if _, err := os.Stat(h.whitePath); !os.IsNotExist(err) {
		t.Fatalf("refused keeps must not create the whitelist: %v", err)
	}
}
