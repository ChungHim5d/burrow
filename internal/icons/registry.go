package icons

import (
	"regexp"
	"strconv"
	"strings"
)

// RegID is a parsed registry app id: "registry:HKEY_LOCAL_MACHINE\SOFTWARE\...".
type RegID struct {
	Hive   string // HKLM or HKCU
	Subkey string
}

// ParseRegistryID splits a Mole registry app id into hive and subkey. Only
// HKLM and HKCU are accepted; everything is read-only and length-bounded.
func ParseRegistryID(id string) (RegID, bool) {
	const prefix = "registry:"
	if len(id) < len(prefix)+3 || !strings.EqualFold(id[:len(prefix)], prefix) {
		return RegID{}, false
	}
	rest := id[len(prefix):]
	if len(rest) > 512 || strings.ContainsRune(rest, 0) {
		return RegID{}, false
	}
	i := strings.IndexByte(rest, '\\')
	if i <= 0 || i >= len(rest)-1 {
		return RegID{}, false
	}
	hiveRaw := strings.ToUpper(strings.TrimSpace(rest[:i]))
	sub := rest[i+1:]
	if strings.HasPrefix(sub, `\`) || strings.HasSuffix(sub, `\`) || strings.Contains(sub, `\\`) {
		return RegID{}, false
	}
	var hive string
	switch hiveRaw {
	case "HKEY_LOCAL_MACHINE", "HKLM":
		hive = "HKLM"
	case "HKEY_CURRENT_USER", "HKCU":
		hive = "HKCU"
	default:
		return RegID{}, false
	}
	return RegID{Hive: hive, Subkey: sub}, true
}

var envToken = regexp.MustCompile(`%([^%]+)%`)

// expandPercent expands %VAR% tokens using getenv (missing vars are left as
// they are, like Windows' ExpandEnvironmentStrings).
func expandPercent(s string, getenv func(string) string) string {
	if getenv == nil || !strings.Contains(s, "%") {
		return s
	}
	return envToken.ReplaceAllStringFunc(s, func(tok string) string {
		name := tok[1 : len(tok)-1]
		if v := getenv(name); v != "" {
			return v
		}
		if v := getenv(strings.ToUpper(name)); v != "" {
			return v
		}
		return tok
	})
}

// parseDisplayIcon reads a registry DisplayIcon value. Supported forms:
//
//	C:\Program Files\App\app.exe
//	"C:\Program Files\App\app.exe",0
//	C:\Windows\System32\shell32.dll,-123
//	C:\Program Files\App\app.ico,0
//
// It returns the file path and the icon index (negative means a resource id).
func parseDisplayIcon(spec string, getenv func(string) string) (path string, index int, ok bool) {
	s := strings.TrimSpace(spec)
	if s == "" || len(s) > 1024 || strings.ContainsRune(s, 0) {
		return "", 0, false
	}
	rest := ""
	if strings.HasPrefix(s, `"`) {
		end := strings.IndexByte(s[1:], '"')
		if end < 0 {
			return "", 0, false
		}
		path = s[1 : 1+end]
		rest = strings.TrimSpace(s[2+end:])
		if rest != "" {
			if !strings.HasPrefix(rest, ",") {
				return "", 0, false
			}
			n, err := strconv.Atoi(strings.TrimSpace(rest[1:]))
			if err != nil {
				return "", 0, false
			}
			index = n
		}
	} else {
		if strings.Contains(s, `"`) {
			return "", 0, false
		}
		path = s
		if i := strings.LastIndexByte(s, ','); i > 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(s[i+1:])); err == nil {
				path = strings.TrimSpace(s[:i])
				index = n
			}
		}
	}
	path = strings.TrimSpace(expandPercent(path, getenv))
	if path == "" {
		return "", 0, false
	}
	if index < -65535 || index > 65535 {
		return "", 0, false
	}
	return path, index, true
}
