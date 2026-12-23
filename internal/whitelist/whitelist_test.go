package whitelist

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"Burrow/internal/testsandbox"
)

func newStore(t *testing.T, sb *testsandbox.Sandbox) *Store {
	t.Helper()
	home := sb.Home
	s := &Store{
		File:         filepath.Join(home, ".config", "mole", "whitelist.txt"),
		BackupDir:    filepath.Join(sb.AppData, "Burrow", "backups"),
		KeptPath:     filepath.Join(sb.AppData, "Burrow", "kept.json"),
		Now:          func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
		ValidateOpts: ValidateOptions{FixedDrive: func(letter string) bool { return letter == "C" }},
		Guard:        sb.Guard,
	}
	return s
}

func cPath(parts ...string) string {
	return `C:\` + strings.Join(parts, `\`)
}

func TestAddAndUndoPreservesUserLinesAndEncoding(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)
	userContent := "\xEF\xBB\xBF# my own note\r\n" +
		`C:\Keep\My File.txt` + "\r\n" +
		"\r\n" +
		`C:\Users\演示\AppData\Local\Temp` + "\r\n"
	if err := sb.WriteFile(s.File, []byte(userContent), 0o644); err != nil {
		t.Fatal(err)
	}
	line := cPath("Users", "demo", "AppData", "Local", "Sample", "Cache")
	res, err := s.AddKept([]string{line})
	if err != nil {
		t.Fatalf("AddKept: %v", err)
	}
	if len(res.Added) != 1 || res.Added[0] != line || res.Backup == "" {
		t.Fatalf("add result = %+v", res)
	}
	data, err := sb.ReadFile(s.File)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("UTF-8 BOM was not preserved")
	}
	body := string(data[3:])
	if !strings.Contains(body, "# my own note\r\n") || !strings.Contains(body, "\r\n"+line+"\r\n") {
		t.Fatalf("written file = %q", body)
	}
	if strings.Contains(strings.ReplaceAll(body, "\r\n", ""), "\n") {
		t.Fatal("CRLF line endings were not preserved")
	}
	// Backup holds the exact original bytes.
	bdata, err := sb.ReadFile(filepath.Join(s.BackupDir, res.Backup))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bdata, []byte(userContent)) {
		t.Fatal("backup does not match the original bytes")
	}
	entries, err := s.RecordKept(res.Added, res.AddedIndexes, "Sample Cache", "p1", res.Backup)
	if err != nil {
		t.Fatalf("RecordKept: %v", err)
	}
	if len(entries) != 1 || entries[0].Line != line || entries[0].Backup != res.Backup {
		t.Fatalf("kept entries = %+v", entries)
	}
	list, err := s.ListKept()
	if err != nil {
		t.Fatalf("ListKept: %v", err)
	}
	if !strings.Contains(list.Note, "built into Mole") {
		t.Fatalf("built-in note = %q", list.Note)
	}
	var added, inFile int
	for _, e := range list.Entries {
		switch e.Source {
		case "Added by Burrow":
			added++
			if !e.CanUndo {
				t.Fatalf("added entry not undoable: %+v", e)
			}
		case "In the file":
			inFile++
			if e.CanUndo {
				t.Fatalf("in-file entry must be read-only: %+v", e)
			}
		}
	}
	if added != 1 || inFile != 2 {
		t.Fatalf("list entries added=%d inFile=%d: %+v", added, inFile, list.Entries)
	}

	// User edit between add and undo: a new line is preserved.
	edited := string(data) + `C:\After\Edit.txt` + "\r\n"
	if err := sb.WriteFile(s.File, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	undo, err := s.UndoLine(line, res.AddedIndexes[0])
	if err != nil || !undo.Removed || undo.Backup == "" {
		t.Fatalf("UndoLine: %+v %v", undo, err)
	}
	after, _ := sb.ReadFile(s.File)
	if strings.Contains(string(after), line) {
		t.Fatal("added line still present after undo")
	}
	if !strings.Contains(string(after), `C:\After\Edit.txt`) || !strings.Contains(string(after), `C:\Keep\My File.txt`) || !strings.Contains(string(after), "# my own note") {
		t.Fatalf("undo changed other lines: %q", after)
	}
	// Backups accumulate and are pruned to MaxBackups.
	for i := 0; i < 14; i++ {
		s.Now = func() time.Time { return time.Date(2026, 12, 23, 10, 0, i, 0, time.UTC) }
		if _, err := s.AddKept([]string{cPath("Users", "demo", fmtInt(i))}); err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	names, err := s.BackupNames()
	if err != nil {
		t.Fatal(err)
	}
	if len(names) > MaxBackups {
		t.Fatalf("backups = %d, want <= %d", len(names), MaxBackups)
	}
}

func fmtInt(i int) string { return string(rune('a' + i)) }

func TestUndoGoneAndUserEdits(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)
	line := cPath("Users", "demo", "x")
	res, err := s.AddKept([]string{line})
	if err != nil {
		t.Fatal(err)
	}
	if !res.CreatedFile {
		t.Fatal("new file should be marked created")
	}
	data, _ := sb.ReadFile(s.File)
	if !bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("new file should be UTF-8 with BOM")
	}
	// User edits the line between add and undo: undo must leave the edit alone.
	if err := sb.WriteFile(s.File, []byte(strings.ReplaceAll(string(data), line, line+"-changed")), 0o644); err != nil {
		t.Fatal(err)
	}
	undo, err := s.UndoLine(line, res.AddedIndexes[0])
	if err != nil || undo.Removed {
		t.Fatalf("undo of edited line = %+v %v, want gone", undo, err)
	}
	after, _ := sb.ReadFile(s.File)
	if !strings.Contains(string(after), line+"-changed") {
		t.Fatal("undo touched the user's edit")
	}
	// Old entry is shown as not undoable.
	s.Now = time.Now
	if _, err := s.RecordKept([]string{line}, []int{res.AddedIndexes[0]}, "x", "p", res.Backup); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListKept()
	if len(list.Entries) == 0 || list.Entries[0].CanUndo || !strings.Contains(list.Entries[0].Note, "no longer in the file") {
		t.Fatalf("list after edit = %+v", list.Entries)
	}
}

func TestLFWithoutBOMAndUTF16Preserved(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)
	line := cPath("a", "b")

	// LF, no BOM.
	if err := sb.WriteFile(s.File, []byte("# c\nC:\\x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKept([]string{line}); err != nil {
		t.Fatal(err)
	}
	data, _ := sb.ReadFile(s.File)
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("BOM was added to an LF file without BOM")
	}
	if strings.Contains(string(data), "\r\n") || !strings.Contains(string(data), "# c\nC:\\x\n"+line+"\n") {
		t.Fatalf("LF file after add = %q", data)
	}

	// UTF-16 LE with BOM.
	if err := sb.Remove(s.File); err != nil {
		t.Fatal(err)
	}
	orig := Document{Encoding: UTF16LE, EOL: "\r\n", TrailingNewline: true,
		Lines: []string{"# 注释", `C:\保留`, "C:\\keep"}, Exists: true}
	origBytes := orig.Encode()
	if err := sb.WriteFile(s.File, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKept([]string{cPath("用户", "space dir")}); err != nil {
		t.Fatal(err)
	}
	data, _ = sb.ReadFile(s.File)
	if !bytes.HasPrefix(data, []byte{0xFF, 0xFE}) {
		t.Fatal("UTF-16LE BOM was not preserved")
	}
	dec, err := DecodeDocument(data)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Encoding != UTF16LE || dec.EOL != "\r\n" || len(dec.Lines) != 4 || dec.Lines[3] != cPath("用户", "space dir") {
		t.Fatalf("decoded UTF-16 doc = %+v", dec)
	}
}

func TestNoTrailingNewlineAndDuplicates(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)
	if err := sb.WriteFile(s.File, []byte("# c\nC:\\Existing\\Path\nC:\\existing\\path\\"), 0o644); err != nil {
		t.Fatal(err)
	}
	line := cPath("existing", "PATH")
	res, err := s.AddKept([]string{line})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 0 || len(res.AlreadyPresent) != 1 || res.Backup != "" {
		t.Fatalf("duplicate result = %+v", res)
	}
	data, _ := sb.ReadFile(s.File)
	if strings.Count(strings.ToLower(string(data)), `c:\existing\path`) != 2 {
		t.Fatalf("duplicate line was added: %q", data)
	}
	// New line after a file with no trailing newline gets a line break first.
	if err := sb.WriteFile(s.File, []byte("C:\\one"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = s.AddKept([]string{cPath("two")})
	if err != nil || len(res.Added) != 1 {
		t.Fatalf("add to no-newline file: %+v %v", res, err)
	}
	data, _ = sb.ReadFile(s.File)
	if string(data) != "C:\\one\r\n"+cPath("two")+"\r\n" {
		t.Fatalf("no-newline append = %q", data)
	}
}

func TestReadOnlyHugeAndCorruptFilesRefused(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)

	// Read-only file.
	orig := "C:\\user\\line\n"
	if err := sb.WriteFile(s.File, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.File, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.File, 0o644) })
	if _, err := s.AddKept([]string{cPath("new")}); !errors.Is(err, WriteBlocked) {
		t.Fatalf("read-only add err = %v, want WriteBlocked", err)
	}
	if data, _ := sb.ReadFile(s.File); string(data) != orig {
		t.Fatalf("read-only file changed: %q", data)
	}
	_ = os.Chmod(s.File, 0o644)

	// Huge file.
	big := make([]byte, MaxFileBytes+10)
	for i := range big {
		big[i] = '#'
	}
	if err := sb.WriteFile(s.File, big, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKept([]string{cPath("new")}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("huge file err = %v", err)
	}
	if data, _ := sb.ReadFile(s.File); len(data) != len(big) {
		t.Fatal("huge file was modified")
	}
	if _, err := s.UndoLine("x", -1); err == nil {
		t.Fatal("undo on huge file should be refused")
	}
	// ListKept warns instead of rewriting.
	list, err := s.ListKept()
	if err != nil || list.Warning == "" {
		t.Fatalf("list huge = %+v %v", list, err)
	}

	// Corrupt bytes (invalid UTF-8).
	corrupt := []byte{0x43, 0x3A, 0x5C, 0xFF, 0xFE, 0x80, 0x0A}
	if err := sb.WriteFile(s.File, corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKept([]string{cPath("new")}); err == nil || !strings.Contains(err.Error(), "can't be read safely") {
		t.Fatalf("corrupt file err = %v", err)
	}
	if data, _ := sb.ReadFile(s.File); !bytes.Equal(data, corrupt) {
		t.Fatal("corrupt file was modified")
	}
}

func TestValidatePathRules(t *testing.T) {
	opts := ValidateOptions{
		FixedDrive: func(letter string) bool { return letter == "C" },
		Resolve: func(p string) (string, error) {
			if strings.Contains(strings.ToLower(p), "link-to-e") {
				return `E:\Elsewhere\x`, nil
			}
			return p, nil
		},
	}
	ok := []string{
		`C:\Users\demo\AppData\Local\Temp`,
		`C:\Users\演示\My Cache\文件.tmp`,
		`C:\` + strings.Repeat(`longfolder\`, 30) + `file.txt`,
		`c:\lowercase\path`,
	}
	for _, p := range ok {
		if err := ValidatePath(p, opts); err != nil {
			t.Errorf("ValidatePath(%q) = %v, want ok", p, err)
		}
	}
	bad := []string{
		"", "relative\\path", `C:relative`, `\rooted`, `\\server\share\x`, `\\?\C:\x`,
		`D:\other drive`, `E:\usb or network`, `C:\`, `C:\\`,
		`C:\wild\*`, `C:\wild\?`, `C:\wild\[abc]`, "C:\\wild\\`x",
		`C:\bad\..\escape`, `C:\bad\.`, `C:\bad\name.`, `C:\bad\name `, `C:\bad:stream`,
		`C:\bad<NUL>`, `C:\link-to-e\secret`, `C:\bad/ slash`, "C:\\tab\there",
	}
	for _, p := range bad {
		if err := ValidatePath(p, opts); err == nil {
			t.Errorf("ValidatePath(%q) accepted, want rejection", p)
		}
	}
	if !strings.Contains(ValidatePath(`C:\wild\*`, opts).Error(), "wildcard") {
		t.Error("wildcard rejection should say wildcard")
	}
}

