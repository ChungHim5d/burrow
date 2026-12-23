// Package recycle holds the shared safety seam for moving files to the Windows
// Recycle Bin: path snapshots (existence, type, size/mtime, file ID, reparse
// flag), a no-follow tree walk, plain-English reasons, and the Bin interface.
// Burrow's code here never calls a permanent-delete function (os.Remove,
// RemoveAll and DeleteFile never appear); it asks Windows to move items to the
// Recycle Bin and reports "Moved" only when confirmed. The real Windows
// wrapper lives in shell_windows.go.
package recycle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Bin is the per-item Recycle Bin seam. Move asks for the item to be moved to
// the Recycle Bin and returns nil only when that is confirmed; implementations
// must never call a permanent-delete function themselves.
type Bin interface {
	Move(path string) error
}

// Snapshot is the identity of one path at one moment. Re-reading it just
// before a move proves the item is still the one the user scanned.
type Snapshot struct {
	Exists          bool
	IsDir           bool
	Size            int64
	ModTimeUnixNano int64
	Reparse         bool
	Hidden          bool
	System          bool
	HasFileID       bool
	VolumeSerial    uint32
	FileIndexHigh   uint32
	FileIndexLow    uint32

	// Recursive aggregate for folders, computed without following links:
	// number of files, total bytes and the newest modification time of any
	// entry inside. TreeKnown is false for plain files.
	TreeKnown      bool
	FileCount      int64
	TotalSize      int64
	NewestUnixNano int64
}

// Same reports whether two snapshots describe the same unchanged item.
func Same(a, b Snapshot) bool {
	if a.Exists != b.Exists {
		return false
	}
	if !a.Exists {
		return true
	}
	return a.IsDir == b.IsDir &&
		a.Size == b.Size &&
		a.ModTimeUnixNano == b.ModTimeUnixNano &&
		a.Reparse == b.Reparse &&
		a.Hidden == b.Hidden &&
		a.System == b.System &&
		a.HasFileID == b.HasFileID &&
		a.VolumeSerial == b.VolumeSerial &&
		a.FileIndexHigh == b.FileIndexHigh &&
		a.FileIndexLow == b.FileIndexLow &&
		a.TreeKnown == b.TreeKnown &&
		a.FileCount == b.FileCount &&
		a.TotalSize == b.TotalSize &&
		a.NewestUnixNano == b.NewestUnixNano
}

// TreeInfo is the bounded no-follow walk of a folder.
type TreeInfo struct {
	ItemCount      int64
	FileCount      int64
	Size           int64
	NewestUnixNano int64
	HasReparse     bool
	Truncated      bool
}

// FS is the read-only filesystem seam used by every scan and move re-check.
// Tests wire the real implementation with a sandbox guard; the guard aborts a
// test that touches anything outside the sandbox.
type FS interface {
	Snapshot(path string) (Snapshot, error)
	Tree(path string) (TreeInfo, error)
	// PathHasReparse reports whether path or any existing parent of it is a
	// junction/symlink/reparse point.
	PathHasReparse(path string) (bool, error)
}

const (
	maxTreeItems = 100000
	maxTreeTime  = 5 * time.Second

	// Win32 error codes (kept here so this file compiles on every platform).
	errnoAccessDenied     = 5
	errnoSharingViolation = 32
	errnoLockViolation    = 33
	errnoHandleDiskFull   = 39
	errnoDiskFull         = 112
)

// LocalFS is the real filesystem reader, optionally guarded for tests.
type LocalFS struct {
	// Guard, when set, aborts (panics) on paths outside the test sandbox.
	Guard func(op, path string) error
	// Now is the clock used for the bounded walk; nil means time.Now.
	Now func() time.Time
}

// NewFS returns a LocalFS with an optional guard.
func NewFS(guard func(op, path string) error) *LocalFS {
	return &LocalFS{Guard: guard}
}

func (f *LocalFS) check(op, p string) error {
	if f.Guard != nil {
		return f.Guard(op, p)
	}
	return nil
}

