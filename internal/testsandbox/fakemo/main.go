// Command fakemo is a test-only stand-in for Mole's mo.exe. It never touches
// anything outside BURROW_SANDBOX_ROOT and refuses (exit 99) when that root is
// missing or a target resolves outside it. It records every call's arguments
// and environment to a JSON-lines log.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type dryRunStep struct {
	DryRunOutput string `json:"dryRunOutput"`
	CleanList    string `json:"cleanList"`
	DryRunExit   int    `json:"dryRunExit"`
}

type config struct {
	DryRunSteps     []dryRunStep `json:"dryRunSteps"`
	DryRunOutput    string       `json:"dryRunOutput"`
	CleanList       string       `json:"cleanList"`
	DryRunExit      int          `json:"dryRunExit"`
	HangDryRunMs    int          `json:"hangDryRunMs"`
	RealRunOutput   string       `json:"realRunOutput"`
	RealExit        int          `json:"realExit"`
	HangRealMs      int          `json:"hangRealMs"`
	WaitReleaseFile string       `json:"waitReleaseFile,omitempty"`
	Garbage         bool         `json:"garbage"`
	PidFile         string       `json:"pidFile"`
	RealDelete      []string     `json:"realDelete"`
	RealErrorOut    string       `json:"realErrorOut"`
	UninstallList   string       `json:"uninstallList,omitempty"`
	DryRunCounter   *int         `json:"dryRunCounter,omitempty"` // unused; kept JSON-compatible
}

type logEntry struct {
	Args []string          `json:"args"`
	Env  map[string]string `json:"env"`
	Cwd  string            `json:"cwd"`
	Time string            `json:"time"`
}

func logCall(args []string) {
	path := os.Getenv("FAKEMO_LOG")
	if path == "" {
		return
	}
	e := logEntry{
		Args: append([]string{}, args...),
		Env: map[string]string{
			"MOLE_DRY_RUN":        os.Getenv("MOLE_DRY_RUN"),
			"USERPROFILE":         os.Getenv("USERPROFILE"),
			"BURROW_SANDBOX_ROOT": os.Getenv("BURROW_SANDBOX_ROOT"),
		},
		Time: time.Now().Format(time.RFC3339Nano),
	}
	e.Cwd, _ = os.Getwd()
	data, _ := json.Marshal(e)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}

func loadConfig() config {
	var c config
	path := os.Getenv("FAKEMO_CONFIG")
	if path == "" {
		return c
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	_ = json.Unmarshal(data, &c)
	return c
}

// resolveLink follows symlinks and junctions along every component of p.
func resolveLink(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		for hops := 0; hops < 40; hops++ {
			target, rerr := os.Readlink(next)
			if rerr != nil {
				break
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(next), target)
			}
			next = filepath.Clean(target)
		}
		cur = next
	}
	return filepath.Clean(cur)
}

