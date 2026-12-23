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
		all := []DriveInfo{
			{Letter: "C", Label: "Windows", Type: DriveWindows, Total: ptr(953 * GB), Free: ptr(341 * GB)},
			{Letter: "D", Label: "Data", Type: DriveFixed, Total: ptr(1820 * GB), Free: ptr(655 * GB)},
			{Letter: "E", Label: "Travel stick", Type: DriveUSB, Total: ptr(119 * GB), Free: ptr(37 * GB)},
			{Letter: "Z", Label: "Home share", Type: DriveNetwork, Total: ptr(int64(36) * TB / 10), Free: ptr(int64(11) * TB / 10)},
		}
		if n < 1 || n > len(all) {
			return nil, nil
		}
		out := make([]DriveInfo, n)
		copy(out, all[:n])
		return out, nil
	}
}
