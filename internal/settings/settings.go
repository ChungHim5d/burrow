// Package settings stores Burrow's small user-settings file under
// %APPDATA%\Burrow\settings.json. Loading is field-by-field: a broken,
// unknown or future file falls back to defaults per field and never crashes.
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Themes, start pages and defaults.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"

	StartStatus  = "status"
	StartClean   = "clean"
	StartDisk    = "disk"
	StartApps    = "apps"
	StartHistory = "history"
	StartLast    = "last"
)

// Settings is Burrow's saved configuration. MolePath is a validated mo.exe
// chosen in Settings; empty means "find Mole on its own".
type Settings struct {
	Theme        string `json:"theme"`
	Glass        bool   `json:"glass"`
	Start        string `json:"start"`
	DefaultDrive string `json:"defaultDrive"`
	DailyCheck   bool   `json:"dailyCheck"`
	MolePath     string `json:"molePath,omitempty"`
	// LastPage is the last real page visited (never Settings); used when
	// Start is "last".
	LastPage string `json:"lastPage,omitempty"`
}

// Default returns the settings used on first launch (and after Reset).
func Default(windowsDrive string) Settings {
	return Settings{
		Theme:        ThemeSystem,
		Glass:        true,
		Start:        StartStatus,
		DefaultDrive: NormalizeLetter(windowsDrive),
		DailyCheck:   true,
	}
}

// NormalizeLetter turns "c:", "c", " C " into "C"; anything else becomes "".
func NormalizeLetter(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ":")
	if len(s) == 1 && s[0] >= 'a' && s[0] <= 'z' {
		s = strings.ToUpper(s)
	}
	if len(s) == 1 && s[0] >= 'A' && s[0] <= 'Z' {
		return s
	}
	return ""
}

// ValidTheme reports whether s is one of the theme names.
func ValidTheme(s string) bool {
	return s == ThemeSystem || s == ThemeLight || s == ThemeDark
}

// ValidStart reports whether s is a start page Burrow offers.
func ValidStart(s string) bool {
	switch s {
	case StartStatus, StartClean, StartDisk, StartApps, StartHistory, StartLast:
		return true
	}
	return false
}

// ValidPage reports whether s is a real page that can be remembered as the
// last page used. Settings is deliberately not a page here.
func ValidPage(s string) bool {
	switch s {
	case StartStatus, StartClean, StartDisk, StartApps, StartHistory:
		return true
	}
	return false
}

// DataDir is %APPDATA%\Burrow (or the platform config folder).
func DataDir() string {
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		return filepath.Join(appdata, "Burrow")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "Burrow")
	}
	return ""
}

// DefaultPath is %APPDATA%\Burrow\settings.json.
func DefaultPath() string {
	dir := DataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "settings.json")
}

// LogDir is %APPDATA%\Burrow\logs.
func LogDir() string {
	dir := DataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "logs")
}

// IconsDir is %LOCALAPPDATA%\Burrow\icons, which Reset removes when present.
func IconsDir() string {
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		return filepath.Join(local, "Burrow", "icons")
	}
	return ""
}

// Load reads path field by field. Any missing, unreadable or invalid field
// keeps its default; unknown fields are ignored. It never returns an error.
func Load(path, windowsDrive string) Settings {
	s := Default(windowsDrive)
	if path == "" {
		return s
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return s
	}
	if v, ok := decodeString(raw["theme"]); ok && ValidTheme(v) {
		s.Theme = v
	}
	if v, ok := decodeBool(raw["glass"]); ok {
		s.Glass = v
	}
	if v, ok := decodeString(raw["start"]); ok && ValidStart(v) {
		s.Start = v
	}
	if v, ok := decodeString(raw["defaultDrive"]); ok {
		if letter := NormalizeLetter(v); letter != "" {
			s.DefaultDrive = letter
		}
	}
	if v, ok := decodeBool(raw["dailyCheck"]); ok {
		s.DailyCheck = v
	}
	if v, ok := decodeString(raw["molePath"]); ok && strings.TrimSpace(v) != "" {
		s.MolePath = strings.TrimSpace(v)
	}
	if v, ok := decodeString(raw["lastPage"]); ok && ValidPage(v) {
		s.LastPage = v
	}
	return s
}

// isNull reports whether raw is JSON null (or missing). json.Unmarshal into a
// plain string or bool treats null as a no-op and returns no error, so null
// must be rejected here or it would overwrite a default with "" / false.
func isNull(raw json.RawMessage) bool {
	t := strings.TrimSpace(string(raw))
	return t == "" || t == "null"
}

func decodeString(raw json.RawMessage) (string, bool) {
	if isNull(raw) {
		return "", false
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	return v, true
}

func decodeBool(raw json.RawMessage) (bool, bool) {
	if isNull(raw) {
		return false, false
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err != nil {
		return false, false
	}
	return v, true
}

// Save writes settings atomically: a temp file in the same folder is written
// and renamed over path. The folder is created if needed.
func Save(path string, s Settings) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Reset saves the defaults and removes the icon cache folder when it exists.
// Nothing else on disk is touched.
func Reset(path, windowsDrive, iconsDir string) (Settings, error) {
	s := Default(windowsDrive)
	if strings.TrimSpace(iconsDir) != "" {
		if info, err := os.Stat(iconsDir); err == nil && info.IsDir() {
			_ = os.RemoveAll(iconsDir)
		}
	}
	if err := Save(path, s); err != nil {
		return s, err
	}
	return s, nil
}

// Validate normalizes a settings value coming from the frontend: each invalid
// field keeps the value from current. MolePath is never taken from the input.
func Validate(in, current Settings, windowsDrive string) Settings {
	out := current
	if ValidTheme(in.Theme) {
		out.Theme = in.Theme
	}
	if ValidStart(in.Start) {
		out.Start = in.Start
	}
	if letter := NormalizeLetter(in.DefaultDrive); letter != "" {
		out.DefaultDrive = letter
	}
	// Booleans always carry a value in the UI payload.
	out.Glass = in.Glass
	out.DailyCheck = in.DailyCheck
	out.MolePath = current.MolePath
	out.LastPage = current.LastPage
	if NormalizeLetter(out.DefaultDrive) == "" {
		out.DefaultDrive = NormalizeLetter(windowsDrive)
	}
	return out
}