func (f *LocalFS) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// Snapshot reads one path without following links (FILE_FLAG_OPEN_REPARSE_POINT
// on Windows, Lstat elsewhere). A missing path is not an error: Exists is false.
func (f *LocalFS) Snapshot(path string) (Snapshot, error) {
	if err := f.check("snapshot", path); err != nil {
		return Snapshot{}, err
	}
	return snapshotPath(path)
}

// Tree walks path without following links. Any junction or symlink sets
// HasReparse and is not descended into. The walk is bounded by item count and
// time; passing either sets Truncated (callers treat that as "unknown").
func (f *LocalFS) Tree(path string) (TreeInfo, error) {
	if err := f.check("tree", path); err != nil {
		return TreeInfo{}, err
	}
	var info TreeInfo
	start := f.now()
	var walk func(p string, depth int)
	walk = func(p string, depth int) {
		if info.Truncated {
			return
		}
		if info.ItemCount >= maxTreeItems || f.now().Sub(start) > maxTreeTime {
			info.Truncated = true
			return
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			info.Truncated = true
			return
		}
		for _, e := range entries {
			if info.Truncated {
				return
			}
			child := filepath.Join(p, e.Name())
			snap, serr := snapshotPath(child)
			if serr != nil {
				info.Truncated = true
				return
			}
			if !snap.Exists {
				continue
			}
			info.ItemCount++
			if snap.ModTimeUnixNano > info.NewestUnixNano {
				info.NewestUnixNano = snap.ModTimeUnixNano
			}
			if snap.Reparse {
				info.HasReparse = true
				continue
			}
			if snap.IsDir {
				if depth > 256 {
					info.Truncated = true
					return
				}
				walk(child, depth+1)
				continue
			}
			info.FileCount++
			info.Size += snap.Size
			if info.ItemCount >= maxTreeItems || f.now().Sub(start) > maxTreeTime {
				info.Truncated = true
				return
			}
		}
	}
	snap, err := snapshotPath(path)
	if err != nil {
		return info, err
	}
	if !snap.Exists {
		return info, nil
	}
	if snap.Reparse {
		info.HasReparse = true
		return info, nil
	}
	if snap.IsDir {
		walk(path, 0)
	} else {
		info.ItemCount = 1
		info.FileCount = 1
		info.Size = snap.Size
		info.NewestUnixNano = snap.ModTimeUnixNano
	}
	return info, nil
}

// PathHasReparse checks path and each existing ancestor up to the drive root.
func (f *LocalFS) PathHasReparse(path string) (bool, error) {
	if err := f.check("reparse", path); err != nil {
		return false, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	abs = filepath.Clean(abs)
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	parts := strings.Split(rest, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		snap, serr := snapshotPath(cur)
		if serr != nil {
			return false, serr
		}
		if !snap.Exists {
			// Nothing below a missing component exists either.
			return false, nil
		}
		if snap.Reparse {
			return true, nil
		}
	}
	return false, nil
}

// UserError is an error whose message is already plain English for people.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

// NewUserError builds a plain-English error.
func NewUserError(format string, args ...any) error {
	return &UserError{Msg: fmt.Sprintf(format, args...)}
}

// PlainReason turns any error into one plain sentence for the UI. Raw HRESULTs
// and Win32 codes are never shown.
func PlainReason(err error) string {
	if err == nil {
		return ""
	}
	var ue *UserError
	if errors.As(err, &ue) {
		return ue.Msg
	}
	var un *UnconfirmedError
	if errors.As(err, &un) {
		return un.Msg
	}
	lower := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.Errno(errnoAccessDenied)),
		strings.Contains(lower, "access is denied"), strings.Contains(lower, "access denied"):
		return "Access was denied."
	case errors.Is(err, syscall.Errno(errnoSharingViolation)), errors.Is(err, syscall.Errno(errnoLockViolation)),
		strings.Contains(lower, "being used by another process"), strings.Contains(lower, "sharing violation"),
		strings.Contains(lower, "in use"):
		return "It is in use by another program."
	case errors.Is(err, syscall.Errno(errnoDiskFull)), errors.Is(err, syscall.Errno(errnoHandleDiskFull)),
		strings.Contains(lower, "disk full"), strings.Contains(lower, "too large"):
		return "It is too large for the Recycle Bin or the drive is full."
	case errors.Is(err, os.ErrNotExist):
		return "It is no longer there."
	case strings.Contains(lower, "recycle bin"):
		// Already a plain sentence from the wrapper; keep it.
		msg := err.Error()
		if len(msg) > 0 {
			msg = strings.ToUpper(msg[:1]) + msg[1:]
			if !strings.HasSuffix(msg, ".") {
				msg += "."
			}
		}
		return msg
	}
	return "Windows could not move it to the Recycle Bin."
}

