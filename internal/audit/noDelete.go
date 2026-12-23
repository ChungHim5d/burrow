// Package audit holds test-time static safety scanners for Burrow code.
package audit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// permanentDeleteBans lists, per package path, the function names that can
// permanently delete, overwrite or move files behind Burrow's back.
var permanentDeleteBans = map[string]map[string]bool{
	"os": {
		"Remove": true, "RemoveAll": true, "Truncate": true, "Rename": true,
		"WriteFile": true, "Create": true, "OpenFile": true,
	},
	"syscall": {
		"Unlink": true, "Rmdir": true, "DeleteFile": true, "RemoveDirectory": true,
		"MoveFileEx": true, "MoveFile": true, "Rename": true,
	},
	"golang.org/x/sys/windows": {
		"DeleteFile": true, "RemoveDirectory": true, "MoveFileEx": true,
		"MoveFile": true, "ReplaceFile": true,
	},
	"golang.org/x/sys/unix": {
		"Unlink": true, "Unlinkat": true, "Remove": true, "Rmdir": true,
		"Rename": true, "Renameat": true,
	},
}

// deleteAllowlist is Burrow's short list of permanent-delete-shaped calls:
// only atomic temp-file clean-up and writes to Burrow's own state files
// (settings, caches, markers, kept list, whitelist temp/backup, update state,
// its own empty temp check folder and its own icon cache folder on Reset).
// Keyed by slash relative file -> function -> call -> allowed count.
var deleteAllowlist = map[string]map[string]map[string]int{
	"app.go": {
		"LogFrontend": {"os.OpenFile": 1}, // BURROW_LOG_FILE only when set
	},
	"app_update.go": {
		"validateAfterUpdate": {"os.Remove": 1}, // its own MkdirTemp check folder
	},
	"internal/appview/apps_session.go": {
		"saveCache": {"os.Rename": 1, "os.WriteFile": 1}, // temp -> app list cache
	},
	"internal/appview/disk_hub.go": {
		"saveCache": {"os.Rename": 1, "os.WriteFile": 1}, // temp -> disk cache
	},
	"internal/clean/manager.go": {
		"writeMarker":    {"os.Rename": 1, "os.Remove": 1, "os.WriteFile": 1}, // temp -> clean-run marker
		"AckInterrupted": {"os.Remove": 1},                                    // acknowledge removes marker
	},
	"internal/icons/icons.go": {
		"writeCache": {"os.Rename": 1, "os.Remove": 1, "os.WriteFile": 1}, // temp -> PNG cache
	},
	"internal/settings/settings.go": {
		"Save":  {"os.Rename": 1, "os.WriteFile": 1}, // temp -> settings.json
		"Reset": {"os.RemoveAll": 1},                 // its own icons folder when Reset
	},
	"internal/uninstall/manager.go": {
		"writeMarker": {"os.Rename": 1, "os.WriteFile": 1}, // temp -> uninstall marker
	},
	"internal/update/check.go": {
		"saveState": {"os.Rename": 1, "os.WriteFile": 1}, // temp -> update-check state
	},
	"internal/update/exec_windows.go": {
		"runHidden": {"shell-exec(cmd.exe)": 1}, // scoop .cmd shims only
	},
	"internal/whitelist/whitelist.go": {
		"writeAtomicBytes": {"os.Remove": 4, "os.Rename": 1, "os.OpenFile": 1},  // temp cleanup + temp -> whitelist
		"pruneBackups":     {"os.Remove": 1},                                    // old whitelist backups
		"Restore":          {"os.Remove": 1},                                    // removes a whitelist file Burrow created
		"backup":           {"os.WriteFile": 1},                                 // backup copy of the whitelist
		"writeKept":        {"os.Rename": 1, "os.Remove": 1, "os.WriteFile": 1}, // temp -> kept.json
	},
}

type observed struct {
	file string
	fn   string
	call string
}

