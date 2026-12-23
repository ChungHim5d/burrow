//go:build windows

package recycle

import (
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ShellBin is the real Windows Recycle Bin wrapper (IFileOperation).
//
// It is NOT exercised by the test suite: the user's safety rules forbid any
// real Recycle Bin move on this PC, by tests or agents. The decision logic is
// covered by tests through a fake shellEnv (pre-checks, sink outcome, bin
// confirmation); the COM calls themselves are reviewed by hand only. See
// reports/stepB/ for the manual recipe.
//
// Safety design (Microsoft Learn citations):
//   - Pre-checks read the per-volume Recycle Bin settings first and refuse
//     (without calling the shell) if the bin is turned off, the item is larger
//     than the drive's bin limit, the settings cannot be read, the item is
//     locked, or its path is too long. This way a "permanently delete?" prompt
//     should never be reached.
//   - IFileOperation::DeleteItem only declares the item; PerformOperations runs
//     it (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-deleteitem).
//   - Operation flags: FOF_ALLOWUNDO (0x0040, "Preserve undo information, if
//     possible"), FOFX_RECYCLEONDELETE (0x00080000, "When a file is deleted,
//     send it to the Recycle Bin rather than permanently deleting it"),
//     FOF_NOERRORUI (0x0400) + FOFX_EARLYFAILURE (0x00100000) stop the whole
//     operation on any error, and FOF_SILENT (0x0004) hides only the progress
//     dialog (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-setoperationflags).
//     FOF_NOCONFIRMATION is deliberately NOT set. FOF_WANTNUKEWARNING is also
//     not set: it would show a user-answerable "permanently delete?" warning;
//     instead the progress sink aborts before any delete that lacks the
//     recycle capability flag.
//   - IFileOperation::Advise attaches an IFileOperationProgressSink
//     (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-advise).
//   - PreDeleteItem receives TRANSFER_SOURCE_FLAGS; TSF_DELETE_RECYCLE_IF_POSSIBLE
//     (0x80, "Recycle on file delete, if possible") must be present, otherwise
//     the sink returns E_ABORT, which "cancels the delete operation"
//     (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-predeleteitem;
//     TSF flag: .../ne-shobjidl_core-_transfer_source_flags). Whether the shell
//     always passes that flag to PreDeleteItem is not documented; if it does
//     not, the operation aborts and the item is reported Not moved (safe).
//   - PostDeleteItem's psiNewlyCreated "specifies the deleted item, now in the
//     Recycle Bin. If the item was fully deleted, this value is NULL"
//     (learn.microsoft.com/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperationprogresssink-postdeleteitem).
//     Burrow treats psiNewlyCreated != nil (with hrDelete >= 0) as the shell's
//     own statement that the item was recycled.
//   - After the operation Burrow also checks the original path is gone, the
//     sink's recycled path exists, and/or SHQueryRecycleBinW shows the drive's
//     bin grew by at least this item (size/count)
//     (learn.microsoft.com/windows/win32/api/shellapi/nf-shellapi-shqueryrecyclebina).
//     If any of this cannot be confirmed the outcome is UnconfirmedError
//     ("Not confirmed: ..."), never "moved".
//   - Per-volume settings live in HKCU\Software\Microsoft\Windows\CurrentVersion\
//     Explorer\BitBucket\Volume\{GUID}: NukeOnDelete (1 = "Don't move files to
//     the Recycle Bin") and MaxCapacity (MB). Policy NoRecycleFiles (HKLM/HKCU
//     Software\Microsoft\Windows\CurrentVersion\Policies\Explorer) disables
//     recycling; ConfirmFileDelete only controls confirmation dialogs and does
//     not disable the bin. Microsoft does not document these BitBucket value
//     names on Microsoft Learn API pages (they are the shipped Windows Shell
//     registry values); any unreadable or unexpected value fails closed.
//     When MaxCapacity is absent Burrow does NOT trust any Windows default
//     (measured on one PC: 2.7% of C:, 5.06% of D:). Instead it applies its
//     own safety margin: the item's recursive size must be at most 1% of the
//     volume size (defaultSafePercent). This is a Burrow rule, not a Windows
//     one; anything larger is left alone ("too large to be sure it fits").
//   - Burrow itself never calls a permanent-delete function here. It asks
//     Windows to move the item to the Recycle Bin and reports "Moved" only when
//     that is confirmed; whether Windows itself could still delete an item it
//     cannot recycle is not established, so any doubt is reported as
//     "Not confirmed".
type ShellBin struct {
	env shellEnv
}

// NewShellBin returns the real Recycle Bin implementation.
func NewShellBin() *ShellBin { return &ShellBin{env: realShellEnv{}} }

func newShellBinWithEnv(env shellEnv) *ShellBin { return &ShellBin{env: env} }

const (
	fofSilent           = 0x00000004
	fofAllowUndo        = 0x00000040
	fofNoErrorUI        = 0x00000400
	fofxRecycleOnDelete = 0x00080000
	fofxEarlyFailure    = 0x00100000

	tsfDeleteRecycleIfPossible = 0x00000080
	sigdnFileSysPath           = 0x80058000

	// defaultSafePercent is Burrow's own safety margin when a volume has no
	// explicit MaxCapacity: an item may be at most this percent of the volume.
	// It is not a Windows rule (the Windows default varies by PC).
	defaultSafePercent = 1

	sOK          = 0x00000000
	eAbort       = 0x80004004
	eNoInterface = 0x80004002
)

// shellOpFlags is passed to IFileOperation::SetOperationFlags.
const shellOpFlags = fofSilent | fofAllowUndo | fofNoErrorUI | fofxRecycleOnDelete | fofxEarlyFailure

// binSettings is the per-volume Recycle Bin configuration Burrow reads.
type binSettings struct {
	// NukeOnDelete is true when "Don't move files to the Recycle Bin" is on
	// (per-volume NukeOnDelete or policy NoRecycleFiles).
	NukeOnDelete bool
	// MaxCapacityMB is the per-volume limit in MB; nil means no explicit value
	// (Burrow then applies its 1% safety margin).
	MaxCapacityMB *uint32
}

type binStats struct {
	Size  int64
	Count int64
}

type shellOpResult struct {
	Aborted   bool
	Deleted   bool // PostDeleteItem was called
	Recycled  bool // psiNewlyCreated != nil and hrDelete succeeded
	Permanent bool // hrDelete succeeded but psiNewlyCreated was NULL
	BinPath   string
}

// shellEnv is the seam between the decision logic and Windows. Tests inject a
// fake that never touches the real shell or registry.
type shellEnv interface {
	volumeGUID(root string) (string, bool)
	readBinSettings(guid string) (binSettings, error)
	volumeTotalBytes(root string) (int64, error)
	queryBin(root string) (binStats, error)
	performRecycle(path string) (shellOpResult, error)
	probeLock(path string, isDir bool) error
	pathExists(path string) bool
	fixedDrive(path string) bool
}

// Move asks Windows to move one path to the Recycle Bin. It returns nil only
// when the move is confirmed; otherwise a plain error (left alone) or an
// UnconfirmedError. Burrow itself never calls a permanent-delete function.
func (b *ShellBin) Move(path string) error {
	env := b.env
	if env == nil {
		env = realShellEnv{}
	}
	return shellMove(env, path)
}

func shellMove(env shellEnv, path string) error {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) || strings.HasPrefix(clean, `\\`) || !env.fixedDrive(clean) {
		return NewUserError("It is not on a local fixed drive, so the Recycle Bin can't take it.")
	}
	if err := checkPathLength(clean); err != nil {
		return err
	}
	fs := &LocalFS{}
	snap, err := snapshotPath(clean)
	if err != nil {
		return err
	}
	if !snap.Exists {
		return &UserError{Msg: "It is no longer there."}
	}
	if snap.Reparse {
		return NewUserError("Burrow won't move a link to the Recycle Bin.")
	}
	var tree TreeInfo
	if snap.IsDir {
		tree, err = fs.Tree(clean)
		if err != nil {
			return err
		}
		if tree.HasReparse {
			return NewUserError("It contains a link, so Burrow left it alone.")
		}
		if tree.Truncated {
			return NewUserError("Burrow could not check every file inside it, so it left it alone.")
		}
	} else {
		tree = TreeInfo{ItemCount: 1, FileCount: 1, Size: snap.Size, NewestUnixNano: snap.ModTimeUnixNano}
	}
	if err := env.probeLock(clean, snap.IsDir); err != nil {
		return err
	}
	root := filepath.VolumeName(clean) + `\`
	guid, ok := env.volumeGUID(root)
	if !ok || guid == "" {
		return NewUserError("Burrow could not check this drive's Recycle Bin settings, so it left it alone.")
	}
	st, serr := env.readBinSettings(guid)
	if serr != nil {
		return NewUserError("Burrow could not read this drive's Recycle Bin settings, so it left it alone.")
	}
	if st.NukeOnDelete {
		return NewUserError("The Recycle Bin is turned off for this drive.")
	}
	var maxBytes int64
	explicitCap := st.MaxCapacityMB != nil
	if explicitCap {
		if *st.MaxCapacityMB == 0 {
			return NewUserError("The Recycle Bin is turned off for this drive.")
		}
		maxBytes = int64(*st.MaxCapacityMB) * 1024 * 1024
	} else {
		// No explicit cap: do not trust a Windows default; fail closed with
		// Burrow's own 1% safety margin.
		total, terr := env.volumeTotalBytes(root)
		if terr != nil || total <= 0 {
			return NewUserError("Burrow could not check this drive's Recycle Bin limit, so it left it alone.")
		}
		maxBytes = total / 100 * defaultSafePercent
	}
	if maxBytes <= 0 {
		return NewUserError("The Recycle Bin is too small for anything on this drive.")
	}
	if tree.Size > maxBytes {
		if !explicitCap {
			return NewUserError(TooLargeToBeSureMsg)
		}
		return NewUserError("It is larger than this drive's Recycle Bin limit.")
	}
	before, qerr := env.queryBin(root)
	if qerr != nil {
		return NewUserError("Burrow could not read the Recycle Bin for this drive, so it left it alone.")
	}
	res, perr := env.performRecycle(clean)
	if perr != nil || res.Aborted {
		// The shell reported an error or an abort. If the item is gone anyway
		// it may have been deleted permanently: never report that as left.
		if !env.pathExists(clean) {
			return NewUnconfirmedGoneError()
		}
		if perr != nil {
			return perr
		}
		return NewUserError("Windows did not move it to the Recycle Bin.")
	}
	// Positive confirmation: original path gone, sink saw it recycled, and the
	// item is found in the bin.
	if env.pathExists(clean) {
		return NewUnconfirmedError()
	}
	if !res.Recycled || res.Permanent {
		return NewUnconfirmedError()
	}
	confirmed := false
	if res.BinPath != "" && env.pathExists(res.BinPath) {
		confirmed = true
	}
	if !confirmed {
		if after, aerr := env.queryBin(root); aerr == nil {
			if after.Count > before.Count && after.Size-before.Size >= tree.Size {
				confirmed = true
			}
		}
	}
	if !confirmed {
		return NewUnconfirmedError()
	}
	return nil
}

// checkPathLength refuses paths IFileOperation cannot be trusted with: any
// component over 255 UTF-16 units, or a path over 32760 units.
func checkPathLength(p string) error {
	if u, err := windows.UTF16FromString(p); err == nil && len(u)-1 > 32760 {
		return NewUserError("Its path is too long for the Recycle Bin.")
	}
	vol := filepath.VolumeName(p)
	rest := strings.TrimPrefix(p[len(vol):], `\`)
	for _, part := range strings.Split(rest, `\`) {
		if u, err := windows.UTF16FromString(part); err == nil && len(u)-1 > 255 {
			return NewUserError("Its path has a part that is too long for the Recycle Bin.")
		}
	}
	return nil
}

// --- Real environment ---

type realShellEnv struct{}

func (realShellEnv) volumeGUID(root string) (string, bool) {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, 1024)
	if err := windows.GetVolumeNameForVolumeMountPoint(rootPtr, &buf[0], uint32(len(buf))); err != nil {
		return "", false
	}
	name := windows.UTF16ToString(buf) // \\?\Volume{GUID}\
	i := strings.Index(name, `{`)
	j := strings.Index(name, `}`)
	if i < 0 || j < i {
		return "", false
	}
	return name[i : j+1], true
}

func (realShellEnv) volumeTotalBytes(root string) (int64, error) {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, err
	}
	var freeAvail, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(rootPtr, &freeAvail, &total, &totalFree); err != nil {
		return 0, err
	}
	if total > uint64(1<<62) {
		return 0, errors.New("volume size out of range")
	}
	return int64(total), nil
}

func readHiveDword(hive registry.Key, keyPath, name string) (*uint32, error) {
	k, err := registry.OpenKey(hive, keyPath, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return nil, nil
		}
		return nil, err
	}
	defer k.Close()
	v, typ, verr := k.GetIntegerValue(name)
	if verr != nil {
		if errors.Is(verr, windows.ERROR_FILE_NOT_FOUND) {
			return nil, nil
		}
		return nil, verr
	}
	if typ != registry.DWORD {
		return nil, errors.New("unexpected registry value type")
	}
	u := uint32(v)
	return &u, nil
}

func (realShellEnv) readBinSettings(guid string) (binSettings, error) {
	var st binSettings
	// Policy: "Do not move deleted files to the Recycle Bin" (NoRecycleFiles).
	for _, hive := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		v, err := readHiveDword(hive, `Software\Microsoft\Windows\CurrentVersion\Policies\Explorer`, "NoRecycleFiles")
		if err != nil {
			return st, err
		}
		if v != nil && *v != 0 {
			st.NukeOnDelete = true
		}
		// ConfirmFileDelete only controls confirmation dialogs; it does not
		// disable recycling. Read it so unreadable policy state fails closed.
		if _, err := readHiveDword(hive, `Software\Microsoft\Windows\CurrentVersion\Policies\Explorer`, "ConfirmFileDelete"); err != nil {
			return st, err
		}
	}
	base := `Software\Microsoft\Windows\CurrentVersion\Explorer\BitBucket`
	volKey := base + `\Volume\` + guid
	nuke, err := readHiveDword(registry.CURRENT_USER, volKey, "NukeOnDelete")
	if err != nil {
		return st, err
	}
	maxCap, err := readHiveDword(registry.CURRENT_USER, volKey, "MaxCapacity")
	if err != nil {
		return st, err
	}
	if nuke == nil || maxCap == nil {
		gnuke, gerr := readHiveDword(registry.CURRENT_USER, base, "NukeOnDelete")
		if gerr != nil {
			return st, gerr
		}
		gmax, gerr := readHiveDword(registry.CURRENT_USER, base, "MaxCapacity")
		if gerr != nil {
			return st, gerr
		}
		if nuke == nil {
			nuke = gnuke
		}
		if maxCap == nil {
			maxCap = gmax
		}
	}
	if nuke != nil && *nuke != 0 {
		st.NukeOnDelete = true
	}
	st.MaxCapacityMB = maxCap
	return st, nil
}

func (realShellEnv) queryBin(root string) (binStats, error) {
	rootPtr, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return binStats{}, err
	}
	var info shQueryRBInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	hr, _, _ := procSHQueryRecycleBinW.Call(uintptr(unsafe.Pointer(rootPtr)), uintptr(unsafe.Pointer(&info)))
	if int32(uint32(hr)) < 0 {
		return binStats{}, hresultError(hr)
	}
	return binStats{Size: info.i64Size, Count: info.i64NumItems}, nil
}

func (realShellEnv) fixedDrive(path string) bool { return FixedDrive(path) }

func (realShellEnv) pathExists(path string) bool {
	s, err := snapshotPath(path)
	return err == nil && s.Exists
}

func (realShellEnv) probeLock(path string, isDir bool) error {
	p, err := extendedUTF16(path)
	if err != nil {
		return NewUserError("Burrow could not check whether it is in use.")
	}
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT | windows.FILE_FLAG_BACKUP_SEMANTICS)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return NewUserError("It is in use by another program.")
		}
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return NewUserError("Access was denied.")
		}
		return NewUserError("Burrow could not open it to check whether it is in use.")
	}
	_ = windows.CloseHandle(h)
	_ = isDir
	return nil
}

func extendedUTF16(path string) (*uint16, error) {
	if len(path) >= 248 && !strings.HasPrefix(path, `\\?\`) && len(path) >= 3 && path[1] == ':' && path[2] == '\\' {
		path = `\\?\` + path
	}
	return windows.UTF16PtrFromString(path)
}

// --- COM: IFileOperation + IFileOperationProgressSink ---

type shQueryRBInfo struct {
	cbSize      uint32
	_           uint32
	i64Size     int64
	i64NumItems int64
}

var (
	modOle32                      = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance          = modOle32.NewProc("CoCreateInstance")
	modShell32                    = windows.NewLazySystemDLL("shell32.dll")
	procSHCreateItemFromParsingNm = modShell32.NewProc("SHCreateItemFromParsingName")
	procSHQueryRecycleBinW        = modShell32.NewProc("SHQueryRecycleBinW")

	clsidFileOperation = windows.GUID{Data1: 0x3AD05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xB8, 0x5B, 0xDB, 0x8E, 0x09}}
	iidIFileOperation  = windows.GUID{Data1: 0x947AAB5F, Data2: 0x0A5C, Data3: 0x4C13, Data4: [8]byte{0xB4, 0xD6, 0x4B, 0xF7, 0x83, 0x6F, 0xC9, 0xF8}}
	iidIShellItem      = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
	iidIUnknown        = windows.GUID{Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidSink            = windows.GUID{Data1: 0x04b0f1a7, Data2: 0x9490, Data3: 0x44bc, Data4: [8]byte{0x96, 0xe1, 0x42, 0x96, 0xa3, 0x12, 0x52, 0xe2}}
)

// ptrFromUintptr reinterprets a uintptr coming from a COM callback as a
// pointer without tripping go vet's uintptr->unsafe.Pointer check.
func ptrFromUintptr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

// recycleSink implements IFileOperationProgressSink. Its first field is the
// vtable pointer, so a *recycleSink is also a valid COM interface pointer.
type recycleSink struct {
	vtbl *[19]uintptr
	mu   sync.Mutex
	refs int32

	preNonRecycle bool
	postCalled    bool
	recycled      bool
	permanent     bool
	binPath       string
}

var (
	sinkOnce     sync.Once
	sinkVtbl     [19]uintptr
	sinkRegistry sync.Map // uintptr -> *recycleSink
)

func newRecycleSink() *recycleSink {
	sinkOnce.Do(func() {
		sinkVtbl[0] = windows.NewCallback(sinkQueryInterface)
		sinkVtbl[1] = windows.NewCallback(sinkAddRef)
		sinkVtbl[2] = windows.NewCallback(sinkRelease)
		sinkVtbl[3] = windows.NewCallback(sinkNoop1)
		sinkVtbl[4] = windows.NewCallback(sinkNoop2)
		sinkVtbl[5] = windows.NewCallback(sinkNoop4)
		sinkVtbl[6] = windows.NewCallback(sinkNoop6)
		sinkVtbl[7] = windows.NewCallback(sinkNoop5)
		sinkVtbl[8] = windows.NewCallback(sinkNoop7)
		sinkVtbl[9] = windows.NewCallback(sinkNoop5)
		sinkVtbl[10] = windows.NewCallback(sinkNoop7)
		sinkVtbl[11] = windows.NewCallback(sinkPreDeleteItem)
		sinkVtbl[12] = windows.NewCallback(sinkPostDeleteItem)
		sinkVtbl[13] = windows.NewCallback(sinkNoop4)
		sinkVtbl[14] = windows.NewCallback(sinkNoop8)
		sinkVtbl[15] = windows.NewCallback(sinkNoop3)
		sinkVtbl[16] = windows.NewCallback(sinkNoop1)
		sinkVtbl[17] = windows.NewCallback(sinkNoop1)
		sinkVtbl[18] = windows.NewCallback(sinkNoop1)
	})
	return &recycleSink{vtbl: &sinkVtbl, refs: 1}
}

func sinkFor(this uintptr) *recycleSink {
	v, ok := sinkRegistry.Load(this)
	if !ok {
		return nil
	}
	s, _ := v.(*recycleSink)
	return s
}

func toHR(r uintptr) uintptr { return uintptr(int32(uint32(r))) }

func sinkQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return eNoInterface
	}
	s := sinkFor(this)
	if s == nil || riid == 0 {
		*(*uintptr)(ptrFromUintptr(ppv)) = 0
		return eNoInterface
	}
	g := *(*windows.GUID)(ptrFromUintptr(riid))
	if g != iidIUnknown && g != iidSink {
		*(*uintptr)(ptrFromUintptr(ppv)) = 0
		return eNoInterface
	}
	*(*uintptr)(ptrFromUintptr(ppv)) = this
	s.mu.Lock()
	s.refs++
	s.mu.Unlock()
	return sOK
}

func sinkAddRef(this uintptr) uintptr {
	if s := sinkFor(this); s != nil {
		s.mu.Lock()
		s.refs++
		s.mu.Unlock()
	}
	return 1
}

func sinkRelease(this uintptr) uintptr {
	s := sinkFor(this)
	if s == nil {
		return 0
	}
	s.mu.Lock()
	s.refs--
	n := s.refs
	s.mu.Unlock()
	if n < 0 {
		return 0
	}
	return uintptr(n)
}

func sinkNoop1(this uintptr) uintptr                { return sOK }
func sinkNoop2(this, a uintptr) uintptr             { return sOK }
func sinkNoop3(this, a, b uintptr) uintptr          { return sOK }
func sinkNoop4(this, a, b, c uintptr) uintptr       { return sOK }
func sinkNoop5(this, a, b, c, d uintptr) uintptr    { return sOK }
func sinkNoop6(this, a, b, c, d, e uintptr) uintptr { return sOK }
func sinkNoop7(this, a, b, c, d, e, f uintptr) uintptr {
	return sOK
}

func sinkNoop8(this, a, b, c, d, e, f, g uintptr) uintptr { return sOK }

func sinkPreDeleteItem(this, dwFlags, psiItem uintptr) uintptr {
	s := sinkFor(this)
	if s == nil {
		return eAbort
	}
	if uint32(dwFlags)&tsfDeleteRecycleIfPossible == 0 {
		s.mu.Lock()
		s.preNonRecycle = true
		s.mu.Unlock()
		return eAbort
	}
	return sOK
}

func sinkPostDeleteItem(this, dwFlags, psiItem, hrDelete, psiNewlyCreated uintptr) uintptr {
	s := sinkFor(this)
	if s == nil {
		return sOK
	}
	s.notePostDelete(int32(uint32(hrDelete)), psiNewlyCreated != 0, func() string {
		if psiNewlyCreated == 0 {
			return ""
		}
		p, _ := shellItemFileSysPath(psiNewlyCreated)
		return p
	})
	return sOK
}

func (s *recycleSink) notePostDelete(hr int32, newlyCreated bool, binPath func() string) {
	recycled := newlyCreated && hr >= 0
	path := ""
	if recycled && binPath != nil {
		path = binPath()
	}
	s.mu.Lock()
	s.postCalled = true
	if recycled {
		s.recycled = true
		if path != "" {
			s.binPath = path
		}
	} else if hr >= 0 {
		s.permanent = true
	}
	s.mu.Unlock()
}

// shellItemFileSysPath asks an IShellItem for its filesystem path
// (IShellItem::GetDisplayName with SIGDN_FILESYSPATH).
func shellItemFileSysPath(item uintptr) (string, bool) {
	var ptr *uint16
	hr := comCall(ptrFromUintptr(item), 5, sigdnFileSysPath, uintptr(unsafe.Pointer(&ptr)))
	if int32(uint32(hr)) < 0 || ptr == nil {
		return "", false
	}
	name := windows.UTF16PtrToString(ptr)
	windows.CoTaskMemFree(unsafe.Pointer(ptr))
	return name, name != ""
}

// performRecycle runs IFileOperation::DeleteItem with the progress sink.
func (realShellEnv) performRecycle(path string) (shellOpResult, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// COINIT_APARTMENTTHREADED | COINIT_DISABLE_OLE1DDE. S_FALSE (already
	// initialised) still needs a matching CoUninitialize.
	if err := windows.CoInitializeEx(0, 0x2|0x4); err != nil {
		if !errors.Is(err, syscall.Errno(1)) {
			return shellOpResult{}, NewUserError("Windows' Recycle Bin could not be started.")
		}
	}
	defer windows.CoUninitialize()

	pathPtr, err := extendedUTF16(path)
	if err != nil {
		return shellOpResult{}, err
	}
	var item unsafe.Pointer
	hr, _, _ := procSHCreateItemFromParsingNm.Call(
		uintptr(unsafe.Pointer(pathPtr)), 0,
		uintptr(unsafe.Pointer(&iidIShellItem)),
		uintptr(unsafe.Pointer(&item)))
	if hresultFailed(hr) || item == nil {
		return shellOpResult{}, hresultError(hr)
	}
	defer comRelease(item)

	var op unsafe.Pointer
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOperation)), 0,
		uintptr(0x17), // CLSCTX_ALL
		uintptr(unsafe.Pointer(&iidIFileOperation)),
		uintptr(unsafe.Pointer(&op)))
	if hresultFailed(hr) || op == nil {
		return shellOpResult{}, hresultError(hr)
	}
	defer comRelease(op)

	sink := newRecycleSink()
	sinkAddr := reflect.ValueOf(unsafe.Pointer(sink)).Pointer()
	sinkRegistry.Store(sinkAddr, sink)
	defer sinkRegistry.Delete(sinkAddr)

	// SetOperationFlags (vtable 5).
	if r := comCall(op, 5, uintptr(shellOpFlags)); hresultFailed(r) {
		return shellOpResult{}, hresultError(r)
	}
	// Advise (3) the progress sink; Unadvise (4) before release.
	var cookie uint32
	if r := comCall(op, 3, sinkAddr, uintptr(unsafe.Pointer(&cookie))); hresultFailed(r) {
		return shellOpResult{}, hresultError(r)
	}
	defer func() { _ = comCall(op, 4, uintptr(cookie)) }()

	// DeleteItem (18) declares the delete; PerformOperations (21) runs it and
	// GetAnyOperationsAborted (22) reports whether anything was aborted.
	itemAddr := reflect.ValueOf(item).Pointer()
	if r := comCall(op, 18, itemAddr, 0); hresultFailed(r) {
		return shellOpResult{}, hresultError(r)
	}
	if r := comCall(op, 21); hresultFailed(r) {
		return shellOpResult{}, hresultError(r)
	}
	var aborted int32
	if r := comCall(op, 22, uintptr(unsafe.Pointer(&aborted))); hresultFailed(r) {
		return shellOpResult{}, hresultError(r)
	}
	sink.mu.Lock()
	out := shellOpResult{
		Aborted:   aborted != 0 || sink.preNonRecycle,
		Deleted:   sink.postCalled,
		Recycled:  sink.recycled,
		Permanent: sink.permanent,
		BinPath:   sink.binPath,
	}
	sink.mu.Unlock()
	return out, nil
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
	return toHR(r)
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