func TestJunctionPathAcceptedOnSameFixedDriveAndEscapeRefused(t *testing.T) {
	sb := testsandbox.New(t)
	target := filepath.Join(sb.Root, "real")
	link := filepath.Join(sb.Root, "link")
	if err := sb.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd", "/c", "mklink", "/J", link, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v %s", err, out)
	}
	opts := ValidateOptions{FixedDrive: func(letter string) bool { return letter == "C" }}
	p := filepath.Join(link, "cache")
	resolved, err := DefaultResolve(p)
	if err != nil {
		t.Fatalf("DefaultResolve: %v", err)
	}
	wantResolved := filepath.Join(target, "cache")
	if !strings.EqualFold(resolved, wantResolved) {
		t.Fatalf("DefaultResolve(%q) = %q, want %q", p, resolved, wantResolved)
	}
	// Any reparse point in the path is refused: the resolved spelling differs
	// from the given path, so Burrow never writes a junction alias.
	if err := ValidatePath(filepath.Clean(p), opts); err == nil || !strings.Contains(err.Error(), "link or junction") {
		t.Fatalf("junction path err = %v, want link or junction refusal", err)
	}
	// A resolver that lands on another (non-fixed) drive is refused.
	escOpts := opts
	escOpts.Resolve = func(string) (string, error) { return `E:\somewhere`, nil }
	if err := ValidatePath(cPath("Users", "demo", "link"), escOpts); err == nil || !strings.Contains(err.Error(), "another drive") {
		t.Fatalf("link escape err = %v, want another drive", err)
	}
}

