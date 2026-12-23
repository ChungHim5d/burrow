package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestMoArgumentsAreAllowlisted is the static guard for non-test Go code: any
// call naming "clean" may only use the exact argument lists ["clean"] or
// ["clean", "--dry-run"], forbidden clean flags never appear, and direct
// exec.Command/CommandContext executables are an allowlist.
func TestMoArgumentsAreAllowlisted(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	skipDirs := map[string]bool{
		".git": true, "checks": true, "design": true, "design-020": true,
		"design-next": true, "reports": true, "frontend": true, "build": true,
		"history": true, "node_modules": true, "internal/testsandbox": true,
	}
	forbiddenFlags := []string{
		"--system", "-System", "--whitelist", "-Whitelist", "--game-media",
		"-GameMedia", "--gpu-shaders", "-GpuShaders", "--debug", "-DebugMode",
		"-DryRun", "--help",
	}
	allowedDashFlags := map[string]bool{
		"--dry-run": true, "--version": true, "--json": true, "--list": true,
		"--limit": true, "--watch": true, "--interval=2s": true, "--interval=": true,
		"--rescan": true, // read-only with uninstall --list (Mole bin/uninstall.ps1:66,1339)
	}
	allowedExe := map[string]bool{
		"explorer.exe": true, "taskkill": true, "cmd.exe": true,
	}
	cleanCalls := 0
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDirs[rel] || strings.HasPrefix(d.Name(), ".") && d.Name() != "." {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// Belt and braces: test-support fake code is excluded by path above.
		if strings.Contains(rel, "testsandbox") {
			return nil
		}
		file, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			t.Fatalf("parse %s: %v", rel, perr)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.BasicLit:
				if node.Kind != token.STRING {
					return true
				}
				val, uerr := strconv.Unquote(node.Value)
				if uerr != nil {
					return true
				}
				for _, f := range forbiddenFlags {
					if val == f || strings.HasPrefix(val, f+" ") {
						t.Errorf("%s: forbidden mo flag literal %q", rel, val)
					}
				}
				if strings.HasPrefix(val, "--") && !allowedDashFlags[val] {
					t.Errorf("%s: unexpected flag literal %q", rel, val)
				}
				if strings.Contains(val, "clean ") && strings.Contains(val, "--") {
					t.Errorf("%s: joined clean command string %q", rel, val)
				}
			case *ast.CompositeLit:
				var lits []string
				for _, elt := range node.Elts {
					if bl, ok := elt.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if v, uerr := strconv.Unquote(bl.Value); uerr == nil {
							lits = append(lits, v)
						}
					}
				}
				checkCleanSeq(t, rel, lits)
			case *ast.CallExpr:
				var lits []string
				for _, arg := range node.Args {
					if bl, ok := arg.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if v, uerr := strconv.Unquote(bl.Value); uerr == nil {
							lits = append(lits, v)
						}
					}
				}
				if checkCleanSeq(t, rel, lits) {
					cleanCalls++
				}
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "exec" &&
						(sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
						exeIdx := 0
						if sel.Sel.Name == "CommandContext" {
							exeIdx = 1
						}
						if exeIdx < len(node.Args) {
							if bl, ok := node.Args[exeIdx].(*ast.BasicLit); ok && bl.Kind == token.STRING {
								if v, uerr := strconv.Unquote(bl.Value); uerr == nil && !allowedExe[v] {
									t.Errorf("%s: exec of disallowed executable %q", rel, v)
								}
							}
						}
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleanCalls == 0 {
		t.Fatal("no clean command call found; the allowlist test is not looking at the code")
	}
}

// checkCleanSeq enforces: after the last literal "clean", the only literals
// allowed are none or exactly "--dry-run".
func checkCleanSeq(t *testing.T, rel string, lits []string) bool {
	t.Helper()
	last := -1
	for i, v := range lits {
		if v == "clean" {
			last = i
		}
	}
	if last < 0 {
		return false
	}
	rest := lits[last+1:]
	if len(rest) == 0 || (len(rest) == 1 && rest[0] == "--dry-run") {
		return true
	}
	t.Errorf("%s: clean called with disallowed arguments %q", rel, rest)
	return false
}
