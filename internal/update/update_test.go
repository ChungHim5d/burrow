package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestVersionTagsAndNumericCompare(t *testing.T) {
	cases := []struct {
		tag  string
		want string
		ok   bool
	}{
		{"V1.48.0-windows", "1.48.0", true},
		{"v1.30.0-windows", "1.30.0", true},
		{"v1.9.0-WINDOWS", "1.9.0", true},
		{"V1.78.0", "", false},
		{"V0.11.0-linux", "", false},
		{"1.48.0-windows", "", false},
		{"v1.48.0-windows-x64", "", false},
		{"v1.48-windows", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		v, ok := ParseTag(c.tag)
		if ok != c.ok {
			t.Errorf("ParseTag(%q) ok = %v, want %v", c.tag, ok, c.ok)
			continue
		}
		if ok && v.String() != c.want {
			t.Errorf("ParseTag(%q) = %q, want %q", c.tag, v.String(), c.want)
		}
	}
	nine, _ := ParseTag("v1.9.0-windows")
	ten, _ := ParseTag("v1.10.0-windows")
	if nine.Compare(ten) >= 0 || ten.Compare(nine) <= 0 {
		t.Fatalf("numeric compare wrong: 1.9.0 vs 1.10.0")
	}
	if nine.Compare(nine) != 0 {
		t.Fatal("equal versions should compare 0")
	}
	if v, ok := ParseInstalled("Mole version 1.48.0\r\nWindows: x\r\nInstall: Scoop"); !ok || v.String() != "1.48.0" {
		t.Fatalf("ParseInstalled = %v, %v", v, ok)
	}
	if _, ok := ParseInstalled("no version here"); ok {
		t.Fatal("unexpected version parsed")
	}
}

const sampleReleases = `[
  {"tag_name":"V1.78.0","body":"mac release","draft":false,"prerelease":false},
  {"tag_name":"V0.11.0-linux","body":"linux","draft":false,"prerelease":false},
  {"tag_name":"V1.49.0-windows","body":"Windows fixes\n- one\n- two","draft":false,"prerelease":false},
  {"tag_name":"V1.48.0-windows","body":"older","draft":false,"prerelease":false},
  {"tag_name":"V1.47.0-windows","body":"oldest","draft":false,"prerelease":false},
  {"tag_name":"V1.50.0-windows","body":"draft","draft":true,"prerelease":false},
  {"tag_name":"V1.51.0-windows","body":"pre","draft":false,"prerelease":true}
]`

func fakeFetch(data string, calls *int) func(context.Context) ([]byte, error) {
	return func(context.Context) ([]byte, error) {
		*calls++
		return []byte(data), nil
	}
}

func TestLatestWindowsIgnoresMacAndPicksHighest(t *testing.T) {
	releases, err := ParseReleases([]byte(sampleReleases))
	if err != nil {
		t.Fatal(err)
	}
	rel, v, ok := LatestWindows(releases)
	if !ok || v.String() != "1.49.0" || !strings.HasPrefix(rel.Body, "Windows fixes") {
		t.Fatalf("LatestWindows = %q %v %v", rel.TagName, v, ok)
	}
	// Mac-only list: no Windows release at all.
	onlyMac, _ := ParseReleases([]byte(`[{"tag_name":"V1.78.0"},{"tag_name":"V0.11.0-linux"}]`))
	if _, _, ok := LatestWindows(onlyMac); ok {
		t.Fatal("Mac-only releases must not be offered on Windows")
	}
}

func TestCheckNewerAndUpToDate(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	calls := 0
	c := &Checker{
		Now:       func() time.Time { return now },
		Fetch:     fakeFetch(sampleReleases, &calls),
		StatePath: filepath.Join(t.TempDir(), "state.json"),
	}
	installed := "Mole version 1.48.0\nInstall: Scoop"
	n, err := c.Check(context.Background(), installed, false)
	if err != nil {
		t.Fatal(err)
	}
	if n == nil || n.Available != "1.49.0" || n.Installed != "1.48.0" {
		t.Fatalf("notice = %+v", n)
	}
	if !strings.Contains(n.Notes, "- one\n- two") {
		t.Fatalf("notes not plain release body: %q", n.Notes)
	}
	if calls != 1 {
		t.Fatalf("fetch calls = %d", calls)
	}

	// Same day, new Checker reading the same state file: cached, no fetch.
	c2 := &Checker{
		Now:       func() time.Time { return now.Add(2 * time.Hour) },
		Fetch:     func(context.Context) ([]byte, error) { t.Fatal("fetch must not run while cached"); return nil, nil },
		StatePath: c.StatePath,
	}
	n2, err := c2.Check(context.Background(), "Mole version 1.49.0\nInstall: Scoop", false)
	if err != nil || n2 != nil {
		t.Fatalf("after update cached check = %+v, %v; want nil notice", n2, err)
	}

	// Latest Windows release equals installed: no notice.
	if n, err := c2.Check(context.Background(), "Mole version 1.49.0", false); err != nil || n != nil {
		t.Fatalf("up to date = %+v, %v", n, err)
	}
}

func TestCheckOnceADayAndCheckNow(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	calls := 0
	c := &Checker{
		Now:       func() time.Time { return now },
		Fetch:     fakeFetch(sampleReleases, &calls),
		StatePath: filepath.Join(t.TempDir(), "state.json"),
	}
	installed := "Mole version 1.48.0"
	if _, err := c.Check(context.Background(), installed, false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Check(context.Background(), installed, false); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("automatic check called GitHub %d times in one day, want 1", calls)
	}
	// "Check now" forces a fresh call even within the day.
	if _, err := c.Check(context.Background(), installed, true); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("Check now did not fetch: calls = %d", calls)
	}
	// Next day automatic check runs again.
	now = now.Add(24 * time.Hour)
	if _, err := c.Check(context.Background(), installed, false); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("next-day check calls = %d, want 3", calls)
	}
}

