//go:build windows

package recycle

import (
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ShellBin is the real Windows Recycle Bin wrapper (IFileOperation).
//
// It is a thin wrapper and is NOT exercised by the test suite: the user's
// safety rules forbid any real Recycle Bin move on this PC, by tests or agents.
// It has only been reviewed by hand; see reports/stepB/ for the manual recipe.
//
// Why IFileOperation and these flags (Microsoft Learn):
//   - IFileOperation::DeleteItem only declares an item; PerformOperations does
//     the work (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-deleteitem).
//   - FOF_ALLOWUNDO (0x0040) preserves undo information, i.e. recycles
//     (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-setoperationflags).
//   - FOFX_RECYCLEONDELETE (0x00080000): "When a file is deleted, send it to
//     the Recycle Bin rather than permanently deleting it." (same page).
//   - FOF_WANTNUKEWARNING (0x4000) sends a warning if an item would be
//     destroyed rather than recycled; FOF_NOCONFIRMATION is deliberately NOT
//     set, so nothing is ever silently nuked (same page).
//   - FOF_NOERRORUI + FOFX_EARLYFAILURE stop the whole operation on any error
//     instead of ignoring it; FOF_SILENT hides only the progress dialog.
//
// After PerformOperations the wrapper checks GetAnyOperationsAborted and that
// the path really disappeared. It never falls back to a permanent delete.
type ShellBin struct{}

// NewShellBin returns the real Recycle Bin implementation.
func NewShellBin() *ShellBin { return &ShellBin{} }

const (
	fofSilent           = 0x00000004
	fofAllowUndo        = 0x00000040
	fofNoErrorUI        = 0x00000400
	fofWantNukeWarning  = 0x00004000
	fofxRecycleOnDelete = 0x00080000
	fofxEarlyFailure    = 0x00100000
)

var (
	modOle32                      = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance          = modOle32.NewProc("CoCreateInstance")
	modShell32                    = windows.NewLazySystemDLL("shell32.dll")
	procSHCreateItemFromParsingNm = modShell32.NewProc("SHCreateItemFromParsingName")

	clsidFileOperation = windows.GUID{Data1: 0x3AD05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xB8, 0x5B, 0xDB, 0x8E, 0x09}}
	iidIFileOperation  = windows.GUID{Data1: 0x947AAB5F, Data2: 0x0A5C, Data3: 0x4C13, Data4: [8]byte{0xB4, 0xD6, 0x4B, 0xF7, 0x83, 0x6F, 0xC9, 0xF8}}
	iidIShellItem      = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

// Move puts one path in the Recycle Bin or returns a plain error. It refuses
// UNC/removable/network paths, links and folders that contain links before
// calling the shell.
func (b *ShellBin) Move(path string) error {
	if !filepath.IsAbs(path) || !FixedDrive(path) {
		return NewUserError("It is not on a local fixed drive, so the Recycle Bin can't take it.")
	}
	clean := filepath.Clean(path)
	snap, err := snapshotPath(clean)
	if err != nil {
		return err
	}
	if !snap.Exists {
		return osNotExist()
	}
	if snap.Reparse {
		return NewUserError("Burrow won't move a link to the Recycle Bin.")
	}
	fs := &LocalFS{}
	if snap.IsDir {
		tree, terr := fs.Tree(clean)
		if terr != nil {
			return terr
		}
		if tree.HasReparse {
			return NewUserError("It contains a link, so Burrow left it alone.")
		}
		if tree.Truncated {
			return NewUserError("Burrow could not check every file inside it, so it left it alone.")
		}
	}
	return shellRecycle(clean)
}

func osNotExist() error {
	return &UserError{Msg: "It is no longer there."}
}

// shellRecycle runs IFileOperation::DeleteItem with recycle-only flags on an
// STA thread, the apartment the shell requires.
func shellRecycle(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE. S_FALSE (already
	// initialised on this thread) is success too; x/sys returns it as errno 1.
	if err := windows.CoInitializeEx(0, 0x2|0x4); err != nil {
		if !errors.Is(err, syscall.Errno(1)) {
			return NewUserError("Windows' Recycle Bin could not be started.")
		}
	} else {
		defer windows.CoUninitialize()
	}

	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var item unsafe.Pointer
	hr, _, _ := procSHCreateItemFromParsingNm.Call(
		uintptr(unsafe.Pointer(pathPtr)), 0,
		uintptr(unsafe.Pointer(&iidIShellItem)),
		uintptr(unsafe.Pointer(&item)))
	if hresultFailed(hr) || item == nil {
		return hresultError(hr)
	}
	defer comRelease(item)

	var op unsafe.Pointer
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOperation)), 0,
		uintptr(0x17), // CLSCTX_ALL (inproc + local server)
		uintptr(unsafe.Pointer(&iidIFileOperation)),
		uintptr(unsafe.Pointer(&op)))
	if hresultFailed(hr) || op == nil {
		return hresultError(hr)
	}
	defer comRelease(op)

	const flags = fofSilent | fofAllowUndo | fofNoErrorUI | fofWantNukeWarning | fofxRecycleOnDelete | fofxEarlyFailure
	// vtable: IUnknown 0-2, Advise 3, Unadvise 4, SetOperationFlags 5,
	// DeleteItem 18, PerformOperations 21, GetAnyOperationsAborted 22.
	if r := comCall(op, 5, uintptr(flags)); hresultFailed(r) {
		return hresultError(r)
	}
	if r := comCall(op, 18, uintptr(item), 0); hresultFailed(r) {
		return hresultError(r)
	}
	if r := comCall(op, 21); hresultFailed(r) {
		return hresultError(r)
	}
	var aborted int32
	if r := comCall(op, 22, uintptr(unsafe.Pointer(&aborted))); hresultFailed(r) {
		return hresultError(r)
	}
	if aborted != 0 {
		return NewUserError("Windows did not put it in the Recycle Bin. It may be too large for the bin, or the bin is turned off for this drive.")
	}
	after, aerr := snapshotPath(path)
	if aerr != nil {
		return aerr
	}
	if after.Exists {
		return NewUserError("Windows did not move it to the Recycle Bin.")
	}
	return nil
}

// comCall invokes vtable method index on a COM interface pointer.
func comCall(obj unsafe.Pointer, index uintptr, args ...uintptr) uintptr {
	vtbl := *(**[256]uintptr)(obj)
	fn := vtbl[index]
	addr := reflect.ValueOf(obj).Pointer()
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, addr)
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

// comRelease calls IUnknown::Release (vtable slot 2).
func comRelease(obj unsafe.Pointer) {
	if obj != nil {
		_ = comCall(obj, 2)
	}
}

func hresultFailed(hr uintptr) bool {
	return int32(uint32(hr)) < 0
}

func hresultError(hr uintptr) error {
	code := uint32(hr)
	switch code {
	case 0x80070005:
		return NewUserError("Access was denied.")
	case 0x80070020, 0x80070021:
		return NewUserError("It is in use by another program.")
	case 0x80070070, 0x80070027:
		return NewUserError("It is too large for the Recycle Bin or the drive is full.")
	case 0x800704C7:
		return NewUserError("The move to the Recycle Bin was cancelled.")
	}
	if code&0xFFFF == 5 {
		return NewUserError("Access was denied.")
	}
	if code&0xFFFF == 32 || code&0xFFFF == 33 {
		return NewUserError("It is in use by another program.")
	}
	if code&0xFFFF == 112 || code&0xFFFF == 39 {
		return NewUserError("It is too large for the Recycle Bin or the drive is full.")
	}
	return NewUserError("Windows could not move it to the Recycle Bin.")
}
