package mole

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestFindMo(t *testing.T) {
	origLook, origGetenv, origHome := lookPath, getenv, userHomeDir
	t.Cleanup(func() { lookPath, getenv, userHomeDir = origLook, origGetenv, origHome })

	tmp := t.TempDir()
	writeFile := func(rel string) string {
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1. PATH wins.
	onPath := writeFile(filepath.Join("bin", "mo.exe"))
	lookPath = func(string) (string, error) { return onPath, nil }
	got, err := FindMo()
	if err != nil || got != onPath {
		t.Fatalf("PATH lookup: got %q, %v", got, err)
	}

	// 2. Scoop shims when PATH has nothing.
	scoopMo := writeFile(filepath.Join("home", "scoop", "shims", "mo.exe"))
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	userHomeDir = func() (string, error) { return filepath.Join(tmp, "home"), nil }
	getenv = func(k string) string { return "" }
	got, err = FindMo()
	if err != nil || got != scoopMo {
		t.Fatalf("scoop lookup: got %q, %v", got, err)
	}

	// 3. Local app data fallback.
	localMo := writeFile(filepath.Join("local", "Programs", "mole-cli", "mo.exe"))
	userHomeDir = func() (string, error) { return filepath.Join(tmp, "nowhere"), nil }
	getenv = func(k string) string {
		if k == "LOCALAPPDATA" {
			return filepath.Join(tmp, "local")
		}
		return ""
	}
	got, err = FindMo()
	if err != nil || got != localMo {
		t.Fatalf("localappdata lookup: got %q, %v", got, err)
	}

	// 4. Not installed anywhere.
	getenv = func(string) string { return filepath.Join(tmp, "empty") }
	_, err = FindMo()
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("missing mo: got %v, want ErrNotInstalled", err)
	}
}

func TestVersion(t *testing.T) {
	c := fakeClient(t, "version")
	info, err := c.Version(context.Background())
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if info.Version.String() != "1.48.0" {
		t.Fatalf("version = %q, want 1.48.0", info.Version.String())
	}
	if !strings.Contains(info.Raw, "Mole version") {
		t.Fatalf("raw text missing header: %q", info.Raw)
	}

	weird, err := fakeClient(t, "version-weird").Version(context.Background())
	if err != nil {
		t.Fatalf("unexpected text should not error: %v", err)
	}
	if weird.Version.OK || weird.Version.String() != Unknown {
		t.Fatalf("unexpected text version = %+v, want Unknown", weird.Version)
	}

	if _, err := fakeClient(t, "fail").Version(context.Background()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failure stderr not reported: %v", err)
	}
}

func TestStatusStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := fakeClient(t, "status")
	var got []Status
	var gotErr error
	for ev := range c.Status(ctx, 0) {
		if ev.Err != nil {
			gotErr = ev.Err
			continue
		}
		got = append(got, ev.Status)
	}
	if gotErr != nil {
		t.Fatalf("stream error: %v", gotErr)
	}
	if len(got) != 2 {
		t.Fatalf("samples = %d, want 2", len(got))
	}
	first := got[0]
	if first.HealthScore.String() != "92" || first.HealthScoreMsg.String() != "Good" {
		t.Fatalf("health = %v %v", first.HealthScore, first.HealthScoreMsg)
	}
	if first.CPU.CoreCount.String() != "8" {
		t.Fatalf("core_count = %v, want 8", first.CPU.CoreCount)
	}
	if first.TopProcesses.OK {
		t.Fatal("null top_processes must be Unknown, not an empty list")
	}
	if !first.Disks.OK || len(first.Disks.Value) != 1 {
		t.Fatalf("disks = %+v", first.Disks)
	}
	if first.Disks.Value[0].Mount.String() != `C:\` {
		t.Fatalf("disk mount = %v", first.Disks.Value[0].Mount)
	}
	second := got[1]
	if !second.TopProcesses.OK || len(second.TopProcesses.Value) == 0 {
		t.Fatalf("second sample top_processes = %+v", second.TopProcesses)
	}
	if second.TopProcesses.Value[0].Name.String() != "示例进程" {
		t.Fatalf("process name = %v, want 示例进程", second.TopProcesses.Value[0].Name)
	}
	if second.Memory.Used.String() == "" || second.Memory.UsedPercent.String() == "0" {
		t.Fatalf("memory = %+v", second.Memory)
	}
	if !second.Network.OK || len(second.Network.Value) == 0 {
		t.Fatalf("network = %+v", second.Network)
	}
}

func TestStatusNullFields(t *testing.T) {
	c := fakeClient(t, "status-null")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var st Status
	var ok bool
	for ev := range c.Status(ctx, 0) {
		if ev.Err != nil {
			t.Fatalf("null fields must not fail: %v", ev.Err)
		}
		st, ok = ev.Status, true
	}
	if !ok {
		t.Fatal("no sample received")
	}
	if st.CPU.CoreCount.OK || st.CPU.CoreCount.String() != Unknown {
		t.Fatalf("core_count = %+v, want Unknown", st.CPU.CoreCount)
	}
	if st.Memory.Used.String() != Unknown || st.Memory.UsedPercent.String() != Unknown {
		t.Fatalf("memory = %+v", st.Memory)
	}
	if st.TopProcesses.OK || st.TopProcesses.String() != "Unknown" {
		t.Fatalf("top_processes = %+v, want Unknown", st.TopProcesses)
	}
	if st.Disks.Value[0].Used.String() != Unknown || st.Disks.Value[0].Used.Value != 0 {
		t.Fatalf("disk used = %+v", st.Disks.Value[0].Used)
	}
	if st.Network.Value[0].RxRateMBS.String() != Unknown {
		t.Fatalf("rx rate = %+v", st.Network.Value[0].RxRateMBS)
	}
	if st.HealthScore.String() != "75" {
		t.Fatalf("health score should survive = %+v", st.HealthScore)
	}
	if st.HealthScoreMsg.OK || st.HealthScoreMsg.String() != Unknown {
		t.Fatalf("null health_score_msg = %+v, want Unknown", st.HealthScoreMsg)
	}
	if st.Network.Value[0].Name.String() != " réseau local " {
		t.Fatalf("network name = %q", st.Network.Value[0].Name.String())
	}
}

func TestStatusParseErrors(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{"broken json", `{"health_score": 90, "cpu": {`, "invalid JSON"},
		{"not object", `[1,2,3]`, "expected a JSON object"},
		{"missing health", `{"cpu": {}, "memory": {}}`, "health_score"},
		{"null health", `{"health_score": null, "cpu": {}, "memory": {}}`, "health_score"},
		{"null cpu", `{"health_score": 90, "cpu": null, "memory": {}}`, "cpu"},
		{"wrong type", `{"health_score": "high", "cpu": {}, "memory": {}}`, "unexpected value"},
		{"disk without mount", `{"health_score": 90, "cpu": {}, "memory": {}, "disks": [{"used": 1}]}`, "disks[0].mount"},
		{"empty line", ``, "empty line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseStatusLine([]byte(tc.line))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestStatusBrokenJSONInStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var samples, errs int
	var lastErr error
	for ev := range fakeClient(t, "status-broken").Status(ctx, 0) {
		if ev.Err != nil {
			errs++
			lastErr = ev.Err
			continue
		}
		samples++
	}
	if samples != 1 {
		t.Fatalf("samples = %d, want 1 good line", samples)
	}
	if errs != 1 || !strings.Contains(lastErr.Error(), "invalid JSON") {
		t.Fatalf("errs = %d, last = %v", errs, lastErr)
	}
}

func TestStatusCancelStopsProcess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("process liveness check uses tasklist")
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	c := fakeClient(t, "stream", "MOLE_FAKE_PID="+pidFile)
	ctx, cancel := context.WithCancel(context.Background())
	ch := c.Status(ctx, 0)
	ev, ok := <-ch
	if !ok || ev.Err != nil {
		t.Fatalf("first event = %+v, ok=%v", ev, ok)
	}
	pid := waitForPID(t, pidFile)
	if !processAlive(pid) {
		t.Fatalf("fake mo pid %d should be running", pid)
	}
	cancel()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case _, open := <-ch:
			if !open {
				goto closed
			}
		case <-deadline:
			t.Fatal("status stream did not close after cancel")
		}
	}
closed:
	stop := time.Now().Add(3 * time.Second)
	for processAlive(pid) && time.Now().Before(stop) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("mo process %d still running after cancel", pid)
	}
}

func TestStatusIdleTimeout(t *testing.T) {
	c := fakeClient(t, "stream")
	c.StatusIdleTimeout = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var gotErr error
	start := time.Now()
	for ev := range c.Status(ctx, 0) {
		if ev.Err != nil {
			gotErr = ev.Err
		}
	}
	if !errors.Is(gotErr, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", gotErr)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("timeout took too long: %s", elapsed)
	}
}

func TestStatusMoMissing(t *testing.T) {
	c := &Client{MoPath: filepath.Join(t.TempDir(), "missing.exe")}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var gotErr error
	for ev := range c.Status(ctx, 0) {
		if ev.Err != nil {
			gotErr = ev.Err
		}
	}
	if !errors.Is(gotErr, ErrNotInstalled) {
		t.Fatalf("err = %v, want ErrNotInstalled", gotErr)
	}
}

func TestAnalyze(t *testing.T) {
	res, err := fakeClient(t, "analyze").Analyze(context.Background(), `C:\`)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	if res.ScanStatus.String() != ScanPartial {
		t.Fatalf("scan_status = %v", res.ScanStatus)
	}
	if res.Path.String() != `C:\Data` {
		t.Fatalf("path = %v", res.Path)
	}
	if !res.Entries.OK || len(res.Entries.Value) != 4 {
		t.Fatalf("entries = %+v", res.Entries)
	}
	if !res.LargeFiles.OK || len(res.LargeFiles.Value) != 2 {
		t.Fatalf("large_files = %d", len(res.LargeFiles.Value))
	}
	if res.TotalSize.String() != "3146978" {
		t.Fatalf("total_size = %v", res.TotalSize)
	}
	if res.Entries.Value[0].Name.String() != "文档" || !res.Entries.Value[0].IsDir.OK {
		t.Fatalf("entry 0 = %+v", res.Entries.Value[0])
	}
	if res.LargeFiles.Value[1].Name.String() != "動画.mp4" {
		t.Fatalf("large file 1 = %+v", res.LargeFiles.Value[1])
	}

	nullRes, err := fakeClient(t, "analyze-null").Analyze(context.Background(), `C:\`)
	if err != nil {
		t.Fatalf("null fixture: %v", err)
	}
	if nullRes.TotalSize.OK || nullRes.TotalSize.String() != Unknown {
		t.Fatalf("total_size = %+v, want Unknown", nullRes.TotalSize)
	}
	e0 := nullRes.Entries.Value[0]
	if e0.Size.String() != Unknown || e0.IsDir.String() != Unknown {
		t.Fatalf("entry 0 = %+v", e0)
	}
	if b0 := nullRes.LargeFiles.Value[0]; b0.Size.String() != Unknown {
		t.Fatalf("large file 0 = %+v", b0)
	}
}

func TestAnalyzeErrors(t *testing.T) {
	_, err := ParseAnalyze([]byte(`{"scan_status": "partial", "entries": [`))
	if err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("broken JSON: %v", err)
	}
	_, err = ParseAnalyze([]byte(`{"scan_status": null}`))
	if err == nil || !strings.Contains(err.Error(), "scan_status") {
		t.Fatalf("null scan_status: %v", err)
	}
	_, err = ParseAnalyze([]byte(`{"scan_status": "partial", "entries": [null]}`))
	if err == nil || !strings.Contains(err.Error(), "entries[0] is null") {
		t.Fatalf("null entry: %v", err)
	}
	_, err = ParseAnalyze([]byte(`{"scan_status": "partial", "entries": {"a": 1}}`))
	if err == nil || !strings.Contains(err.Error(), "not an array") {
		t.Fatalf("wrong entries type: %v", err)
	}
	_, err = ParseAnalyze([]byte(`[]`))
	if err == nil || !strings.Contains(err.Error(), "expected a JSON object") {
		t.Fatalf("array root: %v", err)
	}
	_, err = ParseAnalyze([]byte(`{"scan_status": "partial", "entries": [{"size": "big"}]}`))
	if err == nil || !strings.Contains(err.Error(), "entries[0]") {
		t.Fatalf("bad size type: %v", err)
	}
	if _, err := ParseAnalyze([]byte(`{"scan_status": "weird"}`)); err != nil {
		t.Fatalf("unknown scan_status should map to Unknown: %v", err)
	} else {
		res, _ := ParseAnalyze([]byte(`{"scan_status": "weird"}`))
		if res.ScanStatus.String() != Unknown {
			t.Fatalf("scan_status = %q, want Unknown", res.ScanStatus.String())
		}
	}
	if _, err := fakeClient(t, "analyze").Analyze(context.Background(), "  "); err == nil {
		t.Fatal("empty path should error")
	}
}

func TestAnalyzePassesPathAsSeparateArgument(t *testing.T) {
	// The fake mo checks its argument list exactly: ["analyze", "--json", path].
	path := `D:\My Data Folder\Sub Folder`
	if _, err := fakeClient(t, "analyze-space").Analyze(context.Background(), path); err != nil {
		t.Fatalf("Analyze with spaces: %v", err)
	}
}

func TestUninstallList(t *testing.T) {
	if DefaultListTimeout != 3*time.Minute {
		t.Fatalf("DefaultListTimeout = %s, want 3m", DefaultListTimeout)
	}
	list, err := fakeClient(t, "uninstall").UninstallList(context.Background())
	if err != nil {
		t.Fatalf("UninstallList: %v", err)
	}
	if len(list) != 5 {
		t.Fatalf("entries = %d, want 5", len(list))
	}
	if list[0].Name.String() != "示例应用 一" {
		t.Fatalf("escaped name = %q, want 示例应用 一", list[0].Name.String())
	}
	var nullVersion, nullPublisher, nullSizeBytes int
	for _, e := range list {
		if !e.Name.OK || e.Name.Value == "" {
			t.Fatalf("entry with empty name: %+v", e)
		}
		if !e.Version.OK {
			nullVersion++
		}
		if !e.Publisher.OK {
			nullPublisher++
		}
		if !e.SizeBytes.OK {
			nullSizeBytes++
		}
	}
	if nullVersion != 2 || nullPublisher != 2 || nullSizeBytes != 1 {
		t.Fatalf("null counts version=%d publisher=%d size_bytes=%d, want 2/2/1",
			nullVersion, nullPublisher, nullSizeBytes)
	}

	nulls, err := fakeClient(t, "uninstall-null").UninstallList(context.Background())
	if err != nil {
		t.Fatalf("null fixture: %v", err)
	}
	e := nulls[0]
	if e.Version.String() != Unknown || e.Publisher.String() != Unknown || e.SizeBytes.String() != Unknown || e.Size.String() != Unknown || e.Path.String() != Unknown {
		t.Fatalf("null entry = %+v", e)
	}
}

func TestUninstallErrors(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"broken json", `[{"name": "a"`, "invalid JSON"},
		{"not array", `{"name": "a"}`, "expected a JSON array"},
		{"null entry", `[null]`, "entry[0] is null"},
		{"missing name", `[{"id": "x", "source": "Registry"}]`, "name"},
		{"missing id", `[{"name": "a", "source": "Registry"}]`, "id"},
		{"missing source", `[{"name": "a", "id": "x"}]`, "source"},
		{"bad size type", `[{"name": "a", "id": "x", "source": "Registry", "size_bytes": "lots"}]`, "unexpected value"},
		{"empty", `   `, "empty output"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseUninstallList([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestHistory(t *testing.T) {
	h, err := fakeClient(t, "history").History(context.Background())
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if !h.Sessions.OK || len(h.Sessions.Value) != 1 {
		t.Fatalf("sessions = %+v", h.Sessions)
	}
	if !h.Operations.OK || len(h.Operations.Value) != 3 {
		t.Fatalf("operations = %+v", h.Operations)
	}
	if h.Limit.String() != "200" {
		t.Fatalf("limit = %v", h.Limit)
	}
	if h.LogsPath.String() == Unknown || !strings.Contains(h.LogsPath.Value, "operations.log") {
		t.Fatalf("logs path = %v", h.LogsPath)
	}
	s := h.Sessions.Value[0]
	if s.Command.String() != "clean --dry-run" || s.RunID.String() != "run-0001" || s.OperationCount.String() != "3" {
		t.Fatalf("session = %+v", s)
	}
	if !s.Actions.OK {
		t.Fatalf("actions should be an object of counts: %+v", s.Actions)
	}
	a := s.Actions.Value
	if a.Removed.String() != "1" || a.Recycled.String() != "0" || a.Uninstalled.String() != "0" ||
		a.Skipped.String() != "1" || a.Failed.String() != "0" || a.Other.String() != "1" {
		t.Fatalf("actions = %+v", a)
	}
	if op := h.Operations.Value[0]; op.Action.String() != "removed" || op.Path.String() == Unknown {
		t.Fatalf("operation 0 = %+v", op)
	}

	hn, err := fakeClient(t, "history-null").History(context.Background())
	if err != nil {
		t.Fatalf("null fixture: %v", err)
	}
	if !hn.Sessions.OK || len(hn.Sessions.Value) != 2 {
		t.Fatalf("sessions = %+v", hn.Sessions)
	}
	nullActions := hn.Sessions.Value[0]
	if nullActions.Command.String() != "clean --dry-run" || nullActions.OperationCount.String() != Unknown || nullActions.Actions.OK {
		t.Fatalf("null-actions session = %+v", nullActions)
	}
	extra := hn.Sessions.Value[1]
	if !extra.Actions.OK {
		t.Fatalf("actions with extra key should still parse: %+v", extra.Actions)
	}
	if extra.Actions.Value.Removed.OK || extra.Actions.Value.Removed.String() != Unknown {
		t.Fatalf("null removed = %+v, want Unknown", extra.Actions.Value.Removed)
	}
	if extra.Actions.Value.Other.String() != "1" {
		t.Fatalf("other = %+v, want 1", extra.Actions.Value.Other)
	}
	op := hn.Operations.Value[0]
	if op.Action.String() != "other" || op.Path.String() != Unknown || op.Detail.String() != "预览" {
		t.Fatalf("operation = %+v", op)
	}

	_, err = ParseHistory([]byte(`{"sessions": [`))
	if err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Fatalf("broken JSON: %v", err)
	}
	_, err = ParseHistory([]byte(`{"sessions": null, "operations": null}`))
	if err != nil {
		t.Fatalf("null arrays should be Unknown, not error: %v", err)
	}
}

func TestCleanDryRun(t *testing.T) {
	dir := t.TempDir()
	listPath := filepath.Join(dir, "clean-list.txt")
	c := fakeClient(t, "clean", "MOLE_FAKE_LIST="+listPath)
	c.CleanListPath = listPath
	res, err := c.CleanDryRun(context.Background())
	if err != nil {
		t.Fatalf("CleanDryRun: %v", err)
	}
	if !res.ListModTime.After(res.RunStarted) {
		t.Fatalf("list mtime %s not after run start %s", res.ListModTime, res.RunStarted)
	}
	if len(res.Items) == 0 || len(res.Items) != len(res.Categories[0].Paths)+sumPaths(res.Categories[1:]) {
		t.Fatalf("items = %d, categories = %d", len(res.Items), len(res.Categories))
	}
	if len(res.Categories) != 3 {
		t.Fatalf("categories = %d, want 3", len(res.Categories))
	}
	if res.Categories[0].Title != "临时文件 (>7d old)" {
		t.Fatalf("first category title = %q", res.Categories[0].Title)
	}
	for _, item := range res.Items {
		if strings.HasPrefix(item, "#") || strings.TrimSpace(item) == "" {
			t.Fatalf("comment or blank leaked into items: %q", item)
		}
	}
	if res.PotentialSpace.String() != "181.8MB" {
		t.Fatalf("potential space = %q", res.PotentialSpace.String())
	}
	if res.ItemCount.String() != "13" {
		t.Fatalf("item count = %q", res.ItemCount.String())
	}
	if strings.Contains(res.Text, "\x1b[") {
		t.Fatal("ANSI codes should be stripped from Text")
	}
	if !strings.Contains(res.RawText, "\x1b[") {
		t.Fatal("RawText should keep the original output")
	}
	if !strings.Contains(res.Text, "Dry run complete") {
		t.Fatalf("text missing summary: %q", res.Text[:min(80, len(res.Text))])
	}

	// Sections parsed from the dry-run text.
	if len(res.Sections) != 5 {
		t.Fatalf("sections = %d, want 5: %+v", len(res.Sections), res.Sections)
	}
	names := []string{"User essentials", "Browser caches", "Applications", "Developer tools", "System cleanup"}
	for i, want := range names {
		if res.Sections[i].Name != want {
			t.Fatalf("section %d name = %q, want %q", i, res.Sections[i].Name, want)
		}
	}
	user := res.Sections[0]
	if user.ItemCount.String() != "7" || !user.Bytes.OK {
		t.Fatalf("User essentials totals = %+v / %+v", user.ItemCount, user.Bytes)
	}
	// Repeated lines are summed: "应用缓存" appears twice, plus one single-path line.
	apps := res.Sections[2]
	if apps.ItemCount.String() != "3" {
		t.Fatalf("Applications items = %q, want 3", apps.ItemCount.String())
	}
	if want := int64(40*1024 + 60*1024 + 925*1024); apps.Bytes.Value != want {
		t.Fatalf("Applications bytes = %d, want %d", apps.Bytes.Value, want)
	}
	if len(apps.Lines) != 3 || apps.Lines[0].Name != "应用缓存" || apps.Lines[0].ItemCount.String() != "1" {
		t.Fatalf("Applications lines = %+v", apps.Lines)
	}
	// A line without a size ("示例工具缓存") is Unknown, never zero.
	dev := res.Sections[3]
	if len(dev.Lines) != 1 || dev.Lines[0].Name != "示例工具缓存" {
		t.Fatalf("Developer tools lines = %+v", dev.Lines)
	}
	if dev.Lines[0].Bytes.OK || dev.Lines[0].Bytes.String() != Unknown || dev.Lines[0].ItemCount.OK {
		t.Fatalf("示例工具缓存 line = %+v, want Unknown count and bytes", dev.Lines[0])
	}
	if dev.Bytes.OK || dev.Bytes.String() != Unknown || dev.ItemCount.OK {
		t.Fatalf("Developer tools totals = %+v / %+v, want Unknown", dev.ItemCount, dev.Bytes)
	}
	if dev.UnknownBytes != 1 || dev.UnknownCounts != 1 {
		t.Fatalf("Developer tools unknown counts = %d/%d, want 1/1", dev.UnknownCounts, dev.UnknownBytes)
	}
	// "✓ Nothing to tidy" is not a result line and must not add Unknown counts.
	empty := res.Sections[4]
	if len(empty.Lines) != 0 || empty.UnknownBytes != 0 || empty.UnknownCounts != 0 || empty.Bytes.String() != "0" || empty.ItemCount.String() != "0" {
		t.Fatalf("empty section = %+v", empty)
	}

	// Known sections' totals should roughly match the summary "Potential space".
	if !res.PotentialBytes.OK {
		t.Fatalf("potential bytes = %+v", res.PotentialBytes)
	}
	knownItems, knownBytes := 0, int64(0)
	for _, sec := range res.Sections {
		if sec.ItemCount.OK {
			knownItems += sec.ItemCount.Value
		}
		if sec.Bytes.OK {
			knownBytes += sec.Bytes.Value
		}
	}
	if knownItems != res.ItemCount.Value {
		t.Fatalf("known section items = %d, summary items = %d", knownItems, res.ItemCount.Value)
	}
	diff := knownBytes - res.PotentialBytes.Value
	if diff < 0 {
		diff = -diff
	}
	if diff*100 > res.PotentialBytes.Value { // within 1%
		t.Fatalf("known section bytes %d vs potential %d differ by %d", knownBytes, res.PotentialBytes.Value, diff)
	}
}

func TestParseCleanSections(t *testing.T) {
	// Unreadable sizes stay Unknown, repeated lines sum, decimal comma and
	// ANSI codes are handled.
	text := "\x1b[1;35m➤ Browser caches\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mCache A \x1b[0;33m(2 items, 1,5GB dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mCache A \x1b[0;33m(1 item, 500MB dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mOdd cache \x1b[0;33m(4 items, lots dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mNo size line\n" +
		"\x1b[1;35m➤ Other\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mSingle \x1b[0;33m(2.0KB dry)\x1b[0m\n" +
		"======\n" +
		"Potential space: 1.7GB | Items: 7\n"
	secs := ParseCleanSections(text)
	if len(secs) != 2 {
		t.Fatalf("sections = %+v", secs)
	}
	b := secs[0]
	if b.Name != "Browser caches" || len(b.Lines) != 4 {
		t.Fatalf("section 0 = %+v", b)
	}
	if b.Lines[0].Name != "Cache A" || b.Lines[0].ItemCount.String() != "2" {
		t.Fatalf("line 0 = %+v", b.Lines[0])
	}
	if want := int64(1.5 * 1024 * 1024 * 1024); b.Lines[0].Bytes.Value != want {
		t.Fatalf("line 0 bytes = %d, want %d", b.Lines[0].Bytes.Value, want)
	}
	if b.Lines[2].ItemCount.String() != "4" || b.Lines[2].Bytes.OK || b.Lines[2].Bytes.String() != Unknown {
		t.Fatalf("unreadable size line = %+v", b.Lines[2])
	}
	if b.Lines[3].Name != "No size line" || b.Lines[3].Bytes.OK || b.Lines[3].ItemCount.OK {
		t.Fatalf("no-size line = %+v", b.Lines[3])
	}
	// Any unknown line makes the section total Unknown, never a partial sum.
	if b.ItemCount.OK || b.Bytes.OK || b.UnknownCounts != 1 || b.UnknownBytes != 2 {
		t.Fatalf("section with unknown lines = %+v (unknown counts %d/%d)", b, b.UnknownCounts, b.UnknownBytes)
	}
	other := secs[1]
	if other.Name != "Other" || other.ItemCount.String() != "1" || other.Bytes.Value != 2048 {
		t.Fatalf("section 1 = %+v", other)
	}
	items, bytes := (CleanResult{Sections: secs}).SectionTotals()
	if items.OK || bytes.OK {
		t.Fatalf("SectionTotals with an unknown section = %+v %+v", items, bytes)
	}
	items, bytes = (CleanResult{Sections: secs[1:]}).SectionTotals()
	if items.String() != "1" || bytes.Value != 2048 {
		t.Fatalf("SectionTotals = %+v %+v", items, bytes)
	}
	// A section whose only line has no size has an Unknown total, never zero.
	onlyUnknown := ParseCleanSections("\x1b[1;35m➤ Tools\x1b[0m\n  \x1b[0;33m○ \x1b[0mowner cache\n")
	if len(onlyUnknown) != 1 || onlyUnknown[0].Bytes.OK || onlyUnknown[0].ItemCount.OK || onlyUnknown[0].UnknownBytes != 1 {
		t.Fatalf("only-unknown section = %+v", onlyUnknown)
	}
	if _, sb := (CleanResult{Sections: onlyUnknown}).SectionTotals(); sb.OK {
		t.Fatalf("SectionTotals should be Unknown: %+v", sb)
	}

	// Exactly sized sections match a Potential space summary within rounding.
	sized := "\x1b[1;35m➤ Caches\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mOne \x1b[0;33m(2 items, 10.0MB dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mTwo \x1b[0;33m(1 item, 5.0MB dry)\x1b[0m\n" +
		"\n" + strings.Repeat("=", 70) + "\n" +
		"Dry run complete - no changes made\n" +
		"Potential space: \x1b[0;32m15.0MB\x1b[0m | Items: 3\n"
	secs = ParseCleanSections(sized)
	if len(secs) != 1 || secs[0].ItemCount.String() != "3" || secs[0].Bytes.Value != 15*1024*1024 {
		t.Fatalf("sized sections = %+v", secs)
	}
	var res CleanResult
	res.Sections = secs
	parseCleanSummary(StripANSI(sized), &res)
	if res.PotentialBytes.Value != 15*1024*1024 || res.ItemCount.String() != "3" {
		t.Fatalf("summary = %+v %+v", res.PotentialBytes, res.ItemCount)
	}
	ti, tb := res.SectionTotals()
	if ti.String() != "3" || tb.Value != res.PotentialBytes.Value {
		t.Fatalf("totals %+v %+v vs potential %+v", ti, tb, res.PotentialBytes)
	}
}

func TestCleanZeroSizeIsUnknown(t *testing.T) {
	// Mole prints "(N items, 0B dry)" when Get-PathSize failed, so 0B is Unknown.
	text := "\x1b[1;35m➤ Caches\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mBroken cache \x1b[0;33m(3 items, 0B dry)\x1b[0m\n"
	secs := ParseCleanSections(text)
	if len(secs) != 1 || len(secs[0].Lines) != 1 {
		t.Fatalf("sections = %+v", secs)
	}
	ln := secs[0].Lines[0]
	if ln.ItemCount.String() != "3" || ln.Bytes.OK || ln.Bytes.String() != Unknown {
		t.Fatalf("0B line = %+v, want count 3 and Bytes Unknown", ln)
	}
	if secs[0].Bytes.OK || secs[0].Bytes.String() != Unknown {
		t.Fatalf("section Bytes = %+v, want Unknown", secs[0].Bytes)
	}
	if secs[0].ItemCount.String() != "3" || secs[0].UnknownBytes != 1 || secs[0].UnknownCounts != 0 {
		t.Fatalf("section = %+v, want count 3 and Bytes Unknown", secs[0])
	}

	// Single-path line printing 0B is also Unknown.
	single := ParseCleanSections("\x1b[1;35m➤ Caches\x1b[0m\n  \x1b[0;33m○ \x1b[0mEmpty looking \x1b[0;33m(0B dry)\x1b[0m\n")
	if len(single) != 1 || single[0].Lines[0].Bytes.OK || single[0].Bytes.OK || single[0].UnknownBytes != 1 {
		t.Fatalf("single 0B line = %+v", single)
	}

	// Mixed with known lines: the section total stays Unknown, never 0 or a partial sum.
	mixed := "\x1b[1;35m➤ Caches\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mKnown cache \x1b[0;33m(2 items, 10.0MB dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mBroken cache \x1b[0;33m(3 items, 0B dry)\x1b[0m\n"
	m := ParseCleanSections(mixed)
	if len(m) != 1 {
		t.Fatalf("sections = %+v", m)
	}
	if m[0].Bytes.OK || m[0].Bytes.String() != Unknown || m[0].ItemCount.String() != "5" {
		t.Fatalf("mixed section totals = %+v / %+v, want count 5 and Bytes Unknown", m[0].ItemCount, m[0].Bytes)
	}
	if m[0].UnknownBytes != 1 || m[0].UnknownCounts != 0 {
		t.Fatalf("mixed section unknown counts = %d/%d, want 0/1", m[0].UnknownCounts, m[0].UnknownBytes)
	}
	if m[0].Lines[0].Bytes.Value != 10*1024*1024 || m[0].Lines[1].Bytes.OK {
		t.Fatalf("mixed lines = %+v", m[0].Lines)
	}
	ti, tb := (CleanResult{Sections: m}).SectionTotals()
	if ti.String() != "5" || tb.OK {
		t.Fatalf("SectionTotals = %+v %+v, want count 5 and Bytes Unknown", ti, tb)
	}
}

func TestCleanNothingToTidyAndRecycle(t *testing.T) {
	// Stop-Section prints "  ✓ Nothing to tidy"; it must not become a line.
	text := "\x1b[1;35m➤ System cleanup\x1b[0m\n" +
		"  \x1b[0;32m✓ \x1b[0mNothing to tidy\n" +
		"\x1b[1;35m➤ Browser caches\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mCache \x1b[0;33m(1 item, 5.0MB dry)\x1b[0m\n"
	secs := ParseCleanSections(text)
	if len(secs) != 2 {
		t.Fatalf("sections = %+v", secs)
	}
	if len(secs[0].Lines) != 0 || secs[0].UnknownBytes != 0 || secs[0].UnknownCounts != 0 {
		t.Fatalf("Nothing to tidy leaked into section: %+v", secs[0])
	}
	if secs[1].ItemCount.String() != "1" || secs[1].Bytes.Value != 5*1024*1024 {
		t.Fatalf("second section = %+v", secs[1])
	}

	// Single-path lines can be recycled folders: Mole prints them but leaves
	// them out of Potential space, so section totals can exceed it. This test
	// pins that documented behaviour so callers do not require equality.
	recycle := "\x1b[1;35m➤ Applications\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mOld folder \x1b[0;33m(100.0MB dry)\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mCache \x1b[0;33m(1 item, 5.0MB dry)\x1b[0m\n" +
		strings.Repeat("=", 70) + "\n" +
		"Dry run complete - no changes made\n" +
		"Potential space: \x1b[0;32m5.0MB\x1b[0m | Items: 1\n"
	rsecs := ParseCleanSections(recycle)
	var res CleanResult
	res.Sections = rsecs
	parseCleanSummary(StripANSI(recycle), &res)
	if len(rsecs) != 1 || !rsecs[0].Bytes.OK || rsecs[0].Bytes.Value != 105*1024*1024 || rsecs[0].ItemCount.String() != "2" {
		t.Fatalf("recycle section = %+v", rsecs)
	}
	if rsecs[0].Bytes.Value <= res.PotentialBytes.Value {
		t.Fatalf("expected section bytes %d > potential %d for recycle line", rsecs[0].Bytes.Value, res.PotentialBytes.Value)
	}
	ti, tb := res.SectionTotals()
	if !ti.OK || !tb.OK || tb.Value <= res.PotentialBytes.Value {
		t.Fatalf("SectionTotals = %+v %+v vs potential %+v", ti, tb, res.PotentialBytes)
	}
}

func TestParseByteSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"0B", 0, false},
		{"0.0KB", 0, false},
		{"749KB", 749 * 1024, true},
		{"484KB", 484 * 1024, true},
		{"7.4MB", int64(math.Round(7.4 * 1024 * 1024)), true},
		{"2.99GB", int64(math.Round(2.99 * 1024 * 1024 * 1024)), true},
		{"2,99GB", int64(math.Round(2.99 * 1024 * 1024 * 1024)), true},
		{"1,024KB", 1024 * 1024, true},
		{"1.5TB", int64(math.Round(1.5 * 1024 * 1024 * 1024 * 1024)), true},
		{"lots", 0, false},
		{"12XB", 0, false},
		{"", 0, false},
		{"-5MB", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseByteSize(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("parseByteSize(%q) = %d, %v; want %d, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCleanDryRunStaleList(t *testing.T) {
	dir := t.TempDir()
	listPath := filepath.Join(dir, "clean-list.txt")
	if err := os.WriteFile(listPath, []byte("# old list\nC:\\old.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(listPath, old, old); err != nil {
		t.Fatal(err)
	}
	c := fakeClient(t, "clean-stale")
	c.CleanListPath = listPath
	_, err := c.CleanDryRun(context.Background())
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("got %v, want stale error", err)
	}

	// Same timestamp as run start must also be rejected (must be strictly newer).
	equalPath := filepath.Join(dir, "clean-list-equal.txt")
	if err := os.WriteFile(equalPath, []byte("# equal list\nC:\\old.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(equalPath, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(equalPath); err != nil || !info.ModTime().Equal(fixed) {
		t.Skipf("filesystem cannot store exact timestamp %s (got %v, %v)", fixed, info, err)
	}
	cEq := fakeClient(t, "clean-stale")
	cEq.CleanListPath = equalPath
	cEq.Now = func() time.Time { return fixed }
	_, err = cEq.CleanDryRun(context.Background())
	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("equal timestamp: got %v, want stale error", err)
	}

	missing := filepath.Join(dir, "nothing-here.txt")
	c2 := fakeClient(t, "clean-stale")
	c2.CleanListPath = missing
	_, err = c2.CleanDryRun(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("got %v, want not found error", err)
	}
}

func TestParseCleanListNoHeader(t *testing.T) {
	cats, items := ParseCleanList("C:\\a.tmp\n# Cache\nC:\\b.tmp\n")
	if len(items) != 2 || len(cats) != 2 {
		t.Fatalf("cats=%d items=%d: %+v", len(cats), len(items), cats)
	}
	if cats[0].Title != Unknown || cats[1].Title != "Cache" {
		t.Fatalf("titles = %q, %q", cats[0].Title, cats[1].Title)
	}
}

func TestTimeout(t *testing.T) {
	c := fakeClient(t, "sleep")
	c.Timeout = 300 * time.Millisecond
	start := time.Now()
	_, err := c.Version(context.Background())
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want ErrTimeout and DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
	_, err = c.Analyze(context.Background(), `C:\`)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Analyze err = %v, want ErrTimeout", err)
	}
	start = time.Now()
	_, err = c.UninstallList(context.Background())
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("UninstallList err = %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("UninstallList timeout took %s", elapsed)
	}
}

func TestCancel(t *testing.T) {
	c := fakeClient(t, "sleep")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := c.UninstallList(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("cancel took %s", elapsed)
	}
}

func TestMoMissing(t *testing.T) {
	c := &Client{MoPath: filepath.Join(t.TempDir(), "no-mo.exe")}
	ctx := context.Background()
	if _, err := c.Version(ctx); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Version: %v", err)
	}
	if _, err := c.Analyze(ctx, `C:\`); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Analyze: %v", err)
	}
	if _, err := c.UninstallList(ctx); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("UninstallList: %v", err)
	}
	if _, err := c.History(ctx); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("History: %v", err)
	}
	if _, err := c.CleanDryRun(ctx); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("CleanDryRun: %v", err)
	}
}

func sumPaths(cats []CleanCategory) int {
	n := 0
	for _, c := range cats {
		n += len(c.Paths)
	}
	return n
}

func waitForPID(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && len(strings.TrimSpace(string(data))) > 0 {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return pid
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("pid file %s not written", path)
	return 0
}

func processAlive(pid int) bool {
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/FO", "CSV", "/NH").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), `"`+strconv.Itoa(pid)+`"`)
}
