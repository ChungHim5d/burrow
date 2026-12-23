package uninstall

import (
	"reflect"
	"strings"
	"testing"
)

func existsSet(paths ...string) func(string) bool {
	m := map[string]bool{}
	for _, p := range paths {
		m[strings.ToLower(p)] = true
	}
	return func(p string) bool { return m[strings.ToLower(p)] }
}

func testCtx(existing ...string) CommandContext {
	return CommandContext{
		Env: func(k string) string {
			switch strings.ToUpper(k) {
			case "SYSTEMROOT":
				return `C:\TestWin`
			case "PROGRAMFILES":
				return `C:\Program Files`
			}
			return ""
		},
		WindowsDir:  `C:\TestWin`,
		FileExists:  existsSet(append(existing, `C:\TestWin\System32\msiexec.exe`)...),
		IsFixedPath: func(p string) bool { return driveAbsRe.MatchString(p) },
	}
}

func TestParseUninstallCommandAcceptedForms(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		exe  string
		args []string
	}{
		{"quoted with spaces", `"C:\Program Files\My App\uninstall.exe" /mode=normal "arg with space"`,
			`C:\Program Files\My App\uninstall.exe`, []string{"/mode=normal", "arg with space"}},
		{"quoted no args", `"C:\Program Files\My App\uninstall.exe"`,
			`C:\Program Files\My App\uninstall.exe`, nil},
		{"unquoted with spaces", `C:\Program Files\My App\uninstall.exe /allusers`,
			`C:\Program Files\My App\uninstall.exe`, []string{"/allusers"}},
		{"unquoted whole exe", `C:\Program Files\My App\uninstall.exe`,
			`C:\Program Files\My App\uninstall.exe`, nil},
		{"msi /I form", `MsiExec.exe /I{ABC-DEF}`, `C:\TestWin\System32\msiexec.exe`, []string{"/I{ABC-DEF}"}},
		{"msi /X form", `MsiExec.exe /X{ABC-DEF} /L*v "C:\Program Files\log file.txt"`,
			`C:\TestWin\System32\msiexec.exe`, []string{"/X{ABC-DEF}", "/L*v", `C:\Program Files\log file.txt`}},
		{"quoted msi", `"C:\TestWin\System32\msiexec.exe" /X{123}`, `C:\TestWin\System32\msiexec.exe`, []string{"/X{123}"}},
		{"quoted bare msiexec", `"MsiExec.exe" /I{9}`, `C:\TestWin\System32\msiexec.exe`, []string{"/I{9}"}},
		{"env expanded", `%ProgramFiles%\Foo\uninst.exe /s`, `C:\Program Files\Foo\uninst.exe`, []string{"/s"}},
		{"unicode path", `"C:\Program Files\音乐 应用\卸载.exe" --go`, `C:\Program Files\音乐 应用\卸载.exe`, []string{"--go"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var extra []string
			for _, p := range []string{c.exe, `C:\Program Files\My App\uninstall.exe`, `C:\Program Files\Foo\uninst.exe`, `C:\Program Files\音乐 应用\卸载.exe`} {
				extra = append(extra, p)
			}
			cmd, err := ParseUninstallCommand(c.raw, testCtx(extra...))
			if err != nil {
				t.Fatalf("ParseUninstallCommand(%q): %v", c.raw, err)
			}
			if !strings.EqualFold(cmd.Exe, c.exe) {
				t.Fatalf("exe = %q, want %q", cmd.Exe, c.exe)
			}
			if !reflect.DeepEqual(cmd.Args, c.args) {
				t.Fatalf("args = %#v, want %#v", cmd.Args, c.args)
			}
		})
	}
}

