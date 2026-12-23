package mole

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// TestRealCleanStartPathHasNoDeadlineOrTimer is a structural guard: the real
// clean start path must not create the process with a deadline/cancel context
// or arm any timer/kill hook. (Runtime tests hold a fake mo past 2 s too.)
func TestRealCleanStartPathHasNoDeadlineOrTimer(t *testing.T) {
	forbiddenCalls := map[string]bool{
		"CommandContext": true,
		"WithTimeout":    true, "WithDeadline": true, "WithCancel": true, "WithCancelCause": true,
		"After": true, "AfterFunc": true, "NewTimer": true, "NewTicker": true,
		"killTree": true, "Kill": true,
	}
	for _, file := range []string{"clean_real.go", "manager.go"} {
		path := "clean_real.go"
		if file == "manager.go" {
			path = "../clean/manager.go"
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if fn.Sel.Name == "After" && file == "manager.go" {
					// Allow time comparison now.After(...); only time.After matters
					// and is checked below.
					if id, ok := fn.X.(*ast.Ident); ok && id.Name == "time" {
						t.Errorf("%s: forbidden call time.After in the real clean start path", file)
					}
					return true
				}
				if forbiddenCalls[fn.Sel.Name] {
					t.Errorf("%s: forbidden call %s in the real clean start path", file, fn.Sel.Name)
				}
			case *ast.Ident:
				if forbiddenCalls[fn.Name] && !(fn.Name == "After" && file == "manager.go") {
					t.Errorf("%s: forbidden call %s in the real clean start path", file, fn.Name)
				}
			}
			// The real clean process is created with exec.Command(path, "clean"),
			// never through a context-aware constructor.
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "exec" && sel.Sel.Name == "Command" {
					if len(call.Args) != 2 {
						t.Errorf("%s: exec.Command with %d args, want path and \"clean\"", file, len(call.Args))
					} else if bl, ok := call.Args[1].(*ast.BasicLit); !ok || bl.Kind != token.STRING {
						t.Errorf("%s: exec.Command second argument must be the literal \"clean\"", file)
					} else if v, _ := strconv.Unquote(bl.Value); v != "clean" {
						t.Errorf("%s: exec.Command second argument = %q, want \"clean\"", file, v)
					}
				}
			}
			return true
		})
	}
	// manager.go must not arm timers either.
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "../clean/manager.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "time" &&
				(sel.Sel.Name == "After" || sel.Sel.Name == "AfterFunc" || sel.Sel.Name == "NewTimer" || sel.Sel.Name == "NewTicker") {
				t.Errorf("manager.go arms a timer: time.%s", sel.Sel.Name)
			}
		}
		return true
	})
}