func TestCheckOfflineAndRateLimitedDoNothing(t *testing.T) {
	for _, fetchErr := range []error{
		ErrOffline,
		ErrRateLimited,
		fmtErr("HTTP 403"),
	} {
		statePath := filepath.Join(t.TempDir(), "state.json")
		calls := 0
		c := &Checker{
			Now:       func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
			Fetch:     func(context.Context) ([]byte, error) { calls++; return nil, fetchErr },
			StatePath: statePath,
		}
		n, err := c.Check(context.Background(), "Mole version 1.48.0", false)
		if n != nil || err == nil {
			t.Fatalf("offline check = %+v, %v; want nil notice and error", n, err)
		}
		if _, statErr := os.Stat(statePath); !os.IsNotExist(statErr) {
			t.Fatalf("offline check wrote state file (%v)", statErr)
		}
		// Nothing was cached, so the next attempt tries again ("try later").
		if _, err := c.Check(context.Background(), "Mole version 1.48.0", false); err == nil || calls != 2 {
			t.Fatalf("later retry calls = %d, err = %v", calls, err)
		}
	}
}

type fmtErr string

func (e fmtErr) Error() string { return string(e) }

func TestDetectKind(t *testing.T) {
	noGit := func(string) bool { return false }
	versionScoop := "Mole version 1.48.0\r\nWindows: 11\r\nArchitecture: AMD64\r\nDisk Free: 1GB\r\nInstall: Scoop"
	versionOther := "Mole version 1.48.0\r\nInstall: Portable"
	cases := []struct {
		name    string
		path    string
		version string
		isDir   func(string) bool
		want    Kind
	}{
		{"scoop shim path", `C:\Users\me\scoop\shims\mo.exe`, versionOther, noGit, KindScoop},
		{"scoop apps path", `C:\Users\me\scoop\apps\mole\current\mo.exe`, versionOther, noGit, KindScoop},
		{"scoop via version line", `C:\tools\mo.exe`, versionScoop, noGit, KindScoop},
		{"winget package folder", `C:\Users\me\AppData\Local\Microsoft\WinGet\Packages\tw93.MoleCLI_Microsoft.Winget.Source_8wekyb3d8bbwe\mo.exe`, versionOther, noGit, KindWinGet},
		{"git folder parent", `C:\src\mole\bin\mo.exe`, versionOther, func(p string) bool {
			return strings.EqualFold(p, `C:\src\mole\.git`)
		}, KindGit},
		{"git folder current", `C:\src\mole\mo.exe`, versionOther, func(p string) bool {
			return strings.EqualFold(p, `C:\src\mole\.git`)
		}, KindGit},
		{"other", `C:\Users\me\AppData\Local\Programs\mole-cli\mo.exe`, versionOther, noGit, KindOther},
		{"scoop line wins without path", `C:\Users\me\AppData\Local\Programs\mole-cli\mo.exe`, versionScoop, noGit, KindScoop},
	}
	for _, c := range cases {
		if got := DetectKind(c.path, c.version, c.isDir); got != c.want {
			t.Errorf("%s: DetectKind = %q, want %q", c.name, got, c.want)
		}
	}
	// Real fixture says Install: Example and is not in a Scoop/WinGet/Git folder.
	raw, err := os.ReadFile(filepath.Join("..", "mole", "testdata", "version.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := DetectKind(`C:\tools\mo.exe`, string(raw), noGit); got != KindOther {
		t.Errorf("fixture version.txt DetectKind = %q, want other", got)
	}
}

func TestStepsExactArguments(t *testing.T) {
	type call struct {
		exe  string
		args []string
	}
	toCalls := func(steps []Step) []call {
		out := make([]call, 0, len(steps))
		for _, s := range steps {
			out = append(out, call{s.Exe, s.Args})
		}
		return out
	}
	scoop := toCalls(Steps(KindScoop))
	wantScoop := []call{{"scoop", []string{"update"}}, {"scoop", []string{"update", "mole"}}}
	if !reflect.DeepEqual(scoop, wantScoop) {
		t.Errorf("Scoop steps = %#v, want %#v", scoop, wantScoop)
	}
	wantWinGet := []call{{"winget", []string{"upgrade", "tw93.MoleCLI"}}}
	if got := toCalls(Steps(KindWinGet)); !reflect.DeepEqual(got, wantWinGet) {
		t.Errorf("WinGet steps = %#v, want %#v", got, wantWinGet)
	}
	wantGit := []call{{"mo", []string{"update"}}}
	if got := toCalls(Steps(KindGit)); !reflect.DeepEqual(got, wantGit) {
		t.Errorf("Git steps = %#v, want %#v", got, wantGit)
	}
	if got := Steps(KindOther); len(got) != 0 {
		t.Errorf("Other steps = %#v, want none", got)
	}
}

type fakeRunner struct {
	events *[]string
	calls  []runnerCall
	out    string
	err    error
}

type runnerCall struct {
	exe  string
	args []string
}

func (f *fakeRunner) Run(ctx context.Context, exe string, args []string) (string, error) {
	*f.events = append(*f.events, "run:"+exe+":"+strings.Join(args, " "))
	f.calls = append(f.calls, runnerCall{exe, append([]string{}, args...)})
	return f.out, f.err
}

func TestRunScoopOrderAndExactArgs(t *testing.T) {
	var events []string
	runner := &fakeRunner{events: &events}
	var progress []string
	res := Run(context.Background(), Deps{
		Runner:      runner,
		Stop:        func() { events = append(events, "stop") },
		Kind:        KindScoop,
		MoPath:      `C:\Users\me\scoop\shims\mo.exe`,
		VersionText: "Mole version 1.47.0\nInstall: Scoop",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { return "Mole version 1.48.0\nInstall: Scoop", nil },
		Checks:      func(context.Context) map[string]error { return map[string]error{"status": nil, "disk": nil} },
		OnProgress:  func(m string) { progress = append(progress, m) },
	})
	if res.Err != nil {
		t.Fatalf("Run err = %v", res.Err)
	}
	if len(events) < 2 || events[0] != "stop" {
		t.Fatalf("stop must happen before commands, events = %v", events)
	}
	want := []runnerCall{
		{"scoop", []string{"update"}},
		{"scoop", []string{"update", "mole"}},
	}
	if !reflect.DeepEqual(runner.calls, want) {
		t.Fatalf("runner calls = %#v, want %#v", runner.calls, want)
	}
	if !res.Ran || !res.UpToDate || res.InstalledBefore != "1.47.0" || res.InstalledAfter != "1.48.0" {
		t.Fatalf("result = %+v", res)
	}
	if res.Message != "Mole is now 1.48.0." {
		t.Fatalf("message = %q", res.Message)
	}
	if len(res.Disabled) != 0 {
		t.Fatalf("disabled = %v", res.Disabled)
	}
	if len(progress) == 0 || !strings.Contains(strings.Join(progress, "|"), "Updating Mole with Scoop") {
		t.Fatalf("progress = %v", progress)
	}
}

func TestRunWinGetAndGitExactArgs(t *testing.T) {
	var events []string
	win := &fakeRunner{events: &events}
	res := Run(context.Background(), Deps{
		Runner:      win,
		Stop:        func() { events = append(events, "stop") },
		Kind:        KindWinGet,
		VersionText: "Mole version 1.47.0",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { return "Mole version 1.48.0", nil },
	})
	if len(win.calls) != 1 || win.calls[0].exe != "winget" ||
		!reflect.DeepEqual(win.calls[0].args, []string{"upgrade", "tw93.MoleCLI"}) {
		t.Fatalf("winget calls = %#v", win.calls)
	}
	if !res.UpToDate {
		t.Fatalf("winget result = %+v", res)
	}

	events = nil
	git := &fakeRunner{events: &events}
	res = Run(context.Background(), Deps{
		Runner:      git,
		Stop:        func() { events = append(events, "stop") },
		Kind:        KindGit,
		VersionText: "Mole version 1.47.0",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { return "Mole version 1.48.0", nil },
	})
	if len(git.calls) != 1 || git.calls[0].exe != "mo" ||
		!reflect.DeepEqual(git.calls[0].args, []string{"update"}) {
		t.Fatalf("git calls = %#v", git.calls)
	}
	if events[0] != "stop" || events[1] != "run:mo:update" {
		t.Fatalf("git events = %v", events)
	}
	if !res.UpToDate {
		t.Fatalf("git result = %+v", res)
	}
}

func TestRunOtherRunsNothing(t *testing.T) {
	var events []string
	runner := &fakeRunner{events: &events}
	stopped := false
	res := Run(context.Background(), Deps{
		Runner:      runner,
		Stop:        func() { stopped = true },
		Kind:        KindOther,
		VersionText: "Mole version 1.47.0",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { t.Fatal("version must not run"); return "", nil },
		Checks:      func(context.Context) map[string]error { t.Fatal("checks must not run"); return nil },
	})
	if len(runner.calls) != 0 || len(events) != 0 || stopped {
		t.Fatalf("Other ran commands: calls=%v events=%v stopped=%v", runner.calls, events, stopped)
	}
	if res.Ran || res.Message != OtherInstructions {
		t.Fatalf("Other result = %+v", res)
	}
}

func TestRunPackageManagerLacksVersion(t *testing.T) {
	var events []string
	runner := &fakeRunner{events: &events}
	res := Run(context.Background(), Deps{
		Runner:      runner,
		Stop:        func() {},
		Kind:        KindScoop,
		VersionText: "Mole version 1.47.0",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { return "Mole version 1.47.0", nil },
	})
	if res.Err != nil || res.UpToDate {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.Message, "Scoop does not have Mole 1.48.0 yet") || !strings.Contains(res.Message, "1.47.0") {
		t.Fatalf("message = %q", res.Message)
	}
}

func TestRunDisablesOnlyChangedScreen(t *testing.T) {
	var events []string
	runner := &fakeRunner{events: &events}
	res := Run(context.Background(), Deps{
		Runner:      runner,
		Stop:        func() {},
		Kind:        KindScoop,
		VersionText: "Mole version 1.47.0",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { return "Mole version 1.48.0", nil },
		Checks: func(context.Context) map[string]error {
			return map[string]error{
				"status":  nil,
				"disk":    errors.New("mole: analyze: invalid JSON"),
				"apps":    nil,
				"history": nil,
			}
		},
	})
	if len(res.Disabled) != 1 {
		t.Fatalf("disabled = %v, want only disk", res.Disabled)
	}
	msg, ok := res.Disabled["disk"]
	if !ok || !strings.Contains(msg, "Disk is disabled") || !strings.Contains(msg, "invalid JSON") {
		t.Fatalf("disk explanation = %q", msg)
	}
	if res.Err != nil || !res.UpToDate {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunCommandErrorIsReported(t *testing.T) {
	var events []string
	runner := &fakeRunner{events: &events, out: "scoop: something broke", err: errors.New("exit status 1")}
	res := Run(context.Background(), Deps{
		Runner:      runner,
		Stop:        func() { events = append(events, "stop") },
		Kind:        KindScoop,
		VersionText: "Mole version 1.47.0",
		Target:      "1.48.0",
		Version:     func(context.Context) (string, error) { return "Mole version 1.47.0", nil },
	})
	if res.Err == nil {
		t.Fatal("expected error")
	}
	if len(runner.calls) != 1 {
		t.Fatalf("should stop after first failed step, calls = %#v", runner.calls)
	}
	if !strings.Contains(res.Message, "did not finish") || !strings.Contains(res.Message, "something broke") {
		t.Fatalf("message = %q", res.Message)
	}
}
