package uninstall

import (
	"strings"
)

// The four Uninstall roots Mole reads (bin/uninstall.ps1:272-276). An id from
// mo uninstall --list is "registry:<one of these>\<key name>".
const (
	rootHKLM64 = `HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	rootHKLM32 = `HKEY_LOCAL_MACHINE\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`
	rootHKCU64 = `HKEY_CURRENT_USER\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	rootHKCU32 = `HKEY_CURRENT_USER\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`
)

// UninstallRoots lists every registry root scanned for installed apps.
var UninstallRoots = []string{rootHKLM64, rootHKLM32, rootHKCU64, rootHKCU32}

// ParseRegistryID turns Mole's id ("registry:HKEY_LOCAL_MACHINE\...\Uninstall\X")
// into a key path. Anything else (package:, name:, other keys) is refused.
func ParseRegistryID(id string) (key string, ok bool) {
	if !strings.HasPrefix(id, "registry:") {
		return "", false
	}
	key = strings.TrimSpace(strings.TrimPrefix(id, "registry:"))
	for _, root := range UninstallRoots {
		if len(key) > len(root)+1 && strings.HasPrefix(strings.ToLower(key), strings.ToLower(root)+`\`) {
			if strings.TrimSpace(key[len(root)+1:]) == "" {
				return "", false
			}
			return key, true
		}
	}
	return "", false
}

// KeyName returns the last path segment of a registry key (PSChildName).
func KeyName(key string) string {
	i := strings.LastIndex(key, `\`)
	if i < 0 {
		return key
	}
	return key[i+1:]
}

// Entry is the fresh registry read of one uninstall entry.
type Entry struct {
	Key             string
	Exists          bool
	DisplayName     string
	DisplayVersion  string
	Publisher       string
	InstallLocation string
	UninstallString string
	QuietUninstall  string
	KeyName         string
}

// Gone reports whether Windows no longer lists the app in this entry, using
// Mole's rule (bin/uninstall.ps1:874-883): the key is missing, or it has no
// DisplayName, or it has neither UninstallString nor QuietUninstallString.
// A read error counts as still present (never as absence).
func (e Entry) Gone() bool {
	if !e.Exists {
		return true
	}
	if strings.TrimSpace(e.DisplayName) == "" {
		return true
	}
	return strings.TrimSpace(e.UninstallString) == "" && strings.TrimSpace(e.QuietUninstall) == ""
}

// ReadEntry re-reads one registry key. The key is opened on every call; never
// cached, so the decision is always made on the current registry.
func ReadEntry(reg Registry, key string) (Entry, error) {
	e := Entry{Key: key, KeyName: KeyName(key)}
	exists, err := reg.KeyExists(key)
	if err != nil {
		return e, err
	}
	e.Exists = exists
	if !exists {
		return e, nil
	}
	get := func(name string) string {
		v, ok, gerr := reg.GetString(key, name)
		if gerr != nil {
			return ""
		}
		if !ok {
			return ""
		}
		return strings.TrimSpace(v)
	}
	e.DisplayName = get("DisplayName")
	e.DisplayVersion = get("DisplayVersion")
	e.Publisher = get("Publisher")
	e.InstallLocation = get("InstallLocation")
	e.UninstallString = get("UninstallString")
	e.QuietUninstall = get("QuietUninstallString")
	return e, nil
}

// EntryGone checks the registry key directly. An unreadable key counts as
// still present.
func EntryGone(reg Registry, key string) (bool, error) {
	e, err := ReadEntry(reg, key)
	if err != nil {
		return false, err
	}
	return e.Gone(), nil
}
