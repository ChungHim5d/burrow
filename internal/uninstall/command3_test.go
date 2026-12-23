package uninstall

import (
	"strings"
	"testing"
)

// fakeLong maps 8.3 spellings to long ones; anything else is unchanged.
func fakeLong(m map[string]string) func(string) string {
	return func(p string) string {
		if v, ok := m[strings.ToLower(p)]; ok {
			return v
		}
		return p
	}
}

func TestParseRejectsADSResponseFilesAndPathArgsWithStreams(t *testing.T) {
	exe := `C:\Program Files\App\u.exe`
	bad := []string{
		`"C:\Program Files\App\u.exe:evil.exe"`,
		`"C:\Program Files\App\u.exe:evil.exe" /x`,
		`"` + exe + `" @C:\Users\Test\rsp.txt`,
		`"` + exe + `" "@rsp.txt"`,
		`"` + exe + `" @rsp`,
		`"` + exe + `" /log=C:\Temp\a.txt:stream`,
		`"` + exe + `" C:\x\y.exe:evil.exe`,
	}
	for _, raw := range bad {
		ctx := testCtx(exe, `C:\Program Files\App\u.exe:evil.exe`)
		if cmd, err := ParseUninstallCommand(raw, ctx); err == nil {
			t.Errorf("accepted %q -> %+v", raw, cmd)
		}
	}
	// Drive colons in path-like args stay fine.
	if _, err := ParseUninstallCommand(`"`+exe+`" /D=C:\Program Files\App`, testCtx(exe)); err != nil {
		t.Fatalf("drive-colon arg refused: %v", err)
	}
}

func TestParseRejectsShortNamesAndNewDenyList(t *testing.T) {
	defer SetLongPathNameForTest(fakeLong(map[string]string{
		strings.ToLower(`C:\Program Files\App\RUNDLL~1.EXE`): `C:\Program Files\App\rundll32.exe`,
		strings.ToLower(`C:\Program Files\App\MAVINJ~1.EXE`): `C:\Program Files\App\mavinject.exe`,
		strings.ToLower(`C:\Program Files\App\UNINST~1.EXE`): `C:\Program Files\App\uninstall.exe`,
	}))()
	for _, exe := range []string{
		`C:\Program Files\App\RUNDLL~1.EXE`, // expands to a denied tool
		`C:\Program Files\App\MAVINJ~1.EXE`,
		`C:\Program Files\App\UNKNOW~1.EXE`, // cannot be expanded -> refused
	} {
		if _, err := ParseUninstallCommand(`"`+exe+`"`, testCtx(exe)); err == nil {
			t.Errorf("short name %q accepted", exe)
		}
	}
	ok := `C:\Program Files\App\UNINST~1.EXE`
	if _, err := ParseUninstallCommand(`"`+ok+`"`, testCtx(ok)); err != nil {
		t.Fatalf("expandable harmless short name refused: %v", err)
	}
	for _, name := range []string{"mavinject.exe", "InstallUtil.exe", "RegAsm.exe", "RegSvcs.exe", "MSBuild.exe",
		"ftp.exe", "expand.exe", "extrac32.exe", "replace.exe", "makecab.exe", "esentutl.exe", "pcalua.exe",
		"SyncAppvPublishingServer.exe", "RUNDLL32.EXE", "takeown.exe"} {
		exe := `C:\Program Files\App\` + name
		if _, err := ParseUninstallCommand(`"`+exe+`"`, testCtx(exe)); err == nil ||
			!strings.Contains(err.Error(), "shell or Windows tool") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestInstallLocationNeverWidensToSystemOrBroadRoots(t *testing.T) {
	defer SetLongPathNameForTest(fakeLong(map[string]string{
		strings.ToLower(`C:\TestWin\SYSTEM~1`): `C:\TestWin\System32`,
	}))()
	cases := []struct{ loc, exe string }{
		{`C:\TestWin\System32`, `C:\TestWin\System32\helper.exe`},
		{`C:\TestWin\SYSTEM~1`, `C:\TestWin\System32\helper.exe`},
		{`C:\TestWin`, `C:\TestWin\helper.exe`},
		{`C:\TestWin\SysWOW64`, `C:\TestWin\SysWOW64\helper.exe`},
		{`C:\TestWin\WinSxS\x`, `C:\TestWin\WinSxS\x\helper.exe`},
		{`D:\Users\Test`, `D:\Users\Test\helper.exe`},
		{`D:\Users`, `D:\Users\helper.exe`},
		{`D:\`, `D:\helper.exe`},
	}
	for _, c := range cases {
		ctx := testCtx(c.exe)
		base := ctx.Env
		ctx.Env = func(k string) string {
			if strings.EqualFold(k, "USERPROFILE") {
				return `D:\Users\Test`
			}
			return base(k)
		}
		ctx.InstallLocation = c.loc
		if _, err := ParseUninstallCommand(`"`+c.exe+`"`, ctx); err == nil {
			t.Errorf("InstallLocation %q let %q run", c.loc, c.exe)
		}
	}
	// ProgramData\Microsoft is refused, while ProgramData\Vendor is a normal root.
	pdm := testCtx(`C:\ProgramData\Microsoft\X\helper.exe`)
	pdm.InstallLocation = `C:\ProgramData\Microsoft\X`
	if safeInstallLocation(pdm) != "" {
		t.Fatal("ProgramData\\Microsoft InstallLocation accepted")
	}
	// A normal app folder on another drive still works.
	ok := testCtx(`D:\Games\App\unins.exe`)
	ok.InstallLocation = `D:\Games\App`
	if _, err := ParseUninstallCommand(`"D:\Games\App\unins.exe"`, ok); err != nil {
		t.Fatalf("normal InstallLocation refused: %v", err)
	}
}
