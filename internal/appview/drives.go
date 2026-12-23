package appview

import (
	"os"
	"sort"
	"strings"
)

// DriveInfo is one drive Windows reports: a letter, volume label, type and
// total/free bytes (nil when Windows could not read them).
type DriveInfo struct {
	Letter string `json:"letter"`
	Label  string `json:"label"`
	Type   string `json:"type"` // windows | fixed | usb | network
	Total  *int64 `json:"total"`
	Free   *int64 `json:"free"`
}

// Drive type names shared with the frontend.
const (
	DriveWindows = "windows"
	DriveFixed   = "fixed"
	DriveUSB     = "usb"
	DriveNetwork = "network"
)

// WindowsDriveLetter returns the letter of the drive Windows runs from
// (%SystemDrive%), or "C" when it is not set.
func WindowsDriveLetter() string {
	v := strings.TrimSpace(os.Getenv("SystemDrive"))
	v = strings.TrimSuffix(v, ":")
	if len(v) == 1 && ((v[0] >= 'a' && v[0] <= 'z') || (v[0] >= 'A' && v[0] <= 'Z')) {
		return strings.ToUpper(v)
	}
	return "C"
}

// ListDrives returns all drives Windows reports, Windows drive first, then
// the others by letter. Tests and the dev-only build can replace the source
// with devDrivesOverride.
func ListDrives() ([]DriveInfo, error) {
	if devDrivesOverride != nil {
		out, err := devDrivesOverride()
		if err == nil {
			normalizeDrives(out, WindowsDriveLetter())
		}
		return out, err
	}
	win := WindowsDriveLetter()
	out, err := listPlatformDrives(win)
	if err != nil {
		return nil, err
	}
	normalizeDrives(out, win)
	return out, nil
}

func normalizeDrives(drives []DriveInfo, windowsLetter string) {
	for i := range drives {
		drives[i].Letter = strings.ToUpper(strings.TrimSpace(drives[i].Letter))
		if drives[i].Label == "" {
			drives[i].Label = defaultDriveLabel(drives[i].Type, drives[i].Letter)
		}
		if drives[i].Letter == windowsLetter {
			drives[i].Type = DriveWindows
		} else if drives[i].Type == "" || drives[i].Type == DriveWindows {
			drives[i].Type = DriveFixed
		}
	}
	sort.SliceStable(drives, func(i, j int) bool {
		wi := drives[i].Letter == windowsLetter
		wj := drives[j].Letter == windowsLetter
		if wi != wj {
			return wi
		}
		return drives[i].Letter < drives[j].Letter
	})
}

func defaultDriveLabel(kind, letter string) string {
	switch kind {
	case DriveWindows:
		return "Windows"
	case DriveUSB:
		return "USB drive"
	case DriveNetwork:
		return "Network drive"
	}
	return "Local Disk"
}

// FindDrive looks a drive up by letter (case-insensitive).
func FindDrive(drives []DriveInfo, letter string) (DriveInfo, bool) {
	letter = strings.ToUpper(strings.TrimSpace(strings.TrimSuffix(letter, ":")))
	for _, d := range drives {
		if strings.EqualFold(d.Letter, letter) {
			return d, true
		}
	}
	return DriveInfo{}, false
}

// IsLocalDrive reports whether a drive may be scanned automatically (fixed or
// Windows drive). USB and network drives always need an explicit click.
func IsLocalDrive(kind string) bool {
	return kind == DriveWindows || kind == DriveFixed
}

// DriveRoot returns `C:\` for letter "C".
func DriveRoot(letter string) string {
	l := strings.ToUpper(strings.TrimSpace(strings.TrimSuffix(letter, ":")))
	if l == "" {
		return ""
	}
	return l + `:\`
}

// PathDriveLetter returns the letter of an absolute Windows path like
// `D:\Folder`, or "" when the path has no drive letter.
func PathDriveLetter(path string) string {
	p := strings.TrimSpace(path)
	if len(p) >= 2 && p[1] == ':' {
		c := p[0]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c >= 'A' && c <= 'Z' {
			return string(c)
		}
	}
	return ""
}

// devDrivesOverride is only set by the devfakes build tag (never in the
// release build or the installer).
var devDrivesOverride func() ([]DriveInfo, error)