func TestParseUninstallCommandRejections(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		ctx  CommandContext
		want string
	}{
		{"empty", `  `, testCtx(), "empty"},
		{"ampersand", `"C:\App\un.exe" & calc`, testCtx(`C:\App\un.exe`), "shell features"},
		{"pipe", `"C:\App\un.exe" | more`, testCtx(`C:\App\un.exe`), "shell features"},
		{"semicolon", `"C:\App\un.exe"; echo x`, testCtx(`C:\App\un.exe`), "shell features"},
		{"redirect", `"C:\App\un.exe" > out.txt`, testCtx(`C:\App\un.exe`), "shell features"},
		{"caret", `"C:\App\un.exe" ^x`, testCtx(`C:\App\un.exe`), "shell features"},
		{"newline", "\"C:\\App\\un.exe\"\r\n/x", testCtx(`C:\App\un.exe`), "shell features"},
		{"backtick", "\"C:\\App\\un.exe\" `x`", testCtx(`C:\App\un.exe`), "shell features"},
		{"unbalanced quote", `"C:\App\un.exe /x`, testCtx(`C:\App\un.exe`), "quote"},
		{"unbalanced arg quote", `"C:\App\un.exe" /x "oops`, testCtx(`C:\App\un.exe`), "quote"},
		{"unc", `\\server\share\un.exe`, testCtx(`\\server\share\un.exe`), "uninstall"},
		{"relative", `uninstall.exe /x`, testCtx(`uninstall.exe`), "local fixed drive"},
		{"missing exe", `"C:\App\gone.exe" /x`, testCtx(`C:\App\un.exe`), "could not find"},
		{"cmd shell", `C:\TestWin\System32\cmd.exe /c del`, testCtx(`C:\TestWin\System32\cmd.exe`), "shell"},
		{"powershell", `C:\TestWin\System32\WindowsPowerShell\v1.0\powershell.exe -c x`, testCtx(`C:\TestWin\System32\WindowsPowerShell\v1.0\powershell.exe`), "shell"},
		{"bat not exe", `"C:\App\setup.bat"`, testCtx(`C:\App\setup.bat`), "not an .exe"},
		{"msi quiet", `MsiExec.exe /X{1} /qn`, testCtx(), "silently"},
		{"msi passive", `MsiExec.exe /X{1} /passive`, testCtx(), "silently"},
		{"missing env", `%NoSuchVar%\un.exe`, testCtx(`C:\App\un.exe`), "expand"},
		{"env injects shell", `%Bad%\un.exe`, CommandContext{
			Env:        func(k string) string { return `C:\App & calc` },
			WindowsDir: `C:\TestWin`, FileExists: existsSet(`C:\App & calc\un.exe`), IsFixedPath: func(string) bool { return true },
		}, "shell features"},
		{"not fixed drive", `"C:\App\un.exe"`, CommandContext{
			Env: func(string) string { return "" }, WindowsDir: `C:\TestWin`,
			FileExists: existsSet(`C:\App\un.exe`), IsFixedPath: func(string) bool { return false },
		}, "fixed drive"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseUninstallCommand(c.raw, c.ctx)
			if err == nil {
				t.Fatalf("expected error for %q", c.raw)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(c.want)) {
				t.Fatalf("err = %q, want contains %q", err.Error(), c.want)
			}
		})
	}
}

func TestQuoteArgsRoundTrip(t *testing.T) {
	cases := [][]string{
		{},
		{"/x"},
		{"/I{ABC}", "arg with space"},
		{`tail\`, `a"b`, `C:\Program Files\App\`, `\\server\share`},
		{"", "two  spaces", "tab\there", "comma,here", "音 乐"},
	}
	for _, args := range cases {
		q := QuoteArgs(args)
		back, err := tokenizeWindowsArgs(q)
		if err != nil {
			t.Fatalf("tokenize(%q): %v", q, err)
		}
		if len(args) == 0 && len(back) == 0 {
			continue
		}
		if !reflect.DeepEqual(back, args) {
			t.Fatalf("roundtrip %#v -> %q -> %#v", args, q, back)
		}
	}
}

func TestDetectSteamAndRegistryIDs(t *testing.T) {
	if u, ok := DetectSteam("Steam App 123", `"C:\Steam\steam.exe" steam://uninstall/123`); !ok || u != "steam://uninstall/123" {
		t.Fatalf("steam command = %q %v", u, ok)
	}
	if u, ok := DetectSteam("Steam App 456", ``); !ok || u != "steam://uninstall/456" {
		t.Fatalf("steam key = %q %v", u, ok)
	}
	if _, ok := DetectSteam("Other", `"C:\App\un.exe" /x`); ok {
		t.Fatal("normal app must not be Steam")
	}
	if u, ok := DetectSteam("Other", `steam://uninstall/789`); !ok || u != "steam://uninstall/789" {
		t.Fatalf("steam url = %q %v", u, ok)
	}

	key := rootHKLM64 + `\App`
	if got, ok := ParseRegistryID("registry:" + key); !ok || got != key {
		t.Fatalf("ParseRegistryID = %q %v", got, ok)
	}
	for _, bad := range []string{"name:App", "package:Foo", "registry:HKEY_CLASSES_ROOT\\x", "registry:" + rootHKLM64, "registry:" + rootHKLM64 + `\`} {
		if _, ok := ParseRegistryID(bad); ok {
			t.Fatalf("ParseRegistryID(%q) should fail", bad)
		}
	}
}

func TestEntryGoneRules(t *testing.T) {
	if !(Entry{Exists: false}).Gone() {
		t.Fatal("missing key must be gone")
	}
	if !(Entry{Exists: true, DisplayName: ""}).Gone() {
		t.Fatal("empty DisplayName must be gone")
	}
	if !(Entry{Exists: true, DisplayName: "A"}).Gone() {
		t.Fatal("no uninstall strings must be gone")
	}
	if (Entry{Exists: true, DisplayName: "A", QuietUninstall: "x"}).Gone() {
		t.Fatal("quiet-only entry is still listed")
	}
}
