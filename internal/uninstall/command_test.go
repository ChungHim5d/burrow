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
			case "PROGRAMFILES(X86)":
				return `C:\Program Files (x86)`
			case "PROGRAMW6432":
				return `C:\Program Files`
			case "PROGRAMDATA":
				return `C:\ProgramData`
			case "LOCALAPPDATA":
				return `C:\Users\Test\AppData\Local`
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
		{"msi /I form", `MsiExec.exe /I{12345678-1234-1234-1234-1234567890AB}`, `C:\TestWin\System32\msiexec.exe`, []string{"/I{12345678-1234-1234-1234-1234567890AB}"}},
		{"msi /x lowercase form", `MsiExec.exe /x{ABCDEF01-2345-6789-ABCD-EF0123456789}`, `C:\TestWin\System32\msiexec.exe`, []string{"/x{ABCDEF01-2345-6789-ABCD-EF0123456789}"}},
		{"quoted msi", `"C:\TestWin\System32\msiexec.exe" /X{ABCDEF01-2345-6789-ABCD-EF0123456789}`, `C:\TestWin\System32\msiexec.exe`, []string{"/X{ABCDEF01-2345-6789-ABCD-EF0123456789}"}},
		{"quoted bare msiexec", `"MsiExec.exe" /I{00000000-0000-0000-0000-000000000001}`, `C:\TestWin\System32\msiexec.exe`, []string{"/I{00000000-0000-0000-0000-000000000001}"}},
		{"env expanded", `%ProgramFiles%\Foo\uninst.exe /allusers`, `C:\Program Files\Foo\uninst.exe`, []string{"/allusers"}},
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
		{"msi quiet", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /qn`, testCtx(), "Windows Installer"},
		{"msi passive", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /passive`, testCtx(), "Windows Installer"},
		{"msi glued qn", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB}}/qn`, testCtx(), "Windows Installer"},
		{"msi q", `MsiExec.exe /q /X{12345678-1234-1234-1234-1234567890AB}`, testCtx(), "Windows Installer"},
		{"msi qn plus", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /qn+`, testCtx(), "Windows Installer"},
		{"msi qb minus", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /qb-`, testCtx(), "Windows Installer"},
		{"msi qr", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /qr`, testCtx(), "Windows Installer"},
		{"msi quiet long", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /quiet`, testCtx(), "Windows Installer"},
		{"msi extra switch", `MsiExec.exe /X{12345678-1234-1234-1234-1234567890AB} /L*v log.txt`, testCtx(), "Windows Installer"},
		{"msi two args", `MsiExec.exe /I {12345678-1234-1234-1234-1234567890AB}`, testCtx(), "Windows Installer"},
		{"msi no args", `MsiExec.exe`, testCtx(), "Windows Installer"},
		{"msi bad guid", `MsiExec.exe /X{ABC-DEF}`, testCtx(), "Windows Installer"},
		{"non-msi slash S", `"C:\Program Files\Foo\uninst.exe" /S`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi SILENT", `"C:\Program Files\Foo\uninst.exe" /SILENT`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi VERYSILENT", `"C:\Program Files\Foo\uninst.exe" /VERYSILENT`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi quiet", `"C:\Program Files\Foo\uninst.exe" --quiet`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi q", `"C:\Program Files\Foo\uninst.exe" /q`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi qn plus", `"C:\Program Files\Foo\uninst.exe" /qn+`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi dash s", `"C:\Program Files\Foo\uninst.exe" -s`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi silent dashdash", `"C:\Program Files\Foo\uninst.exe" --silent`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi norestart", `"C:\Program Files\Foo\uninst.exe" /norestart`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"non-msi glued quiet", `"C:\Program Files\Foo\uninst.exe" x}/quiet`, testCtx(`C:\Program Files\Foo\uninst.exe`), "silent"},
		{"rundll32 absolute", `"C:\Program Files\Tools\rundll32.exe" foo.dll,Uninstall`, testCtx(`C:\Program Files\Tools\rundll32.exe`), "shell"},
		{"reg absolute", `"C:\Program Files\Tools\reg.exe" delete HKCU\X`, testCtx(`C:\Program Files\Tools\reg.exe`), "shell"},
		{"regsvr32 absolute", `"C:\Program Files\Tools\regsvr32.exe" /u x.dll`, testCtx(`C:\Program Files\Tools\regsvr32.exe`), "shell"},
		{"curl absolute", `"C:\Program Files\Tools\curl.exe" http://x`, testCtx(`C:\Program Files\Tools\curl.exe`), "shell"},
		{"certutil absolute", `"C:\Program Files\Tools\certutil.exe" -urlcache`, testCtx(`C:\Program Files\Tools\certutil.exe`), "shell"},
		{"bitsadmin absolute", `"C:\Program Files\Tools\bitsadmin.exe" /transfer x`, testCtx(`C:\Program Files\Tools\bitsadmin.exe`), "shell"},
		{"wmic absolute", `"C:\Program Files\Tools\wmic.exe" process call create x`, testCtx(`C:\Program Files\Tools\wmic.exe`), "shell"},
		{"schtasks absolute", `"C:\Program Files\Tools\schtasks.exe" /run`, testCtx(`C:\Program Files\Tools\schtasks.exe`), "shell"},
		{"sc absolute", `"C:\Program Files\Tools\sc.exe" delete x`, testCtx(`C:\Program Files\Tools\sc.exe`), "shell"},
		{"net absolute", `"C:\Program Files\Tools\net.exe" stop x`, testCtx(`C:\Program Files\Tools\net.exe`), "shell"},
		{"mshta absolute", `"C:\Program Files\Tools\mshta.exe" x.hta`, testCtx(`C:\Program Files\Tools\mshta.exe`), "shell"},
		{"not in allowed location", `"C:\Temp\un.exe"`, CommandContext{Env: testCtx().Env, WindowsDir: `C:\TestWin`, FileExists: existsSet(`C:\Temp\un.exe`), IsFixedPath: func(string) bool { return true }}, "standard program folder"},
		{"system32 tool not msiexec", `"C:\TestWin\System32\foo.exe" /x`, testCtx(`C:\TestWin\System32\foo.exe`), "standard program folder"},
		{"outside windows msiexec", `"C:\Other\msiexec.exe" /X{12345678-1234-1234-1234-1234567890AB}`, CommandContext{Env: testCtx().Env, WindowsDir: `C:\TestWin`, FileExists: existsSet(`C:\Other\msiexec.exe`), IsFixedPath: func(string) bool { return true }}, "Windows Installer"},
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