// MoveItemResult is one item's outcome in a Recycle Bin batch.
type MoveItemResult struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes *int64 `json:"size_bytes"` // only sizes measured earlier; never invented
	Reason    string `json:"reason,omitempty"`
}

// MoveResult lists what was moved, what was left alone (with a plain reason),
// what failed to move, and what Windows reported done but could not be
// confirmed to be in the Recycle Bin (never counted as moved).
type MoveResult struct {
	Moved       []MoveItemResult `json:"moved"`
	Left        []MoveItemResult `json:"left"`
	Failed      []MoveItemResult `json:"failed"`
	Unconfirmed []MoveItemResult `json:"unconfirmed"`
}

// UnconfirmedError means the shell operation finished but Burrow could not
// prove the item is in the Recycle Bin. It is never treated as moved.
type UnconfirmedError struct{ Msg string }

func (e *UnconfirmedError) Error() string { return e.Msg }

// UnconfirmedMsg is the plain sentence for an unconfirmed recycle.
const UnconfirmedMsg = "Windows reported it done but Burrow could not confirm it is in the Recycle Bin."

// NewUnconfirmedError builds the standard "not confirmed" error.
func NewUnconfirmedError() error {
	return &UnconfirmedError{Msg: UnconfirmedMsg}
}

// UnconfirmedGoneMsg is used when Windows reported an error or abort but the
// item is gone anyway: it may have been deleted permanently.
const UnconfirmedGoneMsg = "Windows reported a problem, but the item is gone and Burrow could not confirm it is in the Recycle Bin. It may have been deleted permanently; please check the Recycle Bin."

// TooLargeToBeSureMsg is used when a drive has no explicit Recycle Bin size
// and the item is above Burrow's 1% safety margin.
const TooLargeToBeSureMsg = "Too large to be sure it fits in the Recycle Bin."

// NewUnconfirmedGoneError builds the "gone after an error" unconfirmed error.
func NewUnconfirmedGoneError() error {
	return &UnconfirmedError{Msg: UnconfirmedGoneMsg}
}

// NotConfirmed formats the plain reason for an unconfirmed item.
func NotConfirmed() string { return "Not confirmed: " + UnconfirmedMsg }

// NotConfirmedFor formats the plain reason for an UnconfirmedError, keeping
// its own message (for example "may have been deleted permanently").
func NotConfirmedFor(err error) string {
	var un *UnconfirmedError
	if errors.As(err, &un) && strings.TrimSpace(un.Msg) != "" {
		return "Not confirmed: " + un.Msg
	}
	return NotConfirmed()
}

// IsUnconfirmed reports whether err is an UnconfirmedError.
func IsUnconfirmed(err error) bool {
	var ue *UnconfirmedError
	return errors.As(err, &ue)
}

// NotMoved formats the plain reason shown for an item that stayed where it was.
func NotMoved(reason string) string {
	r := strings.TrimSpace(reason)
	if r == "" {
		r = "Burrow left it alone."
	}
	return "Not moved: " + r
}

// FixedDrive reports whether path sits on a local fixed drive (a drive letter
// and DRIVE_FIXED). UNC paths, removable and network drives are refused.
func FixedDrive(path string) bool {
	p, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	vol := filepath.VolumeName(p)
	if len(vol) != 2 || vol[1] != ':' {
		return false
	}
	letter := vol[:1]
	if letter[0] >= 'a' && letter[0] <= 'z' {
		letter = strings.ToUpper(letter)
	}
	return fixedDriveRoot(letter + `:\`)
}
