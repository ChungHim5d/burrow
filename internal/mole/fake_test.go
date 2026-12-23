package mole

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary act as a fake mo.exe when MOLE_FAKE is set.
func TestMain(m *testing.M) {
	if mode := os.Getenv("MOLE_FAKE"); mode != "" {
		os.Exit(runFake(mode))
	}
	os.Exit(m.Run())
}

func expectArgs(want ...string) error {
	got := os.Args[1:]
	if len(got) != len(want) {
		return fmt.Errorf("args: got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			return fmt.Errorf("args: got %q, want %q", got, want)
		}
	}
	return nil
}

func emitTestdata(name string) int {
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	_, _ = os.Stdout.Write(data)
	return 0
}

func runFake(mode string) int {
	switch mode {
	case "version":
		if err := expectArgs("--version"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("version.txt")
	case "version-weird":
		if err := expectArgs("--version"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Println("something unexpected")
		return 0
	case "status":
		if err := expectArgs("status", "--watch", "--interval=2s"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("status.ndjson")
	case "status-null":
		if err := expectArgs("status", "--watch", "--interval=2s"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("status-null.ndjson")
	case "status-broken":
		if err := expectArgs("status", "--watch", "--interval=2s"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Println(`{"health_score": 90, "cpu": {"core_count": 4}, "memory": {}}`)
		fmt.Println(`{"health_score": 90, "cpu": {`)
		return 0
	case "analyze":
		if err := expectArgs("analyze", "--json", `C:\`); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("analyze.json")
	case "analyze-null":
		if err := expectArgs("analyze", "--json", `C:\`); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("analyze-null.json")
	case "analyze-space":
		if err := expectArgs("analyze", "--json", `D:\My Data Folder\Sub Folder`); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("analyze.json")
	case "uninstall":
		if err := expectArgs("uninstall", "--list"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("uninstall-list.json")
	case "uninstall-null":
		if err := expectArgs("uninstall", "--list"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("uninstall-null.json")
	case "history":
		if err := expectArgs("history", "--json", "--limit", "200"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("history.json")
	case "history-null":
		if err := expectArgs("history", "--json", "--limit", "200"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("history-null.json")
	case "clean":
		if err := expectArgs("clean", "--dry-run"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		list, err := os.ReadFile("testdata/clean-list.txt")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 3
		}
		if target := os.Getenv("MOLE_FAKE_LIST"); target != "" {
			if err := os.WriteFile(target, list, 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 3
			}
		}
		return emitTestdata("clean-dry-run.txt")
	case "clean-stale":
		if err := expectArgs("clean", "--dry-run"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return emitTestdata("clean-dry-run.txt")
	case "sleep":
		if pidFile := os.Getenv("MOLE_FAKE_PID"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		time.Sleep(30 * time.Second)
		return 0
	case "stream":
		// One status line, then silence: keeps the pipe open for idle tests.
		if pidFile := os.Getenv("MOLE_FAKE_PID"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		data, err := os.ReadFile("testdata/status.ndjson")
		if err != nil {
			return 3
		}
		line := strings.SplitN(string(data), "\n", 2)[0]
		_, _ = fmt.Fprintln(os.Stdout, line)
		time.Sleep(30 * time.Second)
		return 0
	case "fail":
		fmt.Fprintln(os.Stderr, "boom: simulated failure")
		return 1
	case "clean-real":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Print("\x1b[1;35m➤ User essentials\x1b[0m\n" +
			"  \x1b[0;32m✓ \x1b[0mTemporary files \x1b[0;32m(3 items, 7.4MB)\x1b[0m\n" +
			strings.Repeat("=", 70) + "\n" +
			"\x1b[0;34mCleanup complete\x1b[0m\n" +
			"Removed: \x1b[0;32m7.4MB\x1b[0m | Items: 3\n" +
			"Free space: 100.01GB\n")
		return 0
	case "clean-real-env":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Printf("MOLE_DRY_RUN=%s\n", os.Getenv("MOLE_DRY_RUN"))
		return 0
	case "clean-real-fail":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Print("  ✗ Cleanup error: simulated failure\n")
		return 1
	case "clean-real-garbage":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Print("(((( random garbage ))))\n")
		return 0
	case "clean-real-hang":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if pidFile := os.Getenv("MOLE_FAKE_PID"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		ms := 30000
		if v := os.Getenv("MOLE_FAKE_SLEEP_MS"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				ms = n
			}
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		fmt.Print("Cleanup complete\nRemoved: 1.0KB | Items: 1\n")
		return 0
	case "clean-real-orphan":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		fmt.Print("\x1b[0;34mCleanup complete\x1b[0m\nRemoved: 1.0KB | Items: 1\n")
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "MOLE_FAKE=hold-stdout")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			return 4
		}
		return 0
	case "hold-stdout":
		if pidFile := os.Getenv("MOLE_FAKE_CHILD_PID"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		time.Sleep(15 * time.Second)
		return 0
	case "clean-real-hang-with-child":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if pidFile := os.Getenv("MOLE_FAKE_PID"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "MOLE_FAKE=hold-stdout")
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		if err := child.Start(); err != nil {
			return 4
		}
		ms := 800
		if v := os.Getenv("MOLE_FAKE_SLEEP_MS"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				ms = n
			}
		}
		time.Sleep(time.Duration(ms) * time.Millisecond)
		fmt.Print("Cleanup complete\nRemoved: 1.0KB | Items: 1\n")
		return 0
	case "clean-real-release":
		if err := expectArgs("clean"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if pidFile := os.Getenv("MOLE_FAKE_PID"); pidFile != "" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
		}
		release := os.Getenv("MOLE_FAKE_RELEASE")
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if release == "" {
				break
			}
			if _, err := os.Stat(release); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Print("Cleanup complete\nRemoved: 1.0KB | Items: 1\n")
		return 0
	case "clean-dry-env":
		if err := expectArgs("clean", "--dry-run"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if target := os.Getenv("MOLE_FAKE_LIST"); target != "" {
			_ = os.WriteFile(target, []byte("# test\nC:\\fake\\x.tmp\n"), 0o644)
		}
		fmt.Printf("MOLE_DRY_RUN=%s\n", os.Getenv("MOLE_DRY_RUN"))
		return 0
	default:
		fmt.Fprintln(os.Stderr, "unknown fake mode", mode)
		return 9
	}
}

// fakeClient builds a Client that runs this test binary as mo.
func fakeClient(t *testing.T, mode string, extraEnv ...string) *Client {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	env := append([]string{"MOLE_FAKE=" + mode}, extraEnv...)
	return &Client{MoPath: exe, ExtraEnv: env}
}
