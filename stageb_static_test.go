package main

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestStageBStaticSafety is the static guard for Stage B (uninstall, leftovers,
// setup files, largest files): no permanent delete calls on these paths, no
// shell/cmd/powershell launches, registry code is read-only, the real Recycle
// wrapper is recycle-only, and bound methods take ids only.
func TestStageBStaticSafety(t *testing.T) {
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	skipDirs := map[string]bool{
		".git": true, "checks": true, "design": true, "design-020": true,
		"design-next": true, "reports": true, "frontend": true, "build": true,
		"history": true, "node_modules": true, "internal/testsandbox": true,
	}
	isStageB := func(rel string) bool {
		switch rel {
		case "app_uninstall.go", "app_setup.go", "app_largest.go",
			"internal/appview/largest.go", "internal/appview/apps_session.go",
			"internal/mole/uninstall.go":
			return true
		}
		return strings.HasPrefix(rel, "internal/uninstall/") ||
			strings.HasPrefix(rel, "internal/setupfiles/") ||
			strings.HasPrefix(rel, "internal/recycle/")
	}

	fset := token.NewFileSet()
	badFlags := []string{"--system", "-System", "--whitelist", "-Whitelist", "--game-media",
		"-GameMedia", "--gpu-shaders", "-GpuShaders", "--debug", "-DebugMode", "-DryRun"}
	execHits := map[string]bool{}
	stageBExec := map[string]int{}
	rescanFiles := map[string]bool{}
	steamFiles := map[string]bool{}
	storeFiles := map[string]bool{}
	shellExecFiles := map[string]bool{}
	selectFiles := map[string]bool{}
	removeCalls := []string{}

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
		if strings.Contains(rel, "testsandbox") {
			return nil
		}
		src, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatal(rerr)
		}
		text := string(src)
		file, perr := parser.ParseFile(fset, path, src, 0)
		if perr != nil {
			t.Fatalf("parse %s: %v", rel, perr)
		}
		if strings.Contains(text, `"--rescan"`) {
			rescanFiles[rel] = true
		}
		if strings.Contains(text, "steam://") {
			steamFiles[rel] = true
		}
		if strings.Contains(text, "ms-settings:") {
			storeFiles[rel] = true
		}
		if strings.Contains(text, "ShellExecuteExW") {
			shellExecFiles[rel] = true
		}
		if strings.Contains(text, `"/select,"`) {
			selectFiles[rel] = true
		}
		if strings.Contains(text, "cmd.exe") || strings.Contains(text, "powershell") || strings.Contains(text, "pwsh") {
			// Existing updater supports scoop .cmd shims; nothing else may name a shell.
			if rel != "internal/update/exec_windows.go" && !strings.Contains(rel, "app_icons") {
				if strings.Contains(text, "exec.Command") {
					t.Errorf("%s: exec with shell text in non-test code", rel)
				}
			}
		}
		if isStageB(rel) {
			for _, bad := range badFlags {
				if strings.Contains(text, `"`+bad+`"`) {
					t.Errorf("%s: forbidden flag literal %q", rel, bad)
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.BasicLit:
				if node.Kind == token.STRING {
					v, uerr := strconv.Unquote(node.Value)
					if uerr == nil {
						if strings.HasPrefix(v, "--") && isStageB(rel) {
							allowed := map[string]bool{"--rescan": true, "--list": true, "--dry-run": true, "--version": true, "--json": true, "--limit": true}
							if !allowed[v] {
								t.Errorf("%s: unexpected flag literal %q in Stage B code", rel, v)
							}
						}
						if v == "cmd.exe" || v == "powershell.exe" || v == "pwsh.exe" {
							// Only the deny-list in command.go may name shells; it never launches them.
							if isStageB(rel) && rel != "internal/uninstall/command.go" {
								t.Errorf("%s: shell literal %q in Stage B code", rel, v)
							}
						}
					}
				}
			case *ast.CallExpr:
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok {
						if id.Name == "os" && (sel.Sel.Name == "Remove" || sel.Sel.Name == "RemoveAll") && isStageB(rel) {
							removeCalls = append(removeCalls, rel+":"+sel.Sel.Name)
						}
						if id.Name == "exec" && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
							exeIdx := 0
							if sel.Sel.Name == "CommandContext" {
								exeIdx = 1
							}
							exe := "<nonliteral>"
							if exeIdx < len(node.Args) {
								if bl, ok := node.Args[exeIdx].(*ast.BasicLit); ok && bl.Kind == token.STRING {
									if v, uerr := strconv.Unquote(bl.Value); uerr == nil {
										exe = v
									}
								}
							}
							execHits[rel+"="+exe] = true
							if isStageB(rel) {
								stageBExec[exe]++
								if rel != "app_largest.go" || exe != "explorer.exe" {
									t.Errorf("%s: exec.Command(%q) is not allowed in Stage B code", rel, exe)
								}
								if sel.Sel.Name == "Command" && len(node.Args) == 2 {
									if bl, ok := node.Args[1].(*ast.BasicLit); ok {
										if v, uerr := strconv.Unquote(bl.Value); uerr == nil && strings.HasPrefix(v, "/select,") {
											t.Errorf("%s: /select must come from explorerSelectArgs (single list arg)", rel)
										}
									}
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
	if len(removeCalls) != 0 {
		t.Fatalf("os.Remove/RemoveAll found in Stage B non-test code: %v", removeCalls)
	}
	if !rescanFiles["internal/mole/uninstall.go"] || len(rescanFiles) != 1 {
		t.Fatalf("--rescan must appear only in internal/mole/uninstall.go: %v", rescanFiles)
	}
	if len(steamFiles) != 1 || !steamFiles["internal/uninstall/command.go"] {
		t.Fatalf("steam:// literal must appear only in command.go: %v", steamFiles)
	}
	if len(storeFiles) != 1 || !storeFiles["internal/uninstall/manager.go"] {
		t.Fatalf("ms-settings: literal must appear only in manager.go: %v", storeFiles)
	}
	if len(shellExecFiles) != 1 || !shellExecFiles["internal/uninstall/launch_windows.go"] {
		t.Fatalf("ShellExecuteExW must appear only in launch_windows.go: %v", shellExecFiles)
	}
	if len(selectFiles) != 1 || !selectFiles["app_largest.go"] {
		t.Fatalf("/select, literal must appear only in app_largest.go: %v", selectFiles)
	}
	if stageBExec["explorer.exe"] != 1 {
		t.Fatalf("Stage B exec calls = %v, want only one explorer.exe /select", stageBExec)
	}

	// Registry code is read-only: no write/delete identifiers at all.
	regSrc, rerr := os.ReadFile(filepath.Join(root, "internal", "uninstall", "registry_windows.go"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, banned := range []string{"SetValue", "DeleteKey", "DeleteValue", "CreateKey", "registry.WRITE", "registry.SET_VALUE"} {
		if strings.Contains(string(regSrc), banned) {
			t.Errorf("registry_windows.go contains write/delete identifier %q", banned)
		}
	}

	// The real Recycle wrapper is recycle-only and never silently nukes.
	recSrc, rerr := os.ReadFile(filepath.Join(root, "internal", "recycle", "shell_windows.go"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	recText := string(recSrc)
	for _, want := range []string{
		"fofAllowUndo", "fofxRecycleOnDelete", "fofNoErrorUI", "fofxEarlyFailure",
		"GetAnyOperationsAborted", "sinkPreDeleteItem", "sinkPostDeleteItem",
		"tsfDeleteRecycleIfPossible", "notePostDelete", "SHQueryRecycleBinW",
		"NukeOnDelete", "MaxCapacity", "NoRecycleFiles", "defaultSafePercent",
		"UnconfirmedError",
	} {
		if !strings.Contains(recText, want) {
			t.Errorf("shell_windows.go must use %s", want)
		}
	}
	if strings.Contains(recText, "fofNoConfirmation") || strings.Contains(recText, "0x00000010") {
		t.Error("shell_windows.go must not set FOF_NOCONFIRMATION")
	}
	if strings.Contains(recText, "fofWantNukeWarning") {
		t.Error("shell_windows.go must not set FOF_WANTNUKEWARNING (a user-answerable nuke prompt)")
	}
	if strings.Contains(recText, "os.Remove") {
		t.Error("shell_windows.go must not call os.Remove/os.RemoveAll")
	}
	if !strings.Contains(recText, "FOF_ALLOWUNDO") || !strings.Contains(recText, "FOFX_RECYCLEONDELETE") ||
		!strings.Contains(recText, "TSF_DELETE_RECYCLE_IF_POSSIBLE") || !strings.Contains(recText, "PostDeleteItem") {
		t.Error("shell_windows.go comments should cite the Microsoft docs")
	}

	// Bound methods take ids only (never paths, commands or flags).
	wantMethods := map[string]string{
		"StartUninstall":             "string",
		"CheckUninstallAgain":        "string",
		"ScanLeftovers":              "string",
		"MoveLeftoversToRecycleBin":  "string,[]string",
		"GetUninstallState":          "",
		"ScanSetupFiles":             "",
		"MoveSetupFilesToRecycleBin": "[]string",
		"LargestFiles":               "",
		"ShowInFolder":               "string",
	}
	gotMethods := map[string]string{}
	for _, name := range []string{"app_uninstall.go", "app_setup.go", "app_largest.go"} {
		f, perr := parser.ParseFile(fset, filepath.Join(root, name), nil, 0)
		if perr != nil {
			t.Fatal(perr)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
				continue
			}
			recv := recvTypeName(fn.Recv.List[0].Type)
			if recv != "App" || !fn.Name.IsExported() {
				continue
			}
			var types []string
			if fn.Type.Params != nil {
				for _, p := range fn.Type.Params.List {
					var b strings.Builder
					_ = printer.Fprint(&b, fset, p.Type)
					ts := b.String()
					for _, n := range p.Names {
						switch n.Name {
						case "appID", "itemID", "itemIDs":
						default:
							t.Errorf("%s.%s has parameter name %q; Stage B methods take ids only", name, fn.Name.Name, n.Name)
						}
						if ts != "string" && ts != "[]string" {
							t.Errorf("%s.%s parameter type %q is not an id type", name, fn.Name.Name, ts)
						}
						types = append(types, ts)
					}
				}
			}
			if strings.Contains(fn.Name.Name, "Delete") || strings.Contains(fn.Name.Name, "Remove") {
				t.Errorf("%s.%s looks like a delete/remove method", name, fn.Name.Name)
			}
			gotMethods[fn.Name.Name] = strings.Join(types, ",")
		}
	}
	for name, want := range wantMethods {
		if got, ok := gotMethods[name]; !ok || got != want {
			t.Errorf("bound method %s(%s) = %q, want %q", name, want, got, want)
		}
	}
	for name := range gotMethods {
		if _, ok := wantMethods[name]; !ok {
			t.Errorf("unexpected exported Stage B bound method %s", name)
		}
	}
	// Sanity: the existing process-launch map still shows only allowed exes.
	for key := range execHits {
		rel := strings.SplitN(key, "=", 2)[0]
		if strings.HasPrefix(rel, "internal/update/") || rel == "app.go" || rel == "app_largest.go" ||
			strings.HasPrefix(rel, "internal/mole/") || strings.HasPrefix(rel, "internal/icons/") {
			continue
		}
		if isStageB(rel) {
			t.Errorf("unexpected exec in Stage B file %s: %s", rel, key)
		}
	}
}

func recvTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return ""
}
