//go:build windows

package uninstall

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// RealRegistry is the read-only Windows registry reader. It has no write
// methods: Burrow never edits the registry. Keys are always opened with
// KEY_WOW64_64KEY because 32-bit keys are named explicitly with WOW6432Node in
// the id (matching the paths Mole lists).
type RealRegistry struct{}

// NewRealRegistry returns the real read-only registry.
func NewRealRegistry() *RealRegistry { return &RealRegistry{} }

func splitRegKey(key string) (registry.Key, string, bool) {
	key = strings.TrimSpace(key)
	i := strings.IndexByte(key, '\\')
	if i <= 0 {
		return 0, "", false
	}
	hive := strings.ToUpper(key[:i])
	sub := key[i+1:]
	if sub == "" {
		return 0, "", false
	}
	switch hive {
	case "HKEY_LOCAL_MACHINE", "HKLM":
		return registry.LOCAL_MACHINE, sub, true
	case "HKEY_CURRENT_USER", "HKCU":
		return registry.CURRENT_USER, sub, true
	}
	return 0, "", false
}

func openRead(key string) (registry.Key, error) {
	hive, sub, ok := splitRegKey(key)
	if !ok {
		return 0, errors.New("uninstall: unknown registry root")
	}
	return registry.OpenKey(hive, sub, registry.READ|registry.WOW64_64KEY)
}

// GetString reads one string value (REG_SZ or REG_EXPAND_SZ, unexpanded).
func (RealRegistry) GetString(key, name string) (string, bool, error) {
	k, err := openRead(key)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return "", false, nil
		}
		return "", false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return "", false, nil
		}
		return "", false, err
	}
	return v, true, nil
}

// KeyExists reports whether a registry key exists.
func (RealRegistry) KeyExists(key string) (bool, error) {
	k, err := openRead(key)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return false, nil
		}
		return false, err
	}
	_ = k.Close()
	return true, nil
}

// SubKeys lists the immediate child keys of key.
func (RealRegistry) SubKeys(key string) ([]string, error) {
	k, err := openRead(key)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil, nil
		}
		return nil, err
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return nil, nil
		}
		return nil, err
	}
	return names, nil
}
