//go:build windows

package icons

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// NewPlatformManager builds the Windows icon manager: read-only registry,
// Store manifest, process lookup and shell icon extraction. The cache is
// stored as PNG files under cacheDir (%LOCALAPPDATA%\Burrow\icons).
func NewPlatformManager(cacheDir string) *Manager {
	return NewManager(cacheDir, winRegistry{}, winStore{}, winProcess{}, winExtractor{}, IsFixedDrive)
}

var (
	modKernel32        = windows.NewLazySystemDLL("kernel32.dll")
	procGetDriveTypeW  = modKernel32.NewProc("GetDriveTypeW")
	modUser32          = windows.NewLazySystemDLL("user32.dll")
	modGdi32           = windows.NewLazySystemDLL("gdi32.dll")
	procPrivateExtract = modUser32.NewProc("PrivateExtractIconsW")
	procDestroyIcon    = modUser32.NewProc("DestroyIcon")
	procGetIconInfo    = modUser32.NewProc("GetIconInfo")
	procGetDC          = modUser32.NewProc("GetDC")
	procReleaseDC      = modUser32.NewProc("ReleaseDC")
	procGetDIBits      = modGdi32.NewProc("GetDIBits")
	procGetObjectW     = modGdi32.NewProc("GetObjectW")
	procDeleteObject   = modGdi32.NewProc("DeleteObject")
)

const (
	driveFixedType                 = 3
	processQueryLimitedInformation = 0x1000
	maxIconDim                     = 512
)

