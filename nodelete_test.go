package main

import (
	"os"
	"path/filepath"
	"testing"

	"Burrow/internal/audit"
)

// TestNoPermanentDeleteCalls scans every non-test Go file in every Burrow
// package (excluding the test-support folder). Renamed imports, dot imports,
// DeleteFile, Unlink, MoveFileEx and os.Rename/os.Remove/os.RemoveAll are all
// caught; only internal/testsandbox.deleteAllowlist (Burrow's own temp and
// state files) is exempt.
func TestNoPermanentDeleteCalls(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if hits := audit.ScanNoPermanentDelete(root); len(hits) > 0 {
		t.Fatalf("permanent delete/move calls found:\n  %v", hits)
	}
}

func TestNoPermanentDeleteScannerCatchesVariants(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, src string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", `package main
import (
	o "os"
	"golang.org/x/sys/windows"
	. "syscall"
)
func a() { _ = o.RemoveAll("x") }
func b() { _ = windows.DeleteFile(nil) }
func c() { _ = Unlink("x") }
func d() { _ = windows.MoveFileEx(nil, nil, 0) }
func e() { _ = o.Rename("a", "b") }
`)
	write("internal/zap/zap.go", `package zap
import "os"
func Wipe() { _ = os.Remove("x") }
`)
	hits := audit.ScanNoPermanentDelete(dir)
	want := []string{"os.RemoveAll", "windows.DeleteFile", "dot(syscall).Unlink", "windows.MoveFileEx", "os.Rename", "os.Remove"}
	joined := ""
	for _, h := range hits {
		joined += h + "\n"
	}
	for _, w := range want {
		if !contains(joined, w) {
			t.Errorf("scanner missed %s in:\n%s", w, joined)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