func TestParseUninstallAllowedLocations(t *testing.T) {
	cases := []string{
		`C:\Program Files\Vendor\App\uninst.exe`,
		`C:\Program Files (x86)\Vendor\App\uninst.exe`,
		`C:\ProgramData\Vendor\App\uninst.exe`,
		`C:\Users\Test\AppData\Local\Programs\App\uninst.exe`,
		`C:\Users\Test\AppData\Local\Vendor\App\uninst.exe`,
		`C:\TestWin\Installer\{guid}\uninst.exe`,
	}
	c := testCtx(cases...)
	c.Env = func(k string) string {
		switch strings.ToUpper(k) {
		case "PROGRAMFILES", "PROGRAMW6432":
			return `C:\Program Files`
		case "PROGRAMFILES(X86)":
			return `C:\Program Files (x86)`
		case "PROGRAMDATA":
			return `C:\ProgramData`
		case "LOCALAPPDATA":
			return `C:\Users\Test\AppData\Local`
		}
		return ""
	}
	c.WindowsDir = `C:\TestWin`
	c.FileExists = existsSet(cases...)
	for _, p := range cases {
		if _, err := ParseUninstallCommand(`"`+p+`" /uninstall`, c); err != nil {
			t.Errorf("allowed location %q refused: %v", p, err)
		}
	}
	loc := `D:\Apps\My App`
	exe := `D:\Apps\My App\bin\uninst.exe`
	c2 := CommandContext{
		Env: func(string) string { return "" }, WindowsDir: `C:\TestWin`,
		InstallLocation: loc, FileExists: existsSet(exe), IsFixedPath: func(string) bool { return true },
	}
	if _, err := ParseUninstallCommand(`"`+exe+`" /x`, c2); err != nil {
		t.Fatalf("install location exe refused: %v", err)
	}
}
