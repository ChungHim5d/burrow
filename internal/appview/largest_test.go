package appview

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"Burrow/internal/mole"
)

func TestIsWindowsSystemFile(t *testing.T) {
	yes := []string{`C:\pagefile.sys`, `c:\PAGEFILE.SYS`, `D:\hiberfil.sys`, `C:\swapfile.sys`, `C:\SwapFile.Sys`}
	for _, p := range yes {
		if !IsWindowsSystemFile(p) {
			t.Fatalf("%q should be a Windows system file", p)
		}
	}
	no := []string{`C:\Windows\pagefile.sys`, `C:\Users\me\pagefile.sys`, `C:\sub\hiberfil.sys`, `C:\notpagefile.sys`, `C:\pagefile.sys.bak`, `pagefile.sys`}
	for _, p := range no {
		if IsWindowsSystemFile(p) {
			t.Fatalf("%q must not be labeled", p)
		}
	}
}

func TestBuildLargestFilesSortLimitIdsAndLabels(t *testing.T) {
	var files []mole.LargeFile
	add := func(name, path string, size int64, known bool) {
		f := mole.LargeFile{
			Name: mole.Opt[string]{Value: name, OK: true},
			Path: mole.Opt[string]{Value: path, OK: true},
		}
		if known {
			f.Size = mole.Opt[int64]{Value: size, OK: true}
		}
		files = append(files, f)
	}
	add("pagefile.sys", `C:\pagefile.sys`, 500, true)
	add("hiberfil.sys", `c:\HIBERFIL.SYS`, 400, true)
	add("swapfile.sys", `D:\SwapFile.sys`, 300, true)
	add("sub-pagefile.sys", `C:\Windows\pagefile.sys`, 250, true)
	add("unknown.bin", `C:\unknown.bin`, 0, false)
	for i := 0; i < 25; i++ {
		add("f"+strconv.Itoa(i)+".bin", `C:\data\f`+strconv.Itoa(i)+".bin", int64(100+i), true)
	}
	seq := 0
	views, paths := BuildLargestFiles(files, 20, func() string {
		seq++
		return "file-" + strconv.Itoa(seq)
	})
	if len(views) != 20 {
		t.Fatalf("len = %d, want 20", len(views))
	}
	if len(paths) != 20 {
		t.Fatalf("paths map = %d, want 20", len(paths))
	}
	seenID := map[string]bool{}
	for i, v := range views {
		if seenID[v.ID] {
			t.Fatalf("duplicate id %q", v.ID)
		}
		seenID[v.ID] = true
		if paths[v.ID] == "" {
			t.Fatalf("id %q has no path", v.ID)
		}
		if v.Size == nil {
			t.Fatalf("unknown-size item must not sort into the top 20: %+v", v)
		}
		if i > 0 && *views[i-1].Size < *v.Size {
			t.Fatalf("not sorted descending at %d: %d < %d", i, *views[i-1].Size, *v.Size)
		}
	}
	if views[0].Name != "pagefile.sys" || views[0].Note != UsedByWindowsNote || !views[0].SystemFile {
		t.Fatalf("top file = %+v", views[0])
	}
	if views[1].Note != UsedByWindowsNote || views[2].Note != UsedByWindowsNote {
		t.Fatalf("root system files not labeled: %+v %+v", views[1], views[2])
	}
	if views[3].Name != "sub-pagefile.sys" || views[3].Note != "" || views[3].SystemFile {
		t.Fatalf("subfolder pagefile must not be labeled: %+v", views[3])
	}
	if filepath.Dir(paths[views[0].ID]) != `C:\` || views[0].Parent != `C:\` {
		t.Fatalf("parent = %q / %q", views[0].Parent, filepath.Dir(paths[views[0].ID]))
	}
}

func TestDiskHubLargeFilesFromLastScan(t *testing.T) {
	scanned := mustAnalyze(t, "analyze.json")
	scanned.LargeFiles = mole.Opt[[]mole.LargeFile]{
		Value: []mole.LargeFile{
			{Name: mole.Opt[string]{Value: "big.bin", OK: true}, Path: mole.Opt[string]{Value: `C:\big.bin`, OK: true}, Size: mole.Opt[int64]{Value: 900, OK: true}},
			{Name: mole.Opt[string]{Value: "small.bin", OK: true}, Path: mole.Opt[string]{Value: `C:\small.bin`, OK: true}, Size: mole.Opt[int64]{Value: 100, OK: true}},
		},
		OK: true,
	}
	h := NewDiskHub(func(ctx context.Context, path string) (mole.AnalyzeResult, error) {
		return scanned, nil
	}, func() ([]DriveInfo, error) { return oneDrive(), nil }, "C", "")
	defer h.Close()
	if got := h.LargeFiles(); len(got) != 0 {
		t.Fatalf("before scan LargeFiles = %+v, want empty", got)
	}
	h.Payload() // opens on C
	if err := h.StartScan(); err != nil {
		t.Fatalf("StartScan: %v", err)
	}
	waitHubIdle(t, h)
	got := h.LargeFiles()
	if len(got) != 2 || !got[0].Name.OK || got[0].Name.Value != "big.bin" {
		t.Fatalf("LargeFiles = %+v", got)
	}
}