func TestRestoreAfterFailedVerification(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)
	orig := []byte("# keep\nC:\\mine\n")
	if err := sb.WriteFile(s.File, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := s.AddKept([]string{cPath("x", "y")})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(res); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	data, _ := sb.ReadFile(s.File)
	if !bytes.Equal(data, orig) {
		t.Fatalf("restore = %q, want original %q", data, orig)
	}
	// Restore after creating a new file removes it.
	_ = sb.Remove(s.File)
	created, err := s.AddKept([]string{cPath("x", "y")})
	if err != nil || !created.CreatedFile {
		t.Fatalf("create add: %+v %v", created, err)
	}
	if err := s.Restore(created); err != nil {
		t.Fatalf("Restore created: %v", err)
	}
	if _, err := os.Stat(s.File); !os.IsNotExist(err) {
		t.Fatal("newly created whitelist should be removed on restore")
	}
}

func TestBroadPathsRefused(t *testing.T) {
	opts := ValidateOptions{
		FixedDrive:  func(letter string) bool { return letter == "C" },
		ProfileRoot: `C:\Profiles\me`,
	}
	bad := []string{
		`C:\Users`, `C:\Users\demo`, `C:\Users\Other User`, `c:\users\demo`,
		`C:\Windows`, `C:\Windows\System32`, `C:\Windows\SysWOW64`, `C:\Windows\Temp`,
		`C:\Program Files`, `C:\Program Files\Common Files`, `C:\Program Files (x86)`,
		`C:\Program Files (x86)\WindowsApps`, `C:\ProgramData`, `C:\ProgramData\Microsoft`,
		`C:\Profiles\me`, `c:\profiles\me\\`,
	}
	for _, p := range bad {
		p = strings.TrimRight(p, `\`)
		err := ValidatePath(p, opts)
		if err == nil || !strings.Contains(err.Error(), "too broad") {
			t.Errorf("ValidatePath(%q) = %v, want too broad refusal", p, err)
		}
	}
	good := []string{
		`C:\Users\demo\AppData\Local\Temp`,
		`C:\ProgramData\SomeApp\Cache`,
		`C:\Program Files\SomeApp\Cache\file.tmp`,
		`C:\Profiles\me\AppData\Local\Cache`,
		`C:\Projects\keep-me`,
	}
	for _, p := range good {
		if err := ValidatePath(p, opts); err != nil {
			t.Errorf("ValidatePath(%q) = %v, want ok", p, err)
		}
	}
	// The current user's profile root from the environment is refused too.
	home := os.Getenv("USERPROFILE")
	if home != "" {
		if err := ValidatePath(home, ValidateOptions{FixedDrive: func(string) bool { return true }}); err == nil || !strings.Contains(err.Error(), "too broad") {
			t.Errorf("current profile root %q: err = %v, want too broad", home, err)
		}
	}
}

func TestDuplicateLinesAddAndUndo(t *testing.T) {
	sb := testsandbox.New(t)
	s := newStore(t, sb)
	p := cPath("Users", "demo", "Cache")
	// The user's own line is already in the file (exact text).
	orig := []byte("\xEF\xBB\xBF# mine\r\n" + p + "\r\n")
	if err := sb.WriteFile(s.File, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := s.AddKept([]string{p})
	if err != nil {
		t.Fatalf("AddKept duplicate: %v", err)
	}
	if len(res.Added) != 0 || len(res.AlreadyPresent) != 1 || res.Backup != "" || len(res.AddedIndexes) != 0 {
		t.Fatalf("duplicate add result = %+v", res)
	}
	if data, _ := sb.ReadFile(s.File); !bytes.Equal(data, orig) {
		t.Fatalf("file changed by duplicate add: %q", data)
	}

	// Burrow adds a new line; the user later appends the identical line.
	line := cPath("Users", "demo", "Other")
	res2, err := s.AddKept([]string{line})
	if err != nil || len(res2.Added) != 1 || len(res2.AddedIndexes) != 1 {
		t.Fatalf("add: %+v %v", res2, err)
	}
	data, _ := sb.ReadFile(s.File)
	userDup := append(append([]byte{}, data...), []byte(line+"\r\n")...)
	if err := sb.WriteFile(s.File, userDup, 0o644); err != nil {
		t.Fatal(err)
	}
	undo, err := s.UndoLine(line, res2.AddedIndexes[0])
	if err != nil || !undo.Removed {
		t.Fatalf("undo with duplicate: %+v %v", undo, err)
	}
	after, _ := sb.ReadFile(s.File)
	if strings.Count(string(after), line) != 1 {
		t.Fatalf("after undo of duplicate = %q, want exactly the user's copy", after)
	}
	// Burrow's earlier copy was removed; the user's appended copy stays last.
	if !strings.HasSuffix(string(after), line+"\r\n") {
		t.Fatalf("remaining line should be the user's appended copy: %q", after)
	}

	// Ambiguous duplicates with a stale expected index: refuse, change nothing.
	if err := sb.WriteFile(s.File, []byte("C:\\a\\b\r\nC:\\a\\b\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := sb.ReadFile(s.File)
	if _, err := s.UndoLine(`C:\a\b`, 5); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Fatalf("ambiguous undo err = %v", err)
	}
	if now, _ := sb.ReadFile(s.File); !bytes.Equal(now, before) {
		t.Fatal("ambiguous undo changed the file")
	}
}

func TestShortNamesNormalisedBeforeValidation(t *testing.T) {
	long := map[string]string{
		`C:\PROGRA~1\Vendor`:         `C:\Program Files\Vendor`,
		`C:\WINDOW~1`:                `C:\Windows`,
		`C:\USERS~1\other`:           `C:\Users\other`,
		`C:\PROGRA~1\Vendor\App\sub`: `C:\Program Files\Vendor\App\sub`,
		`C:\Data\LONGFO~1\x`:         `C:\Data\Long folder name\x`,
	}
	opts := ValidateOptions{
		FixedDrive:  func(string) bool { return true },
		Resolve:     func(p string) (string, error) { return p, nil },
		ProfileRoot: `C:\Users\me`,
		LongPath: func(p string) (string, error) {
			if l, ok := long[p]; ok {
				return l, nil
			}
			return p, nil
		},
	}
	for _, p := range []string{`C:\PROGRA~1\Vendor`, `C:\WINDOW~1`, `C:\USERS~1\other`} {
		if err := ValidatePath(p, opts); err == nil || !strings.Contains(err.Error(), "too broad") {
			t.Errorf("ValidatePath(%q) = %v, want too broad", p, err)
		}
	}
	for _, p := range []string{`C:\PROGRA~1\Vendor\App\sub`, `C:\Data\LONGFO~1\x`} {
		if err := ValidatePath(p, opts); err == nil || !strings.Contains(err.Error(), "short (8.3) name") {
			t.Errorf("ValidatePath(%q) = %v, want short-name refusal", p, err)
		}
	}
	if err := ValidatePath(`C:\Data\Long folder name\x`, opts); err != nil {
		t.Errorf("long spelling refused: %v", err)
	}
	// The real expander (read-only) on this machine, when short names exist.
	if l, _ := DefaultLongPath(`C:\PROGRA~1`); strings.EqualFold(l, `C:\Program Files`) {
		if err := ValidatePath(`C:\PROGRA~1\x`, ValidateOptions{FixedDrive: func(string) bool { return true }}); err == nil || !strings.Contains(err.Error(), "too broad") {
			t.Errorf("real C:\\PROGRA~1\\x = %v, want too broad", err)
		}
	} else {
		t.Logf("no 8.3 name for C:\\Program Files here (%q); real check skipped", l)
	}
	if l, err := DefaultLongPath(`c:\does-not-exist-burrow\x`); err != nil || !strings.EqualFold(l, `c:\does-not-exist-burrow\x`) {
		t.Errorf("missing path changed: %q %v", l, err)
	}
}
