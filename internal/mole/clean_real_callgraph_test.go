package mole

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRealCleanCallGraphHasNoTimerOrKill follows every function reachable
// (by name, conservatively) from the real clean entry points through all
// non-test files of internal/mole and internal/clean, so a kill timer hidden
// behind a helper (time.Sleep then killTree, AfterFunc in another file, ...)
// is caught, not only direct calls in two named files.
func TestRealCleanCallGraphHasNoTimerOrKill(t *testing.T) {
	forbiddenTime := map[string]bool{"Sleep": true, "After": true, "AfterFunc": true, "NewTimer": true, "NewTicker": true, "Tick": true}
	forbiddenCtx := map[string]bool{"WithTimeout": true, "WithDeadline": true, "WithCancel": true, "WithCancelCause": true, "WithTimeoutCause": true, "WithDeadlineCause": true}
	forbiddenName := map[string]bool{"CommandContext": true, "Kill": true, "killTree": true, "KillAll": true, "KillPID": true, "Signal": true, "TerminateProcess": true}
	cases := []struct {
		dir   string
		roots []string
	}{
		{".", []string{"CleanReal"}},
		{"../clean", []string{"ConfirmClean", "executeReal"}},
	}
	for _, c := range cases {
		funcs := map[string][]*ast.FuncDecl{}
		entries, err := os.ReadDir(c.dir)
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		for _, e := range entries {
			n := e.Name()
			if !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, filepath.Join(c.dir, n), nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", n, err)
			}
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					funcs[fd.Name.Name] = append(funcs[fd.Name.Name], fd)
				}
			}
		}
		seen := map[string]bool{}
		queue := append([]string{}, c.roots...)
		for _, r := range c.roots {
			if len(funcs[r]) == 0 {
				t.Fatalf("%s: root %s not found", c.dir, r)
			}
		}
		for len(queue) > 0 {
			name := queue[0]
			queue = queue[1:]
			if seen[name] {
				continue
			}
			seen[name] = true
			for _, fd := range funcs[name] {
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					var callee string
					switch x := n.(type) {
					case *ast.SelectorExpr:
						if id, ok := x.X.(*ast.Ident); ok {
							if id.Name == "time" && forbiddenTime[x.Sel.Name] {
								t.Errorf("%s: %s reaches time.%s on the real clean path", c.dir, name, x.Sel.Name)
							}
							if id.Name == "context" && forbiddenCtx[x.Sel.Name] {
								t.Errorf("%s: %s reaches context.%s on the real clean path", c.dir, name, x.Sel.Name)
							}
						}
						callee = x.Sel.Name
					case *ast.Ident:
						callee = x.Name
					default:
						return true
					}
					if forbiddenName[callee] {
						t.Errorf("%s: %s reaches %s on the real clean path", c.dir, name, callee)
					}
					if len(funcs[callee]) > 0 && !seen[callee] {
						queue = append(queue, callee)
					}
					return true
				})
			}
		}
	}
}
