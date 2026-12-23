package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each case plants one banned pattern in a temp tree and expects the scanner
// to report it. These were gaps found by the checker's mutation runs.
func TestScannerCatchesGaps(t *testing.T) {
	cases := []struct {
		name, rel, src, want string
	}{
		{"aliased os/exec shell", "a.go", `package main
import e "os/exec"
func f() { _ = e.Command("pwsh", "-c", "x") }
`, "shell-exec(pwsh)"},
		{"aliased os/exec non-literal name", "a.go", `package main
import e "os/exec"
func f(p string) { _ = e.CommandContext(nil, p) }
`, "exec(<non-literal>)"},
		{"non-literal exec name", "a.go", `package main
import "os/exec"
func f(p string) { _ = exec.Command(p, "x") }
`, "exec(<non-literal>)"},
		{"robocopy", "a.go", `package main
import "os/exec"
func f() { _ = exec.Command("robocopy.exe", "a", "b", "/MIR") }
`, "shell-exec(robocopy.exe)"},
		{"reg delete", "a.go", `package main
import "os/exec"
func f() { _ = exec.Command("C:\\Windows\\System32\\reg.exe", "delete", "HKCU\\x") }
`, "shell-exec("},
		{"burrowtest build tag file", "hook.go", `//go:build burrowtest

package main
import "os"
func f() { _ = os.Remove("x") }
`, "hook.go:f calls os.Remove"},
		{"build tag inside a comment", "c.go", `package main
// see //go:build burrowtest
import "os"
func f() { _ = os.RemoveAll("x") }
`, "c.go:f calls os.RemoveAll"},
		{"other build tag", "w.go", `//go:build ignore

package main
import "os"
func f() { _ = os.Rename("a", "b") }
`, "w.go:f calls os.Rename"},
		{"File.Truncate method", "a.go", `package main
import "os"
func f(fh *os.File) { _ = fh.Truncate(0) }
`, "method.Truncate"},
		{"ioutil.WriteFile", "a.go", `package main
import "io/ioutil"
func f() { _ = ioutil.WriteFile("x", nil, 0o644) }
`, "io/ioutil.WriteFile"},
		{"SHFileOperationW", "a.go", `package main
import "syscall"
var p = syscall.NewLazyDLL("shell32.dll").NewProc("SHFileOperationW")
`, "proc(SHFileOperationW)"},
		{"SHFileOperation via MustFindProc", "a.go", `package main
import "syscall"
func f() { _ = syscall.MustLoadDLL("shell32.dll").MustFindProc("SHFileOperation") }
`, "proc(SHFileOperation)"},
		{"non-literal proc name", "a.go", `package main
import "syscall"
func f(n string) { _ = syscall.NewLazyDLL("kernel32.dll").NewProc(n) }
`, "proc(<non-literal>)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, c.rel)
			if err := os.WriteFile(p, []byte(c.src), 0o644); err != nil {
				t.Fatal(err)
			}
			hits := strings.Join(ScanNoPermanentDelete(dir), "\n")
			if !strings.Contains(hits, c.want) {
				t.Fatalf("scanner missed %q; got:\n%s", c.want, hits)
			}
		})
	}
}

// Literal, harmless commands and procs stay quiet.
func TestScannerQuietOnSafeCode(t *testing.T) {
	dir := t.TempDir()
	src := `package main
import (
	"os/exec"
	"syscall"
	"strings"
)
var p = syscall.NewLazyDLL("kernel32.dll").NewProc("GetLogicalDrives")
func f() { _ = exec.Command("explorer.exe", "/select,", "x") }
func g() { var b strings.Builder; b.Reset() }
`
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if hits := ScanNoPermanentDelete(dir); len(hits) > 0 {
		t.Fatalf("unexpected hits: %v", hits)
	}
}
