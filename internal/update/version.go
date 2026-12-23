// Package update checks for new Mole releases and (only when the user
// clicks Update) runs the package manager command to install them.
package update

import (
	"regexp"
	"strconv"
	"strings"
)

// Version is a numeric major.minor.patch version.
type Version struct {
	Major int
	Minor int
	Patch int
}

// String formats the version as major.minor.patch.
func (v Version) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
}

// Compare returns -1, 0 or 1 when v is lower, equal or higher than o.
// Parts are compared as numbers (so 1.10.0 is newer than 1.9.0).
func (v Version) Compare(o Version) int {
	if v.Major != o.Major {
		return cmpInt(v.Major, o.Major)
	}
	if v.Minor != o.Minor {
		return cmpInt(v.Minor, o.Minor)
	}
	return cmpInt(v.Patch, o.Patch)
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// parseParts reads the three capture groups from a FindStringSubmatch result.
func parseParts(m []string) (Version, bool) {
	if len(m) != 4 {
		return Version{}, false
	}
	parts := make([]int, 3)
	for i, s := range m[1:] {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return Version{}, false
		}
		parts[i] = n
	}
	return Version{Major: parts[0], Minor: parts[1], Patch: parts[2]}, true
}

// windowsTagRE matches release tags for Windows builds only. The repository
// also holds Mac/Linux releases (V1.78.0, V0.11.0-linux); those are ignored.
var windowsTagRE = regexp.MustCompile(`(?i)^v(\d+)\.(\d+)\.(\d+)-windows$`)

// ParseTag parses a GitHub release tag such as V1.48.0-windows or
// v1.30.0-windows. The v is case-insensitive; the -windows suffix is required.
func ParseTag(tag string) (Version, bool) {
	m := windowsTagRE.FindStringSubmatch(strings.TrimSpace(tag))
	return parseParts(m)
}

var installedRE = regexp.MustCompile(`(?mi)^\s*Mole version\s+v?(\d+)\.(\d+)\.(\d+)\b`)

// ParseInstalled reads the version number from mo --version text.
func ParseInstalled(text string) (Version, bool) {
	m := installedRE.FindStringSubmatch(strings.ReplaceAll(text, "\r\n", "\n"))
	return parseParts(m)
}