// ScanNoPermanentDelete scans every non-test Go file in every Burrow package
// (except the test-support folder) and returns one message per banned call not
// covered by the allowlist. It understands renamed imports and dot imports.
func ScanNoPermanentDelete(root string) []string {
	skipDirs := map[string]bool{
		".git": true, "checks": true, "design": true, "design-020": true,
		"design-next": true, "reports": true, "frontend": true, "build": true,
		"history": true, "node_modules": true, "internal/testsandbox": true,
	}
	var hits []observed
	fset := token.NewFileSet()
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDirs[rel] || (strings.HasPrefix(d.Name(), ".") && d.Name() != ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		// Screenshot/test hooks compiled only with the burrowtest build tag are
		// never part of the release binary.
		if strings.Contains(string(src), "//go:build burrowtest") {
			return nil
		}
		file, perr := parser.ParseFile(fset, path, src, 0)
		if perr != nil {
			hits = append(hits, observed{file: rel, fn: "<parse>", call: perr.Error()})
			return nil
		}
		imports := map[string]string{} // local name -> import path
		dotImports := map[string]bool{}
		for _, imp := range file.Imports {
			p, uerr := strconv.Unquote(imp.Path.Value)
			if uerr != nil {
				continue
			}
			if _, watched := permanentDeleteBans[p]; !watched {
				continue
			}
			local := p
			if i := strings.LastIndex(p, "/"); i >= 0 {
				local = p[i+1:]
			}
			if imp.Name != nil {
				local = imp.Name.Name
			}
			if local == "." {
				dotImports[p] = true
				continue
			}
			if local == "_" {
				continue
			}
			imports[local] = p
		}
		dotHas := func(names ...string) bool {
			for p := range dotImports {
				for _, n := range names {
					if permanentDeleteBans[p][n] {
						return true
					}
				}
			}
			return false
		}
		checkBody := func(fnName string, node ast.Node) {
			if node == nil {
				return
			}
			ast.Inspect(node, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					id, ok := x.X.(*ast.Ident)
					if !ok {
						return true
					}
					p, ok := imports[id.Name]
					if !ok {
						return true
					}
					if permanentDeleteBans[p][x.Sel.Name] {
						hits = append(hits, observed{file: rel, fn: fnName, call: p + "." + x.Sel.Name})
					}
				case *ast.CallExpr:
					// Dot import: a bare call to a banned function.
					if id, ok := x.Fun.(*ast.Ident); ok {
						for p := range dotImports {
							if permanentDeleteBans[p][id.Name] {
								hits = append(hits, observed{file: rel, fn: fnName, call: "dot(" + p + ")." + id.Name})
							}
						}
						if id.Name == "Command" || id.Name == "CommandContext" {
							checkExecShell(&hits, rel, fnName, x)
						}
					}
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok {
							if id.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
								checkExecShell(&hits, rel, fnName, x)
							}
						}
						// Dynamic DLL procedure lookup for a delete/move API.
						switch sel.Sel.Name {
						case "NewProc", "MustFindProc", "MustFind", "FindProc", "GetProcAddress":
							for _, a := range x.Args {
								if s, ok := literalString(a); ok && isDeleteProcName(s) {
									hits = append(hits, observed{file: rel, fn: fnName, call: "proc(" + s + ")"})
								}
							}
						}
					}
					// os.OpenFile / windows.CreateFile with truncate flag.
					if _, ok := x.Fun.(*ast.Ident); ok && dotHas("OpenFile", "CreateFile") {
						checkTruncateFlags(&hits, rel, fnName, x)
					}
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
						if id, ok := sel.X.(*ast.Ident); ok {
							if p, ok := imports[id.Name]; ok && (sel.Sel.Name == "OpenFile" || sel.Sel.Name == "CreateFile" ||
								(p == "os" && sel.Sel.Name == "OpenFile")) {
								checkTruncateFlags(&hits, rel, fnName, x)
							}
						}
					}
				case *ast.Ident:
					// Dot-imported O_TRUNC / TRUNCATE_EXISTING constant usage.
					if (x.Name == "O_TRUNC" && dotHas("OpenFile")) || (x.Name == "TRUNCATE_EXISTING" && dotHas("CreateFile")) {
						hits = append(hits, observed{file: rel, fn: fnName, call: "dot-truncate(" + x.Name + ")"})
					}
				}
				return true
			})
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				checkBody(d.Name.Name, d.Body)
			case *ast.GenDecl:
				// Package-level variables/functions cannot be allowlisted.
				for _, spec := range d.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for _, v := range vs.Values {
							checkBody("<package>", v)
						}
					}
				}
			}
		}
		return nil
	})
	var out []string
	used := map[string]int{}
	for _, h := range hits {
		if strings.HasPrefix(h.call, "dot(") {
			out = append(out, fmt.Sprintf("%s:%s calls %s", h.file, h.fn, h.call))
			continue
		}
		key := h.file + "|" + h.fn + "|" + h.call
		allowed := 0
		if byFn, ok := deleteAllowlist[h.file]; ok {
			if byCall, ok := byFn[h.fn]; ok {
				allowed = byCall[h.call]
			}
		}
		used[key]++
		if used[key] > allowed {
			out = append(out, fmt.Sprintf("%s:%s calls %s (allowed %d)", h.file, h.fn, h.call, allowed))
		}
	}
	// A config default of os.Remove/open etc in map literal values is still a
	// call site; package-level map entries are strings, not selectors.
	sort.Strings(out)
	return out
}

var deleteProcPrefixes = []string{
	"deletefile", "movefile", "removedirectory", "setfileinformationbyhandle",
	"ntsetinformationfile", "ntcreatefile", "zwdeletefile", "zwsetinformationfile",
}

func isDeleteProcName(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	for _, p := range deleteProcPrefixes {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}

func literalString(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
	case *ast.CallExpr:
		// []byte("DeleteFileW") / syscall.BytePtrFromString("...")
		for _, a := range v.Args {
			if s, ok := literalString(a); ok {
				return s, true
			}
		}
	}
	return "", false
}

func checkTruncateFlags(hits *[]observed, rel, fn string, call *ast.CallExpr) {
	for _, a := range call.Args {
		ast.Inspect(a, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "O_TRUNC" || sel.Sel.Name == "TRUNCATE_EXISTING") {
				*hits = append(*hits, observed{file: rel, fn: fn, call: "truncate-flag(" + sel.Sel.Name + ")"})
			}
			if id, ok := n.(*ast.Ident); ok && (id.Name == "O_TRUNC" || id.Name == "TRUNCATE_EXISTING") {
				// Only report bare identifiers when not part of a selector (selector handled above).
				*hits = append(*hits, observed{file: rel, fn: fn, call: "truncate-flag(" + id.Name + ")"})
			}
			return true
		})
	}
}

func checkExecShell(hits *[]observed, rel, fn string, call *ast.CallExpr) {
	for _, a := range call.Args {
		if s, ok := literalString(a); ok {
			l := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), ".exe"))
			if l == "cmd" || l == "powershell" || l == "pwsh" {
				*hits = append(*hits, observed{file: rel, fn: fn, call: "shell-exec(" + strings.TrimSpace(s) + ")"})
			}
		}
	}
}
