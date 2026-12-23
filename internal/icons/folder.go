package icons

import (
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// normalizeExeName lower-cases and drops everything that is not a letter or
// digit, so "Notepad++" and "notepad++" match as "notepad".
func normalizeExeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// findFolderExe looks for a clearly matching .exe in the app's own folder.
// Only a top-level .exe whose name (ignoring spaces, case and punctuation)
// equals the app's name is accepted. Anything less certain returns false so a
// wrong icon is never guessed.
func findFolderExe(folder, appName string) (string, bool) {
	target := normalizeExeName(appName)
	if len(target) < 2 {
		return "", false
	}
	f, err := os.Open(folder)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.IsDir() {
		return "", false
	}
	names, err := f.Readdirnames(500)
	if err != nil && len(names) == 0 {
		return "", false
	}
	found := ""
	for _, n := range names {
		if !strings.EqualFold(filepath.Ext(n), ".exe") {
			continue
		}
		stem := strings.TrimSuffix(n, filepath.Ext(n))
		if normalizeExeName(stem) != target {
			continue
		}
		p := filepath.Join(folder, n)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
			if found == "" || strings.ToLower(n) < strings.ToLower(filepath.Base(found)) {
				found = p
			}
		}
	}
	return found, found != ""
}
