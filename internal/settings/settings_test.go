package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultsAndNormalize(t *testing.T) {
	d := Default("c:")
	if d.Theme != ThemeSystem || !d.Glass || d.Start != StartStatus || d.DefaultDrive != "C" || !d.DailyCheck || d.MolePath != "" {
		t.Fatalf("defaults = %+v", d)
	}
	if NormalizeLetter("d") != "D" || NormalizeLetter(" e: ") != "E" || NormalizeLetter("DD") != "" || NormalizeLetter("1") != "" {
		t.Fatal("NormalizeLetter failed")
	}
	if Default("").DefaultDrive != "" {
		t.Fatal("empty windows drive should stay empty")
	}
}

func TestLoadFallsBackPerField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	// Valid theme, glass wrong type, old "last" start, valid lowercase drive,
	// dailyCheck wrong type, future/unknown fields.
	data := `{"theme":"dark","glass":"yes","start":"settings","defaultDrive":"d:","dailyCheck":1,"molePath":123,"lastPage":"settings","future":{"x":1}}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Load(path, "C")
	if s.Theme != ThemeDark {
		t.Errorf("theme = %q, want dark", s.Theme)
	}
	if !s.Glass {
		t.Error("invalid glass should keep default true")
	}
	if s.Start != StartStatus {
		t.Errorf("invalid start = %q, want status default", s.Start)
	}
	if s.DefaultDrive != "D" {
		t.Errorf("defaultDrive = %q, want D", s.DefaultDrive)
	}
	if !s.DailyCheck {
		t.Error("invalid dailyCheck should keep default true")
	}
	if s.MolePath != "" {
		t.Errorf("invalid molePath = %q, want empty", s.MolePath)
	}
	if s.LastPage != "" {
		t.Errorf("settings must never be stored as lastPage, got %q", s.LastPage)
	}

	// Each field can be valid on its own while its neighbours are broken.
	if err := os.WriteFile(path, []byte(`{"theme":"purple","glass":false,"start":"history","defaultDrive":"??","dailyCheck":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s = Load(path, "C")
	if s.Theme != ThemeSystem || s.Glass || s.Start != StartHistory || s.DefaultDrive != "C" || s.DailyCheck {
		t.Fatalf("per-field result = %+v", s)
	}

	for _, raw := range []string{`{not json`, `[]`, `"text"`, `null`, ``} {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got := Load(path, "C")
		if got != Default("C") {
			t.Errorf("broken %q = %+v, want defaults", raw, got)
		}
	}
	if got := Load(filepath.Join(dir, "missing.json"), "D"); got != Default("D") {
		t.Errorf("missing file = %+v", got)
	}
	if got := Load("", "D"); got != Default("D") {
		t.Errorf("empty path = %+v", got)
	}
}

func TestLoadNullFieldsKeepDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	// Every field null: nothing may turn a default off or empty.
	if err := os.WriteFile(path, []byte(`{"theme":null,"glass":null,"start":null,"defaultDrive":null,"dailyCheck":null,"molePath":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Load(path, "C"); got != Default("C") {
		t.Fatalf("all-null = %+v, want defaults", got)
	}
	// dailyCheck null alone must stay true (on), not become false (off).
	if err := os.WriteFile(path, []byte(`{"dailyCheck":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Load(path, "C"); !got.DailyCheck || got != Default("C") {
		t.Fatalf("dailyCheck null = %+v, want dailyCheck true and defaults", got)
	}
	// Non-boolean values for dailyCheck also keep the default.
	for _, raw := range []string{`{"dailyCheck":""}`, `{"dailyCheck":"false"}`, `{"dailyCheck":0}`, `{"dailyCheck":[]}`} {
		if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Load(path, "C"); !got.DailyCheck {
			t.Fatalf("%s = %+v, want dailyCheck default true", raw, got)
		}
	}
}

func TestSaveRoundTripAtomicAndResetIcons(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Burrow", "settings.json")
	want := Settings{Theme: ThemeLight, Glass: false, Start: StartDisk, DefaultDrive: "D", DailyCheck: false, MolePath: `C:\tools\mo.exe`}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("temp file left behind: %v", err)
	}
	if got := Load(path, "C"); got != want {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}

	// Reset removes only the icon cache folder when present.
	local := t.TempDir()
	icons := filepath.Join(local, "Burrow", "icons")
	sibling := filepath.Join(local, "Burrow", "other")
	if err := os.MkdirAll(icons, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sibling, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(icons, "a.ico"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	reset, err := Reset(path, "C", icons)
	if err != nil {
		t.Fatal(err)
	}
	if reset != Default("C") {
		t.Fatalf("reset = %+v", reset)
	}
	if got := Load(path, "C"); got != Default("C") {
		t.Fatalf("saved reset = %+v", got)
	}
	if _, err := os.Stat(icons); !os.IsNotExist(err) {
		t.Fatal("icon cache folder should be removed")
	}
	if _, err := os.Stat(sibling); err != nil {
		t.Fatal("sibling folder must be kept")
	}
	// Missing icons folder is fine.
	if _, err := Reset(path, "D", ""); err != nil {
		t.Fatal(err)
	}
}

func TestValidateKeepsInvalidFieldsAndMolePath(t *testing.T) {
	cur := Settings{Theme: ThemeDark, Glass: true, Start: StartClean, DefaultDrive: "C", DailyCheck: true, MolePath: `D:\mo.exe`}
	in := Settings{Theme: "neon", Glass: false, Start: "settings", DefaultDrive: "e:", DailyCheck: false, MolePath: `C:\evil.exe`, LastPage: "history"}
	out := Validate(in, cur, "C")
	if out.Theme != ThemeDark || out.Start != StartClean {
		t.Fatalf("invalid fields should keep current: %+v", out)
	}
	if out.Glass || out.DailyCheck {
		t.Fatalf("booleans should apply: %+v", out)
	}
	if out.DefaultDrive != "E" {
		t.Fatalf("defaultDrive = %q", out.DefaultDrive)
	}
	if out.MolePath != cur.MolePath {
		t.Fatalf("MolePath must come only from ChooseMoleLocation, got %q", out.MolePath)
	}
	if out.LastPage != cur.LastPage {
		t.Fatalf("LastPage must come only from SetLastPage, got %q", out.LastPage)
	}
	// A broken drive field keeps the current one.
	out = Validate(Settings{Theme: ThemeLight, Start: StartStatus, DefaultDrive: "??"}, cur, "C")
	if out.DefaultDrive != "C" || out.Theme != ThemeLight {
		t.Fatalf("validate = %+v", out)
	}
	if strings.Contains(out.MolePath, "evil") {
		t.Fatal("input MolePath leaked")
	}
}

func TestStartLastAndLastPage(t *testing.T) {
	if !ValidStart(StartLast) || !ValidStart("last") {
		t.Fatal("last should be a valid start page")
	}
	if ValidStart("settings") || ValidStart("lastpage") {
		t.Fatal("settings/unknown must not be valid start pages")
	}
	for _, p := range []string{"status", "clean", "disk", "apps", "history"} {
		if !ValidPage(p) {
			t.Errorf("ValidPage(%q) = false", p)
		}
	}
	for _, p := range []string{"settings", "last", "", "future"} {
		if ValidPage(p) {
			t.Errorf("ValidPage(%q) = true, want false", p)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"start":"last","lastPage":"clean"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := Load(path, "C")
	if got.Start != StartLast || got.LastPage != "clean" {
		t.Fatalf("loaded = %+v", got)
	}
	// An invalid lastPage falls back to empty while start stays valid.
	if err := os.WriteFile(path, []byte(`{"start":"last","lastPage":"settings"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got = Load(path, "C")
	if got.Start != StartLast || got.LastPage != "" {
		t.Fatalf("invalid lastPage loaded = %+v", got)
	}
	// Start "last" can be saved and Validate keeps the current LastPage.
	cur := Settings{Theme: ThemeSystem, Glass: true, Start: StartLast, DefaultDrive: "C", DailyCheck: true, LastPage: "apps"}
	out := Validate(Settings{Start: StartLast, LastPage: "history", Theme: ThemeSystem, Glass: true, DefaultDrive: "C", DailyCheck: true}, cur, "C")
	if out.Start != StartLast || out.LastPage != "apps" {
		t.Fatalf("validate = %+v", out)
	}
}
