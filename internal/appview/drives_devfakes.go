//go:build devfakes

package appview

import (
	"os"
	"strconv"
	"strings"
)

// Dev-only fake drive provider used by the screenshot helper. This file is
// only compiled with `-tags devfakes`; release builds and the installer never
// include BURROW_FAKE_DRIVES.
func init() {
	devDrivesOverride = func() ([]DriveInfo, error) {
		n, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("BURROW_FAKE_DRIVES")))
		const GB = int64(1024 * 1024 * 1024)
		const TB = 1024 * GB
		ptr := func(v int64) *int64 { x := v; return &x }
		c := DriveInfo{Letter: "C", Label: "Windows", Type: DriveWindows, Total: ptr(953 * GB), Free: ptr(341 * GB)}
		d := DriveInfo{Letter: "D", Label: "Data", Type: DriveFixed, Total: ptr(1820 * GB), Free: ptr(655 * GB)}
		e := DriveInfo{Letter: "E", Label: "Travel stick", Type: DriveUSB, Total: ptr(119 * GB), Free: ptr(37 * GB)}
		z := DriveInfo{Letter: "Z", Label: "Home share", Type: DriveNetwork, Total: ptr(int64(36) * TB / 10), Free: ptr(int64(11) * TB / 10)}
		if n == 8 {
			return []DriveInfo{
				c, d,
				{Letter: "F", Label: "Archive", Type: DriveFixed, Total: ptr(2000 * GB), Free: ptr(800 * GB)},
				{Letter: "G", Label: "Games", Type: DriveFixed, Total: ptr(4000 * GB), Free: ptr(1200 * GB)},
				{Letter: "H", Label: "Work", Type: DriveFixed, Total: ptr(1000 * GB), Free: ptr(200 * GB)},
				{Letter: "I", Label: "Camera card", Type: DriveUSB, Total: ptr(64 * GB), Free: ptr(12 * GB)},
				z,
				{Letter: "Y", Label: "Backup share", Type: DriveNetwork, Total: ptr(2 * TB), Free: ptr(1536 * GB)},
			}, nil
		}
		small := []DriveInfo{c, d, e, z}
		if n < 1 || n > len(small) {
			return nil, nil
		}
		out := make([]DriveInfo, n)
		copy(out, small[:n])
		return out, nil
	}
}
