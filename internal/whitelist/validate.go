package whitelist

import (
	"os"
	"path/filepath"
	"strings"
)

// ValidateOptions lets tests replace drive detection and link resolution.
type ValidateOptions struct {
	// FixedDrive reports whether "C" names a local fixed drive.
	FixedDrive func(letter string) bool
	// Resolve follows symlinks and junctions down the existing parts of a path.
	Resolve func(path string) (string, error)
	// LongPath expands 8.3 short names in the existing part of a path.
	LongPath func(path string) (string, error)
	// ProfileRoot is the user profile folder whose root is too broad to keep.
	// Empty means the current %USERPROFILE%.
	ProfileRoot string
}

func plainError(msg string) error { return &plainErr{msg: msg} }

type plainErr struct{ msg string }

func (e *plainErr) Error() string { return e.msg }

func defaultOptions(opts ValidateOptions) ValidateOptions {
	if opts.FixedDrive == nil {
		opts.FixedDrive = DefaultFixedDrive
	}
	if opts.Resolve == nil {
		opts.Resolve = DefaultResolve
	}
	if opts.LongPath == nil {
		opts.LongPath = DefaultLongPath
	}
	if opts.ProfileRoot == "" {
		opts.ProfileRoot = os.Getenv("USERPROFILE")
	}
	return opts
}

// DefaultResolve follows junctions and symlinks along every existing
// component of p. (filepath.EvalSymlinks alone does not follow Windows
// junctions.) Components that do not exist are kept as written.
func DefaultResolve(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		for hops := 0; hops < 40; hops++ {
			target, rerr := os.Readlink(next)
			if rerr != nil {
				break
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(next), target)
			}
			next = filepath.Clean(target)
		}
		cur = next
	}
	return filepath.Clean(cur), nil
}

// ValidatePath checks that line is a full absolute path on a local fixed
// drive and contains no wildcard characters. Mole's whitelist matching
// (Mole 1.48.0 lib/core/base.ps1:688-697,744-763,774-792) trims each line and
// treats a full path as protecting that path and its whole subtree
// (case-insensitively), while any line with * ? [ or a backtick is also
// matched as a pattern. Burrow only ever writes full paths.
func ValidatePath(line string, opts ValidateOptions) error {
	opts = defaultOptions(opts)
	if line == "" {
		return plainError("That path can't be kept: it is empty.")
	}
	if line != strings.TrimSpace(line) {
		return plainError("That path can't be kept: it has spaces at the start or end.")
	}
	if len(line) > 32767 {
		return plainError("That path can't be kept: it is too long.")
	}
	const wildcardErr = "That path can't be kept: wildcard patterns are not allowed."
	if strings.ContainsAny(line, "*?[]`") {
		return plainError(wildcardErr)
	}
	for _, r := range line {
		if r < 0x20 || r == 0x7f {
			return plainError("That path can't be kept: it contains control characters.")
		}
		if strings.ContainsRune(`<>"|/`, r) {
			return plainError("That path can't be kept: it is not a valid Windows path.")
		}
	}
	if len(line) < 3 || !isDriveLetter(line[0]) || line[1] != ':' || line[2] != '\\' {
		return plainError("That path can't be kept: it must be a full path on a local fixed drive.")
	}
	if strings.Contains(line[2:], ":") {
		return plainError("That path can't be kept: it is not a valid Windows path.")
	}
	clean := line
	for len(clean) > 3 && strings.HasSuffix(clean, "\\") {
		clean = clean[:len(clean)-1]
	}
	if len(clean) <= 3 {
		return plainError("That path can't be kept: keeping a whole drive is too broad.")
	}
	letter := strings.ToUpper(string(line[0]))
	if !opts.FixedDrive(letter) {
		return plainError("That path can't be kept: it is not on a local fixed drive.")
	}
	segs := strings.Split(clean[3:], "\\")
	for _, seg := range segs {
		if seg == "" {
			return plainError("That path can't be kept: it is not a valid Windows path.")
		}
		if seg == "." || seg == ".." {
			return plainError("That path can't be kept: it is not a valid Windows path.")
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return plainError("That path can't be kept: it is not a valid Windows path.")
		}
	}
	// Expand 8.3 short names first (C:\PROGRA~1 is C:\Program Files). Mole
	// matches lines as text, so a short spelling would not protect the path
	// it names; Burrow refuses it rather than write an alias.
	long, err := opts.LongPath(clean)
	if err != nil {
		return plainError("That path can't be kept: it could not be checked safely.")
	}
	long = strings.TrimRight(filepath.Clean(long), `\`)
	if !strings.EqualFold(long, clean) {
		if len(long) > 3 {
			if err := checkNotBroad(long, strings.Split(long[3:], "\\"), opts.ProfileRoot); err != nil {
				return err
			}
		}
		return plainError("That path can't be kept: it uses a short (8.3) name. Use the full folder name.")
	}
	if err := checkNotBroad(clean, segs, opts.ProfileRoot); err != nil {
		return err
	}
	resolved, err := opts.Resolve(clean)
	if err != nil {
		return plainError("That path can't be kept: it could not be checked safely.")
	}
	resolved = strings.TrimRight(filepath.Clean(resolved), `\`)
	rvol := filepath.VolumeName(resolved)
	if len(rvol) != 2 || rvol[1] != ':' || !isDriveLetter(rvol[0]) {
		return plainError("That path can't be kept: it leads through a link to another drive.")
	}
	if !strings.EqualFold(rvol, filepath.VolumeName(clean)) {
		return plainError("That path can't be kept: it leads through a link to another drive.")
	}
	if !opts.FixedDrive(strings.ToUpper(rvol[:1])) {
		return plainError("That path can't be kept: it is not on a local fixed drive.")
	}
	// A junction or symlink anywhere in the path changes the resolved
	// spelling. Burrow only keeps the exact path shown, never a linked alias.
	if !strings.EqualFold(resolved, clean) {
		return plainError("That path can't be kept: it goes through a link or junction.")
	}
	return nil
}

// checkNotBroad refuses roots that would protect whole system or profile
// trees: drive roots (handled earlier), the Windows/Program Files/ProgramData
// roots and their direct children, the Users root, every user profile root
// and the current user's profile root.
func checkNotBroad(clean string, segs []string, profileRoot string) error {
	if len(segs) == 0 {
		return plainError("That path can't be kept: keeping a whole drive is too broad.")
	}
	switch strings.ToLower(segs[0]) {
	case "windows", "program files", "program files (x86)", "programdata":
		if len(segs) <= 2 {
			return plainError("That path can't be kept: a Windows, Program Files or ProgramData folder is too broad to keep.")
		}
	case "users":
		if len(segs) <= 2 {
			return plainError("That path can't be kept: a user profile folder is too broad to keep.")
		}
	}
	if profileRoot != "" {
		pr := strings.TrimRight(filepath.Clean(profileRoot), `\`)
		if strings.EqualFold(clean, pr) {
			return plainError("That path can't be kept: the user profile folder is too broad to keep.")
		}
	}
	return nil
}

func isDriveLetter(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

// NormalizeKeepPath turns forward slashes into backslashes and removes
// trailing backslashes (except a drive root, which validation rejects).
// Reasons the input is rejected come from ValidatePath.
func NormalizeKeepPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "/", "\\")
	for len(p) > 3 && strings.HasSuffix(p, "\\") {
		p = p[:len(p)-1]
	}
	return p
}