// IsFixedDrive reports whether path is on a local fixed drive. Network,
// removable, CD and unknown drives are refused.
func IsFixedDrive(path string) bool {
	if !validLocalPath(path) {
		return false
	}
	root := path[:2] + `\`
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return false
	}
	r, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
	return r == driveFixedType
}

// ---- registry ----

type winRegistry struct{}

func openReadOnly(hive registry.Key, sub string) (registry.Key, error) {
	if k, err := registry.OpenKey(hive, sub, registry.QUERY_VALUE); err == nil {
		return k, nil
	}
	for _, access := range []uint32{registry.QUERY_VALUE | registry.WOW64_32KEY, registry.QUERY_VALUE | registry.WOW64_64KEY} {
		if k, err := registry.OpenKey(hive, sub, access); err == nil {
			return k, nil
		}
	}
	lower := strings.ToLower(sub)
	if strings.HasPrefix(lower, `software\`) && !strings.Contains(lower, `wow6432node`) {
		alt := sub[:len("SOFTWARE")] + `\WOW6432Node` + sub[len("SOFTWARE"):]
		for _, access := range []uint32{registry.QUERY_VALUE, registry.QUERY_VALUE | registry.WOW64_32KEY} {
			if k, err := registry.OpenKey(hive, alt, access); err == nil {
				return k, nil
			}
		}
	}
	return 0, registry.ErrNotExist
}

// DisplayIcon reads the entry's DisplayIcon value (read-only).
func (winRegistry) DisplayIcon(appID string) (string, bool) {
	id, ok := ParseRegistryID(appID)
	if !ok {
		return "", false
	}
	hive := registry.LOCAL_MACHINE
	if id.Hive == "HKCU" {
		hive = registry.CURRENT_USER
	}
	k, err := openReadOnly(hive, id.Subkey)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("DisplayIcon")
	if err != nil || strings.TrimSpace(v) == "" {
		return "", false
	}
	return v, true
}

// ---- Store packages ----

type winStore struct{}

func packageRoot(pkg string) (string, bool) {
	sub := `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages\` + pkg
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(hive, sub, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, verr := k.GetStringValue("PackageRootFolder")
		k.Close()
		if verr == nil && v != "" && validLocalPath(v) && IsFixedDrive(v) {
			return filepath.Clean(v), true
		}
	}
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		if base == "" {
			continue
		}
		p := filepath.Join(base, "WindowsApps", pkg)
		if st, err := os.Stat(p); err == nil && st.IsDir() && validLocalPath(p) && IsFixedDrive(p) {
			return p, true
		}
	}
	return "", false
}

// StoreLogo reads the package's own AppxManifest.xml and picks the best
// scale/targetsize logo variant for the requested size.
func (winStore) StoreLogo(appID string, size int) (string, bool) {
	pkg, ok := ParsePackageID(appID)
	if !ok {
		return "", false
	}
	root, ok := packageRoot(pkg)
	if !ok {
		return "", false
	}
	manifest := filepath.Join(root, "AppxManifest.xml")
	if _, ok := func() (int64, bool) {
		st, err := os.Stat(manifest)
		if err != nil || !st.Mode().IsRegular() {
			return 0, false
		}
		return st.Size(), true
	}(); !ok {
		return "", false
	}
	data, err := readLimited(manifest, 2<<20)
	if err != nil {
		return "", false
	}
	logos, err := ManifestLogos(data)
	if err != nil {
		return "", false
	}
	if p, ok := ResolveLogoBest(root, logos, size, osListDir); ok {
		clean := filepath.Clean(p)
		if rel, err := filepath.Rel(root, clean); err == nil && !strings.HasPrefix(rel, "..") {
			return clean, true
		}
	}
	return "", false
}

// ---- processes ----

type winProcess struct{}

func processImage(pid uint32) (string, bool) {
	h, err := windows.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil || n == 0 {
		return "", false
	}
	return windows.UTF16ToString(buf[:n]), true
}

func (winProcess) ExePath(pid int, name string) (string, bool) {
	if pid <= 0 || pid > 0x7fffffff {
		return "", false
	}
	p, ok := processImage(uint32(pid))
	if !ok || !exeMatchesName(p, name) {
		return "", false
	}
	return p, true
}

func (winProcess) FindByName(name string) (string, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" || strings.ContainsAny(want, `/\:`) {
		return "", false
	}
	if !strings.HasSuffix(want, ".exe") {
		want += ".exe"
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.ToLower(windows.UTF16ToString(e.ExeFile[:])) != want {
			continue
		}
		if p, ok := processImage(e.ProcessID); ok && exeMatchesName(p, name) {
			return p, true
		}
	}
	return "", false
}

// ---- icon resource extraction ----

type iconInfo struct {
	fIcon              int32
	xHotspot, yHotspot uint32
	hbmMask, hbmColor  windows.Handle
}

type bitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type rgbQuad struct{ B, G, R, Reserved byte }

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [4]rgbQuad
}

type winExtractor struct{}

// Extract reads an icon resource from path with PrivateExtractIconsW (a
// shell icon API that only reads icon resources; it never runs the file).
func (winExtractor) Extract(path string, index, size int) ([]byte, error) {
	if size < 16 || size > maxIconDim {
		return nil, errors.New("icon size out of range")
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var hIcon uintptr
	var iconID uint32
	r1, _, callErr := procPrivateExtract.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(int32(index)),
		uintptr(int32(size)),
		uintptr(int32(size)),
		uintptr(unsafe.Pointer(&hIcon)),
		uintptr(unsafe.Pointer(&iconID)),
		1, 0,
	)
	if r1 == 0 || hIcon == 0 {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return nil, callErr
		}
		return nil, errors.New("no icon in file")
	}
	defer procDestroyIcon.Call(hIcon)
	return hiconToPNG(windows.Handle(hIcon))
}

func hiconToPNG(h windows.Handle) ([]byte, error) {
	var ii iconInfo
	if r, _, _ := procGetIconInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil, errors.New("GetIconInfo failed")
	}
	if ii.hbmColor != 0 {
		defer procDeleteObject.Call(uintptr(ii.hbmColor))
	}
	if ii.hbmMask != 0 {
		defer procDeleteObject.Call(uintptr(ii.hbmMask))
	}
	if ii.hbmColor == 0 {
		return nil, errors.New("icon has no colour image")
	}
	var bm bitmap
	if r, _, _ := procGetObjectW.Call(uintptr(ii.hbmColor), unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); r == 0 {
		return nil, errors.New("GetObject failed")
	}
	w, hgt := int(bm.bmWidth), int(bm.bmHeight)
	if w <= 0 || hgt <= 0 || w > maxIconDim || hgt > maxIconDim {
		return nil, errors.New("icon dimensions out of range")
	}
	dc, _, _ := procGetDC.Call(0)
	if dc == 0 {
		return nil, errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, dc)

	bi := bitmapInfo{}
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(hgt) // top-down
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = 0
	buf := make([]byte, w*hgt*4)
	if r, _, _ := procGetDIBits.Call(dc, uintptr(ii.hbmColor), 0, uintptr(hgt), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
		return nil, errors.New("GetDIBits failed")
	}
	hasAlpha := false
	for i := 3; i < len(buf); i += 4 {
		if buf[i] != 0 {
			hasAlpha = true
			break
		}
	}
	var mask []byte
	stride := ((w + 31) / 32) * 4
	if !hasAlpha && ii.hbmMask != 0 {
		bi.bmiHeader.biBitCount = 1
		mask = make([]byte, stride*hgt)
		if r, _, _ := procGetDIBits.Call(dc, uintptr(ii.hbmMask), 0, uintptr(hgt), uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&bi)), 0); r == 0 {
			mask = nil
		}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, hgt))
	for y := 0; y < hgt; y++ {
		for x := 0; x < w; x++ {
			si := (y*w + x) * 4
			b, g, r, a := buf[si], buf[si+1], buf[si+2], buf[si+3]
			if !hasAlpha {
				a = 255
				if mask != nil {
					idx := y*stride + x/8
					if idx < len(mask) && (mask[idx]>>(uint(7-x%8)))&1 == 1 {
						a = 0
					}
				}
			}
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = r, g, b, a
		}
	}
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