// resolvesInside reports whether p resolves strictly inside root.
func resolvesInside(root, p string) bool {
	if root == "" || p == "" {
		return false
	}
	rootAbs := resolveLink(root)
	full := resolveLink(p)
	rel, err := filepath.Rel(rootAbs, full)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func defaultDryRun() string {
	return "\x1b[1;35mClean Your Windows\x1b[0m\n\n" +
		"\x1b[33mDry Run Mode\x1b[0m - Preview only, no deletions\n\n" +
		"\x1b[1;35m➤ User essentials\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mTemporary files \x1b[0;33m(3 items, 7.4MB dry)\x1b[0m\n" +
		"\x1b[1;35m➤ Browser caches\x1b[0m\n" +
		"  \x1b[0;33m○ \x1b[0mBrowser cache \x1b[0;33m(1 item, 55.3MB dry)\x1b[0m\n" +
		strings.Repeat("=", 70) + "\n" +
		"\x1b[0;34mDry run complete - no changes made\x1b[0m\n" +
		"Potential space: \x1b[0;32m62.7MB\x1b[0m | Items: 4\n" +
		"Free space: 100.00GB\n"
}

func defaultCleanList() string {
	home := os.Getenv("USERPROFILE")
	return "# Mole Cleanup Preview - 2026-01-02 03:04:05\n" +
		"#\n# How to protect files:\n#\n\n" +
		"# Temporary files\n" +
		filepath.Join(home, "AppData", "Local", "Temp", "a.tmp") + "\n" +
		filepath.Join(home, "AppData", "Local", "Temp", "b.tmp") + "\n\n" +
		"# Browser cache\n" +
		filepath.Join(home, "AppData", "Local", "SampleBrowser", "Cache") + "\n"
}

func sleepMs(ms int) {
	if ms > 0 {
		time.Sleep(time.Duration(ms) * time.Millisecond)
	}
}

func writePID(path string) {
	if path != "" {
		_ = os.WriteFile(path, []byte(fmt.Sprintf("%d", os.Getpid())), 0o644)
	}
}

func main() {
	args := os.Args[1:]
	logCall(args)
	cfg := loadConfig()
	root := os.Getenv("BURROW_SANDBOX_ROOT")

	// uninstall --list [--rescan]: read-only inventory replay (never runs an uninstaller).
	if len(args) >= 2 && args[0] == "uninstall" && args[1] == "--list" {
		onlyList := len(args) == 2 || (len(args) == 3 && args[2] == "--rescan")
		if !onlyList {
			fmt.Fprintf(os.Stderr, "fakemo: unsupported uninstall flags %q\n", args)
			os.Exit(98)
		}
		out := cfg.UninstallList
		if out == "" {
			out = "[]"
		}
		fmt.Print(out)
		return
	}

	if len(args) == 1 && args[0] == "--version" {
		fmt.Println("Mole version 1.48.0")
		fmt.Println("Windows")
		fmt.Println("Install: Other")
		return
	}

	// clean: only the exact allowlisted forms are understood.
	if len(args) == 0 || args[0] != "clean" {
		fmt.Fprintf(os.Stderr, "fakemo: unsupported arguments %q\n", args)
		os.Exit(98)
	}
	dryRun := len(args) == 2 && args[1] == "--dry-run"
	if !dryRun && len(args) != 1 {
		fmt.Fprintf(os.Stderr, "fakemo: unsupported clean flags %q\n", args)
		os.Exit(98)
	}

	if dryRun {
		if root == "" {
			fmt.Fprintln(os.Stderr, "fakemo: BURROW_SANDBOX_ROOT is not set")
			os.Exit(99)
		}
		// Each dry-run call may pick a step from DryRunSteps by sequence number.
		counterPath := os.Getenv("FAKEMO_CONFIG") + ".count"
		count := 0
		if data, err := os.ReadFile(counterPath); err == nil {
			_, _ = fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &count)
		}
		if !resolvesInside(root, counterPath) {
			fmt.Fprintln(os.Stderr, "fakemo: counter path is outside the sandbox")
			os.Exit(99)
		}
		_ = os.WriteFile(counterPath, []byte(fmt.Sprintf("%d", count+1)), 0o644)
		if count < len(cfg.DryRunSteps) {
			step := cfg.DryRunSteps[count]
			if step.DryRunExit != 0 {
				fmt.Fprintln(os.Stderr, cfg.RealErrorOut)
				os.Exit(step.DryRunExit)
			}
			if step.DryRunOutput != "" {
				cfg.DryRunOutput = step.DryRunOutput
			}
			if step.CleanList != "" {
				cfg.CleanList = step.CleanList
			}
		}
		if cfg.HangDryRunMs > 0 {
			writePID(cfg.PidFile)
			sleepMs(cfg.HangDryRunMs)
		}
		if cfg.DryRunExit != 0 {
			fmt.Fprintln(os.Stderr, cfg.RealErrorOut)
			os.Exit(cfg.DryRunExit)
		}
		home := os.Getenv("USERPROFILE")
		listPath := filepath.Join(home, ".config", "mole", "clean-list.txt")
		if !resolvesInside(root, listPath) {
			fmt.Fprintln(os.Stderr, "fakemo: clean-list path is outside the sandbox")
			os.Exit(99)
		}
		if err := os.MkdirAll(filepath.Dir(listPath), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		list := cfg.CleanList
		if list == "" {
			list = defaultCleanList()
		}
		if err := os.WriteFile(listPath, []byte(list), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		out := cfg.DryRunOutput
		if out == "" {
			out = defaultDryRun()
		}
		fmt.Print(out)
		return
	}

	// Real clean: refuses unless the sandbox root is set and every target is
	// inside it. It deletes nothing else.
	if root == "" {
		fmt.Fprintln(os.Stderr, "fakemo: refusing real clean without BURROW_SANDBOX_ROOT")
		os.Exit(99)
	}
	for _, p := range cfg.RealDelete {
		if !resolvesInside(root, p) {
			fmt.Fprintf(os.Stderr, "fakemo: refusing to delete outside sandbox: %s\n", p)
			os.Exit(99)
		}
	}
	if cfg.WaitReleaseFile != "" {
		if !resolvesInside(root, cfg.WaitReleaseFile) {
			fmt.Fprintln(os.Stderr, "fakemo: release path is outside the sandbox")
			os.Exit(99)
		}
		writePID(cfg.PidFile)
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(cfg.WaitReleaseFile); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	} else if cfg.HangRealMs > 0 {
		writePID(cfg.PidFile)
		sleepMs(cfg.HangRealMs)
	}
	if cfg.Garbage {
		fmt.Println("######## random garbage ########")
		os.Exit(cfg.RealExit)
	}
	for _, p := range cfg.RealDelete {
		_ = os.RemoveAll(p)
	}
	if cfg.RealErrorOut != "" {
		fmt.Fprintln(os.Stderr, cfg.RealErrorOut)
	}
	out := cfg.RealRunOutput
	if out == "" {
		out = "\x1b[1;35mClean Your Windows\x1b[0m\n\n" +
			"\x1b[1;35m➤ User essentials\x1b[0m\n" +
			"  \x1b[0;32m✓ \x1b[0mTemporary files \x1b[0;32m(3 items, 7.4MB)\x1b[0m\n" +
			strings.Repeat("=", 70) + "\n" +
			"\x1b[0;34mCleanup complete\x1b[0m\n" +
			"Removed: \x1b[0;32m7.4MB\x1b[0m | Items: 3\n" +
			"Free space: 100.01GB\n"
	}
	fmt.Print(out)
	os.Exit(cfg.RealExit)
}
